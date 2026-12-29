package orchestration

import (
	"fmt"
	"io/fs"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

var taskName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,47}$")

func task(r *protocol.Run, id string) *protocol.RunTask {
	for i := range r.Tasks {
		if r.Tasks[i].ID == id {
			return &r.Tasks[i]
		}
	}
	return nil
}

func invalid(format string, args ...any) *protocol.Error {
	return protocol.Errorf(protocol.ErrInvalidRequest, format, args...)
}
func conflict(format string, args ...any) *protocol.Error {
	return protocol.Errorf(protocol.ErrConflict, format, args...)
}

func validate(p *protocol.RunPlan, capacity int) *protocol.Error {
	if p == nil || strings.TrimSpace(p.Title) == "" || len(p.Title) > 256 || p.ProjectID == "" || len(p.Base) > 512 || strings.ContainsRune(p.Base, 0) {
		return invalid("a project, title and valid base are required")
	}
	if n := len(p.Tasks); n == 0 || n > 16 || len(encode(p)) > 64<<10 {
		return invalid("plans must contain 1–16 tasks and fit in 64 KiB")
	}
	if p.Limit < 1 || p.Limit > capacity {
		return invalid("limit must be between 1 and %d", capacity)
	}
	specs := map[string]protocol.TaskSpec{}
	for _, t := range p.Tasks {
		if _, dup := specs[t.ID]; dup || !taskName.MatchString(t.ID) || strings.TrimSpace(t.Name) == "" || len(t.Name) > 128 || len(t.Spec) > 4096 || strings.ContainsRune(t.Spec, 0) {
			return invalid("invalid or duplicate task %q", t.ID)
		}
		specs[t.ID] = t
		if t.VerifyTimeoutSeconds < 0 || t.VerifyTimeoutSeconds > 86400 {
			return invalid("verification timeout on %s must be 1–86400 seconds or 0 for the default", t.ID)
		}
		switch t.Mode {
		case "auto", "manual":
			if len(t.DependsOn) > 1 {
				return invalid("%s needs a merge task for multiple inputs", t.ID)
			}
			if err := checkCommand(t.Command); err != nil {
				return invalid("%s: %v", t.ID, err)
			}
		case "merge":
			if len(t.DependsOn) < 2 || len(t.Command) != 0 {
				return invalid("%s needs at least two inputs and no worker command", t.ID)
			}
		case "check":
			if len(t.DependsOn) > 1 || len(t.Command) != 0 {
				return invalid("%s takes at most one input and no worker command", t.ID)
			}
		default:
			return invalid("unknown mode on %s", t.ID)
		}
		if err := checkCommand(t.Verify); err != nil {
			return invalid("%s verifier: %v", t.ID, err)
		}
		if t.StrictPaths && (len(t.Paths) == 0 || (t.Mode != "auto" && t.Mode != "merge")) {
			return invalid("strictPaths requires files and an automatic edit or merge")
		}
		if len(t.Paths)+len(t.Outputs) > 32 {
			return invalid("too many paths on %s", t.ID)
		}
		for _, path := range slices.Concat(t.Paths, t.Outputs) {
			if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\:\x00") || len(path) > 512 {
				return invalid("use repository-relative paths on %s", t.ID)
			}
		}
	}
	visited, visiting := map[string]bool{}, map[string]bool{}
	var visit func(string) *protocol.Error
	visit = func(key string) *protocol.Error {
		if visiting[key] {
			return invalid("dependency cycle at %s", key)
		}
		if visited[key] {
			return nil
		}
		t, ok := specs[key]
		if !ok {
			return invalid("missing dependency %q", key)
		}
		visiting[key] = true
		seen := map[string]bool{}
		for _, dep := range slices.Concat(t.DependsOn, t.After) {
			if seen[dep] {
				return invalid("duplicate dependency %q", dep)
			}
			seen[dep] = true
			if err := visit(dep); err != nil {
				return err
			}
		}
		visiting[key], visited[key] = false, true
		return nil
	}
	for _, t := range p.Tasks {
		if err := visit(t.ID); err != nil {
			return err
		}
	}
	return nil
}

