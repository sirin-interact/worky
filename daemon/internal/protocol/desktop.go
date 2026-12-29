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
}

// AgentModel is a model one of the host's agents says it can use.
type AgentModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts"` // the least first
	Fast    bool     `json:"fast"`    // whether it has a faster tier
}

type HostInfo struct {
	// Models are by program name. Only agents that keep such a list are in it.
	Models           map[string][]AgentModel `json:"models,omitempty"`
	ClaudeStatusLine string                  `json:"claudeStatusLine,omitempty"`
	Programs         map[string]string       `json:"programs"`
	Shell            string                  `json:"shell"`
	// SleepAfter is how many minutes an agent rests before it is put to sleep.
	SleepAfter *int `json:"sleepAfter,omitempty"`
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
