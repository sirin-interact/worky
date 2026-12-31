package protocol

// Optional v1 extensions are advertised in hello, so the same desktop can
// still open existing worktrees on older hosts.
const (
	MethodFsSave         = "fs.save"
	MethodHostInfo       = "host.info"
	MethodProjectInspect = "project.inspect"
	MethodProjectInit    = "project.init"
	MethodProjectClone   = "project.clone"
	MethodGitRemote      = "git.remote"
	MethodGitRemoteAdd   = "git.remoteAdd"
	MethodGitSync        = "git.sync"
	MethodUsageCodex     = "usage.codex"
	MethodUsageAgy       = "usage.agy"
	MethodWorktreeKeep   = "worktree.keep"
)

type FsSaveParams struct {
	Exclusive bool    `json:"exclusive,omitempty"`
	Path      string  `json:"path"`
	Upload    string  `json:"upload"`
	Offset    int     `json:"offset"`
	Size      int     `json:"size"`
	Data      []byte  `json:"data"`
	Expect    *string `json:"expect,omitempty"`
}

var DesktopMethods = []string{
	MethodFsSave,
	MethodHostInfo, MethodProjectInspect, MethodProjectInit, MethodProjectClone,
	MethodGitRemote, MethodGitRemoteAdd, MethodGitSync, MethodUsageCodex, MethodUsageAgy,
	MethodWorktreeKeep,
}

// AgentModel is a model one of the host's agents says it can use.
type AgentModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts"` // the least first
	// Effort is the one it uses when none is set, or "".
	Effort string `json:"effort,omitempty"`
	Fast   bool   `json:"fast"` // whether it has a faster tier
}

// AgentDefaults is what an agent uses for what it is not started with, as far as
// the settings that its user keeps for all projects say.
type AgentDefaults struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Efforts is by the id of a model, for an agent that keeps one for each. It
	// is "" for a model that the settings know without one.
	Efforts map[string]string `json:"efforts,omitempty"`
}

type HostInfo struct {
	// Defaults are by program name.
	Defaults map[string]AgentDefaults `json:"defaults,omitempty"`
	// Models are by program name. Only agents that keep such a list are in it.
	Models           map[string][]AgentModel `json:"models,omitempty"`
	ClaudeStatusLine string                  `json:"claudeStatusLine,omitempty"`
	Programs         map[string]string       `json:"programs"`
	Shell            string                  `json:"shell"`
	// TaskAgents is what hello says, as it is now.
	TaskAgents []string `json:"taskAgents,omitempty"`
	// SleepAfter is how many minutes an agent rests before it is put to sleep.
	SleepAfter *int `json:"sleepAfter,omitempty"`
	// Uploads is the directory for files that go along with the task of a new
	// session.
	Uploads string `json:"uploads,omitempty"`
}

type Repository struct {
	Root     string  `json:"root"`
	Worktree string  `json:"worktree"`
	Branch   *string `json:"branch"`
	Count    int     `json:"count"`
}

type ProjectInitParams struct {
	Path     string `json:"path"`
	Branch   string `json:"branch"`
	Existing bool   `json:"existing"`
}

type ProjectCloneParams struct {
	Path   string `json:"path"`
	Source string `json:"source"`
}

type RateWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	Duration    int      `json:"windowDurationMins,omitempty"`
	Reset       int64    `json:"resetsAt,omitempty"`
}

type RateLimits struct {
	Primary   *RateWindow `json:"primary"`
	Secondary *RateWindow `json:"secondary"`
}