func checkCommand(argv []string) error {
	if len(argv) == 0 || argv[0] == "" || len(argv) > 128 {
		return fmt.Errorf("expected an executable and arguments")
	}
	for _, arg := range argv {
		if strings.ContainsRune(arg, 0) {
			return fmt.Errorf("invalid argument")
		}
	}
	// Relative programs live in the future checkout. Resolve PATH commands now.
	if !strings.ContainsAny(argv[0], "/\\") {
		if _, err := exec.LookPath(argv[0]); err != nil {
			return err
		}
	}
	return nil
}

func newRun(p *protocol.RunPlan, repo, sha string) *protocol.Run {
	r := &protocol.Run{
		RunSummary:  protocol.RunSummary{ID: id("r_"), ProjectID: p.ProjectID, Title: p.Title, Status: "draft", CreatedAt: stamp(), Total: len(p.Tasks)},
		ProjectPath: repo, Base: p.Base, BaseSHA: sha, Limit: p.Limit,
	}
	appendTasks(r, p.Tasks)
	return r
}

func appendTasks(r *protocol.Run, tasks []protocol.TaskSpec) {
	r.Warnings = slices.Clone(r.Warnings)
	for _, t := range tasks {
		r.Scoped = r.Scoped || t.StrictPaths
		for _, prev := range r.Tasks {
			if (t.StrictPaths && t.Mode == "merge") || (prev.StrictPaths && prev.Mode == "merge") {
				// A scoped merge necessarily overlaps its inputs.
				continue
			}
			if overlap(t.Paths, prev.Paths) && len(r.Warnings) < 16 {
				r.Warnings = append(r.Warnings, fmt.Sprintf("%s / %s", prev.ID, t.ID))
			}
		}
		// No caller-owned slices may be shared with the durable plan.
		t.Command, t.Verify = slices.Clone(t.Command), slices.Clone(t.Verify)
		t.DependsOn, t.After = slices.Clone(t.DependsOn), slices.Clone(t.After)
		t.Paths, t.Outputs = slices.Clone(t.Paths), slices.Clone(t.Outputs)
		r.Tasks = append(r.Tasks, protocol.RunTask{TaskSpec: t, Status: "blocked"})
	}
	r.Total = len(r.Tasks)
}

// Extend a private copy. Only a merge that has never started may gain
// inputs. No existing worker, attempt, command or pinned SHA is replaced.
func extend(r *protocol.Run, p protocol.RunCommand, capacity int) *protocol.Error {
	if r.Seq != p.ExpectedSeq || (r.Status != "draft" && r.Status != "running" && r.Status != "attention") {
		return conflict("expected the current version of a draft or active run")
	}
	if len(p.Tasks) == 0 || len(p.Tasks)+len(r.Tasks) > 16 {
		return invalid("add at least one task, up to 16 total")
	}
	if p.JoinInto != "" {
		join := task(r, p.JoinInto)
		if join == nil || join.Mode != "merge" || !join.StrictPaths || join.Attempt != nil ||
			(join.Status != "blocked" && join.Status != "ready") {
			return conflict("expected an unstarted scoped merge")
		}
		deps, paths := slices.Clone(join.DependsOn), slices.Clone(join.Paths)
		for _, add := range p.Tasks {
			if add.Mode == "check" {
				continue
			}
			if add.Mode != "auto" || !add.StrictPaths || len(add.DependsOn) != 0 || len(add.After) != 0 || overlap(paths, add.Paths) {
				return conflict("new merge inputs must be independent scoped edits")
			}
			deps = append(deps, add.ID)
			paths = append(paths, add.Paths...)
		}
		if len(deps) == len(join.DependsOn) {
			return invalid("joinInto needs a new edit")
		}
		join.DependsOn, join.Paths = deps, paths
	}
	plan := protocol.RunPlan{ProjectID: r.ProjectID, Title: r.Title, Base: r.Base, Limit: r.Limit}
	for _, prev := range r.Tasks {
		plan.Tasks = append(plan.Tasks, prev.TaskSpec)
	}
	plan.Tasks = append(plan.Tasks, p.Tasks...)
	if err := validate(&plan, capacity); err != nil {
		return err
	}
	// Independent edits to an overlapping path need an explicit order.
	specs := map[string]protocol.TaskSpec{}
	for _, task := range plan.Tasks {
		specs[task.ID] = task
	}
	for i, add := range p.Tasks {
		if add.Mode == "check" {
			continue
		}
		for _, other := range plan.Tasks[:len(r.Tasks)+i] {
			if other.Mode != "check" && overlap(add.Paths, other.Paths) && !ordered(specs, add.ID, other.ID) && !ordered(specs, other.ID, add.ID) {
				return conflict("overlapping edits %q and %q need an explicit dependency", other.ID, add.ID)
			}
		}
	}
	appendTasks(r, p.Tasks)
	return nil
}

