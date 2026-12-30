package orchestration

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

func worktree(r *protocol.Run, a *protocol.Attempt) project.Checkout {
	return project.Checkout{Repo: r.ProjectPath, Path: a.Worktree, Branch: a.Branch}
}

// Only optimize the exact, read-only comparison from a scoped plan. A
// custom verifier can depend on checkout contents and must run in isolation.
func commitDiff(t *protocol.RunTask) bool {
	return t.StrictPaths && (t.Mode == "auto" || t.Mode == "merge") &&
		slices.Equal(t.Verify, []string{"git", "diff", "--check", "{input}", "{output}", "--"})
}

func verifyTimeout(t *protocol.RunTask) time.Duration {
	if t.VerifyTimeoutSeconds > 0 {
		return time.Duration(t.VerifyTimeoutSeconds) * time.Second
	}
	return 30 * time.Minute
}

func (m *Manager) execute(j *job) result {
	r, t, a := j.run, j.task, j.task.Attempt
	tree := worktree(r, a)
	if j.verify {
		if commitDiff(t) {
			log, err := project.CheckWhitespace(j.ctx, r.ProjectPath, a.InputSHA, a.OutputSHA, verifyTimeout(t))
			result := result{log: strings.ToValidUTF8(log, "�"), err: err}
			var exit *exec.ExitError
			if err == nil {
				result.exit = new(int)
			} else if errors.As(err, &exit) {
				code := exit.ExitCode()
				result.exit = &code
			}
			return result
		}
		// A manual submission can precede exit. Reject edits made after it.
		if t.Mode == "manual" {
			if _, err := tree.Inspect(j.ctx, a.OutputSHA); err != nil {
				return result{err: err}
			}
		}
		tree = project.Checkout{Repo: r.ProjectPath, Path: a.VerifyPath}
		if err := m.projects.CreateCheckout(j.ctx, r.ProjectID, tree, a.OutputSHA); err != nil {
			return result{err: err}
		}
		if t.Mode == "check" {
			// CreateCheckout has already verified the clean, pinned HEAD.
			if err := tree.CheckOutputs(j.ctx, a.OutputSHA, t.Outputs); err != nil {
				return result{err: err}
			}
		}
		out := m.invoke(j, tree.Path, a.VerifySessionID, t.Verify)
		if out.err == nil && !out.unknown {
			_, out.err = tree.Inspect(j.ctx, a.OutputSHA)
		}
		return out
	}
	if err := m.projects.CreateCheckout(j.ctx, r.ProjectID, tree, a.InputSHA); err != nil {
		return result{err: err}
	}
	var out result
	if t.Mode == "merge" {
		if err := tree.Merge(j.ctx, a.Parents); err != nil {
			return result{err: err, mergeConflict: errors.Is(err, project.ErrMergeConflict)}
		}
	} else {
		launch := id("s_")
		if !m.change(j, "launching", func(task *protocol.RunTask) {
			task.Attempt.SessionID = launch
			task.Status = "launching"
		}) {
			return result{err: context.Canceled}
		}
		out = m.invoke(j, tree.Path, launch, t.Command)
		if out.err != nil || out.unknown || t.Mode == "manual" {
			return out
		}
		if !m.change(j, "collecting", func(t *protocol.RunTask) {
			if waitingForResume(t.Status) || pendingQuestion(t) {
				out.err = errors.New("Worker exited with an unanswered question")
			} else {
				t.Status = "collecting"
			}
			t.Attempt.ExitCode = out.exit
			t.Attempt.PID = 0
		}) {
			return result{err: context.Canceled}
		}
		if out.err != nil {
			return out
		}
	}
	out.head, out.changes, out.err = tree.Collect(j.ctx, a.InputSHA, "", a.Parents, t.Outputs)
	if out.err == nil {
		out.err = checkScope(t, out.changes)
	}
	return out
}

// Check the complete Git diff, before the display copy is truncated. A zero
// exit from an agent with read-only permissions is not a completed edit.
func checkScope(t *protocol.RunTask, changes []string) error {
	if !t.StrictPaths {
		return nil
	}
	if len(changes) == 0 {
		return errors.New("no committed changes in the requested files")
	}
	for _, path := range changes {
		if !slices.Contains(t.Paths, path) {
			return fmt.Errorf("unexpected edit outside this task: %s", path)
		}
	}
	return nil
}

func (m *Manager) invoke(j *job, dir, launch string, argv []string) result {
	r, t, a := j.run, j.task, j.task.Attempt
	owner := protocol.ManagedSession{RunID: r.ID, TaskID: t.ID, AttemptID: a.ID, Verifier: j.verify}
	name := t.Name
	env := map[string]string{"WORKY_RUN_ID": r.ID, "WORKY_TASK_ID": t.ID, "WORKY_ATTEMPT_ID": a.ID,
		"WORKY_TASK": t.Spec, "WORKY_INPUT_SHA": a.InputSHA, "WORKY_OUTPUT_SHA": a.OutputSHA}
	env["WORKY_INPUTS"] = inputContext(j)
	ready, release := m.register(j, env)
	defer release()
	ctx := j.ctx
	if j.verify {
		// A PTY normally makes git diff wait in a pager. Verifiers have
		// no interactive input, even when a terminal is attached.
		name += " · verify"
		env["CI"], env["GIT_PAGER"], env["GIT_TERMINAL_PROMPT"] = "true", "cat", "0"
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(j.ctx, verifyTimeout(t))
		defer cancel()
	}
	// No shell expansion. Even a multi-line task is passed as one argument.
	args := slices.Clone(argv)
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "{task}":
			args[i] = t.Spec
		case "{input}":
			args[i] = a.InputSHA
		case "{output}":
			args[i] = a.OutputSHA
		}
	}
	if err := j.ctx.Err(); err != nil {
		return result{err: err}
	}
	s, perr := m.sessions.CreateManaged(protocol.SessionCreateParams{
		Cwd: dir, Name: name, Command: args, Env: env, Cols: 100, Rows: 30,
	}, launch, owner)
	if perr != nil {
		return result{err: perr}
	}
	if !m.change(j, "spawned", func(next *protocol.RunTask) {
		next.Attempt.PID = s.PID()
		if !j.verify {
			next.Status = "running"
		}
	}) {
		s.Stop()
	} else {
		ready()
	}
	exit := waitForExit(ctx, s)
	out := result{exit: exit, unknown: exit == nil}
	if j.verify {
		out.log = strings.ToValidUTF8(string(s.Log.Tail(4096)), "�")
	}
	if ctx.Err() == context.DeadlineExceeded {
		out.err = fmt.Errorf("verification timed out")
	} else if exit != nil && *exit != 0 && (j.verify || t.Mode != "manual") {
		// A person leaves a manual task through a shell, whose exit code is
		// that of the last command in it. The report and the verifier say how
		// the task went.
		out.err = fmt.Errorf("%s exited with code %d", args[0], *exit)
		// The log of a verifier is kept in the attempt. All that is left of a
		// worker is its session, which the user may not have open.
		if !j.verify {
			line, limited := lastWords(s.Log.Tail(4096))
			if line != "" {
				out.err = fmt.Errorf("%w: %s", out.err, line)
			}
			if limited {
				out.limited = agentOf(t)
			}
		}
	}
	return out
}

func waitForExit(ctx context.Context, s *session.Session) *int {
	select {
	case <-s.Done():
	case <-ctx.Done():
		s.Stop()
		select {
		case <-s.Done():
		case <-time.After(5 * time.Second):
			return nil
		}
	}
	return s.ExitCode()
}