func ordered(specs map[string]protocol.TaskSpec, a, b string) bool {
	seen := map[string]bool{}
	var visit func(string) bool
	visit = func(id string) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		t := specs[id]
		for _, parent := range slices.Concat(t.DependsOn, t.After) {
			if parent == b || visit(parent) {
				return true
			}
		}
		return false
	}
	return visit(a)
}

func overlap(left, right []string) bool {
	for _, p := range left {
		for _, q := range right {
			p1, q1 := strings.ToLower(p)+"/", strings.ToLower(q)+"/"
			if strings.HasPrefix(p1, q1) || strings.HasPrefix(q1, p1) {
				return true
			}
		}
	}
	return false
}

// settle recomputes all derived state in the same commit as the change.
// A failed parent can become eligible again on an explicit retry.
func settle(r *protocol.Run) {
	if r.Status == "draft" || r.Status == "cancelled" {
		return
	}
	done := map[string]bool{}
	var update func(*protocol.RunTask)
	update = func(t *protocol.RunTask) {
		if done[t.ID] {
			return
		}
		done[t.ID] = true
		switch t.Status {
		case "blocked", "blocked_failed", "ready":
			t.Status = "ready"
			for _, dep := range slices.Concat(t.DependsOn, t.After) {
				parent := task(r, dep)
				update(parent)
				switch parent.Status {
				case "passed":
				case "failed", "blocked_failed":
					t.Status = "blocked_failed"
					return
				default:
					t.Status = "blocked"
				}
			}
		}
	}
	r.Passed = 0
	running, attention := false, false
	for i := range r.Tasks {
		t := &r.Tasks[i]
		update(t)
		if t.Status == "running" && pendingQuestion(t) {
			attention = true
		}
		if held(r, t) {
			attention = true
			continue
		}
		switch t.Status {
		case "passed":
			r.Passed++
		case "awaiting_report", "awaiting_approval", "waiting_input", "reported", "conflict", "unknown":
			attention = true
		case "blocked", "blocked_failed", "failed":
		default:
			running = true
		}
	}
	switch {
	case r.Passed == len(r.Tasks):
		r.Status = "succeeded"
	case attention:
		r.Status = "attention"
	case running:
		r.Status = "running"
	default:
		r.Status = "failed"
	}
}

func pendingQuestion(t *protocol.RunTask) bool {
	return t.Attempt != nil && t.Attempt.Decision != nil && t.Attempt.Decision.ArtifactID == "" && t.Attempt.Decision.Answer == ""
}

// A parked worker still owns its process and checkout. Cancellation, release
// and restart recovery must treat it as live even while it lends out its slot.
func inFlight(state protocol.TaskStatus) bool {
	switch state {
	case "preparing", "launching", "running", "waiting_input", "resume_ready", "reported", "collecting", "verifying", "stopping", "unknown":
		return true
	}
	return false
}

func waitingForResume(state protocol.TaskStatus) bool {
	return state == "waiting_input" || state == "resume_ready"
}
