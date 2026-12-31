// Package protocol defines the wire protocol shared by the daemon and the UI.
// The specification is packages/protocol/README.md and the TypeScript side is
// packages/protocol/src. Change them together, and run go generate for the
// test that compares the two sides.
package protocol

//go:generate go run ./contract

import (
	"encoding/json"
	"fmt"
)

// The wire protocol versions this daemon speaks, oldest and newest.
const (
	MinVersion = 1
	MaxVersion = 1
)

// VersionRange is an inclusive range of protocol versions.
type VersionRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Supported is the range this daemon speaks.
var Supported = VersionRange{Min: MinVersion, Max: MaxVersion}

// Negotiate returns the highest version in both ranges.
func Negotiate(client, daemon VersionRange) (version int, ok bool) {
	version = min(client.Max, daemon.Max)
	if version < client.Min || version < daemon.Min {
		return 0, false
	}
	return version, true
}

// Health is the response of GET /v1/health.
type Health struct {
	Name     string       `json:"name"`
	Version  string       `json:"version"`
	Protocol VersionRange `json:"protocol"`
}

// Request is a JSON message from a client.
type Request struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response answers a Request. Exactly one of Result and Error is set.
type Response struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Event is a JSON message the daemon sends on its own.
type Event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// ErrorCode identifies why a request failed.
type ErrorCode string

const (
	ErrUnauthorized        ErrorCode = "unauthorized"
	ErrUnsupportedProtocol ErrorCode = "unsupported_protocol"
	ErrInvalidRequest      ErrorCode = "invalid_request"
	ErrUnknownMethod       ErrorCode = "unknown_method"
	ErrNotFound            ErrorCode = "not_found"
	ErrSpawnFailed         ErrorCode = "spawn_failed"
	ErrAlreadyExists       ErrorCode = "already_exists"
	ErrNotEmpty            ErrorCode = "not_empty"
	ErrPermissionDenied    ErrorCode = "permission_denied"
	ErrConflict            ErrorCode = "conflict"
	ErrIO                  ErrorCode = "io_error"
	ErrNotARepository      ErrorCode = "not_a_repository"
	ErrGitFailed           ErrorCode = "git_failed"
	ErrInUse               ErrorCode = "in_use"
	ErrBusy                ErrorCode = "busy"
	ErrUnavailable         ErrorCode = "unavailable"
	ErrLimit               ErrorCode = "limit_reached"
	ErrInternal            ErrorCode = "internal"
)

// Errorf returns an Error with a formatted message.
func Errorf(code ErrorCode, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Error is the error of a Response. Data is set only for
// ErrUnsupportedProtocol, where it is the daemon's VersionRange.
type Error struct {
	Code    ErrorCode       `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// WebSocket close codes.
const (
	CloseProtocolViolation = 4400
	CloseUnauthorized      = 4401
)

// Methods.
const (
	MethodHello         = "hello"
	MethodDaemonStop    = "daemon.stop"
	MethodSessionList   = "session.list"
	MethodSessionCreate = "session.create"
	MethodSessionAnswer = "session.answer"
	TaskOptionsV1       = "task.options.v1"
	// TaskFilesV1 says that session.create takes files along with a task.
	TaskFilesV1          = "task.files.v1"
	MethodSessionRename  = "session.rename"
	MethodSessionRestart = "session.restart"
	MethodSessionClose   = "session.close"
	MethodSessionSleep   = "session.sleepAfter"
	MethodTerminalAttach = "terminal.attach"
	MethodTerminalDetach = "terminal.detach"
	MethodTerminalResize = "terminal.resize"
	MethodProjectList    = "project.list"
	MethodProjectAdd     = "project.add"
	MethodProjectRename  = "project.rename"
	MethodProjectRemove  = "project.remove"
	MethodWorktreeCreate = "worktree.create"
	MethodWorktreeRename = "worktree.rename"
	MethodWorktreeRemove = "worktree.remove"
	MethodFsRoots        = "fs.roots"
	MethodFsList         = "fs.list"
	MethodFsStat         = "fs.stat"
	MethodFsRead         = "fs.read"
	MethodFsWrite        = "fs.write"
	MethodFsMkdir        = "fs.mkdir"
	MethodFsRename       = "fs.rename"
	MethodFsRemove       = "fs.remove"
	MethodFsWatch        = "fs.watch"
	MethodFsUnwatch      = "fs.unwatch"
	MethodFsSearch       = "fs.search"
	MethodGitStatus      = "git.status"
	MethodGitStage       = "git.stage"
	MethodGitUnstage     = "git.unstage"
	MethodGitCommit      = "git.commit"
	MethodGitDiff        = "git.diff"
	MethodGitDiscard     = "git.discard"
	MethodGitBranches    = "git.branches"
	MethodGitFetch       = "git.fetch"
	MethodGitPull        = "git.pull"
	MethodGitPush        = "git.push"
	MethodGitWatch       = "git.watch"
	MethodGitUnwatch     = "git.unwatch"
)

// Events.
const (
	EventSessionCreated = "session.created"
	EventSessionUpdated = "session.updated"
	EventSessionClosed  = "session.closed"
	EventProjectAdded   = "project.added"
	EventProjectUpdated = "project.updated"
	EventProjectRemoved = "project.removed"
	EventFsChanged      = "fs.changed"
	EventGitChanged     = "git.changed"
)

// MaxFileChunk is the most file content one fs.read or fs.write carries.
const MaxFileChunk = 512 << 10

// SessionStatus is the state of a session's process.
type SessionStatus string

const (
	StatusRunning SessionStatus = "running"
	StatusExited  SessionStatus = "exited"
)

// State is what a session's program says about itself.
type State string

const (
	StateWorking State = "working"
	StateWaiting State = "waiting"
	StateDone    State = "done"
	// StateNone takes back what was reported. Only a Report has it.
	StateNone State = "none"
)

// Session is one process running in a PTY.
type Session struct {
	// Question is present only for a live direct task. It is not a terminal prompt.
	Question  *SessionQuestion `json:"question,omitempty"`
	Managed   *ManagedSession  `json:"managed,omitempty"`
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Cwd       string           `json:"cwd"`
	Command   []string         `json:"command"`
	Status    SessionStatus    `json:"status"`
	ExitCode  *int             `json:"exitCode"`
	Cols      int              `json:"cols"`
	Rows      int              `json:"rows"`
	SizeOwner *string          `json:"sizeOwner"`
	Worktree  *string          `json:"worktree"`
	CreatedAt string           `json:"createdAt"`
	// Title is the window title the program last set, or "".
	Title    string   `json:"title"`
	Activity Activity `json:"activity"`
	// ActivityAt is when Activity last changed. RFC 3339, UTC.
	ActivityAt string `json:"activityAt"`
	// State is nil while the program has not reported one. StateAt is when
	// it last did.
	State   *State  `json:"state"`
	StateAt *string `json:"stateAt"`
	// Model is the model the program says it uses, or "".
	Model string `json:"model"`
	// Account is the account that the session's agent runs with, or "" when
	// its program is no agent that has them.
	Account string `json:"account,omitempty"`
	// Conversation is the ID of the conversation the session's agent is in, or
	// "" when it has not said or cannot go on with one.
	Conversation string `json:"conversation,omitempty"`
	// Limited is set when the agent's last turn ended because its account had
	// reached a limit.
	Limited bool `json:"limited,omitempty"`
	// Readable says that agent.open can show the conversation of the agent.
	Readable bool `json:"readable,omitempty"`
	// Opening says that it will be able to, once the agent has started. Until
	// then only the terminal shows what the agent may ask.
	Opening bool `json:"opening,omitempty"`
	// Agents are the subagents that run now.
	Agents []SessionAgent `json:"agents,omitempty"`
	// Asleep is set when the daemon ended the agent because it had nothing to
	// do. Its session is exited, and goes on with session.restart and resume.
	Asleep bool `json:"asleep,omitempty"`
}

// Report is the body of POST /v1/report/<key>, by which a session's program
// says something about itself. What is left out stays as it was.
type Report struct {
	State        *State  `json:"state,omitempty"`
	Model        *string `json:"model,omitempty"`
	Conversation *string `json:"conversation,omitempty"`
	Limited      *bool   `json:"limited,omitempty"`
	// Settled says that nothing goes on in the background and nothing is
	// scheduled. It goes with the state.
	Settled *bool `json:"settled,omitempty"`
}

// Program names a client or a daemon build.
type Program struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// HostOS is the system a daemon runs on, by its GOOS value.
type HostOS string

const (
	Windows HostOS = "windows"
	Linux   HostOS = "linux"
	Darwin  HostOS = "darwin"
)

// Host describes the machine a daemon runs on.
type Host struct {
	Hostname string `json:"hostname"`
	OS       HostOS `json:"os"`
}

type HelloParams struct {
	Protocol VersionRange `json:"protocol"`
	Token    string       `json:"token"`
	Client   Program      `json:"client"`
}

type HelloResult struct {
	TaskAgents   []string `json:"taskAgents,omitempty"`
	RunSlots     int      `json:"runSlots,omitempty"`
	StoreID      string   `json:"storeId,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Protocol     int      `json:"protocol"`
	ClientID     string   `json:"clientId"`
	Daemon       Program  `json:"daemon"`
	Host         Host     `json:"host"`
}

type SessionListResult struct {
	Sessions []Session `json:"sessions"`
}

type SessionCreateParams struct {
	ClaudeStatusLine bool     `json:"claudeStatusLine,omitempty"`
	Cwd              string   `json:"cwd"`
	Cols             int      `json:"cols"`
	Rows             int      `json:"rows"`
	Command          []string `json:"command,omitempty"`
	Task             *string  `json:"task,omitempty"`
	// Files go along with Task, which can be empty then. They are in the
	// directory that HostInfo.Uploads names, and are moved to the session.
	Files []string          `json:"files,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
	Name  string            `json:"name,omitempty"`
	// Account is the ID of the account to use, or "" for the one set for cwd.
	Account string `json:"account,omitempty"`
}

// SessionSleepParams has the minutes an agent rests before it is put to sleep,
// or 0 to never do that.
type SessionSleepParams struct {
	Minutes int `json:"minutes"`
}

type SessionResult struct {
	Session Session `json:"session"`
}

type SessionQuestion struct {
	ID      string `json:"id"`
	Message string `json:"message"`
	Waiting bool   `json:"waiting"`
}

type SessionAnswerParams struct {
	SessionID  string `json:"sessionId"`
	DecisionID string `json:"decisionId"`
	Choice     string `json:"choice"`
}

type SessionRenameParams struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
}

type SessionRestartParams struct {
	SessionID string   `json:"sessionId"`
	Command   []string `json:"command,omitempty"`
	// Account is the ID of the account to use from now on, or "" to keep the
	// one there is.
	Account string `json:"account,omitempty"`
	// Resume goes on with the session's conversation.
	Resume bool `json:"resume,omitempty"`
}

// SessionIDParams is the params of session.close and the data of
// session.closed.
type SessionIDParams struct {
	SessionID string `json:"sessionId"`
}

type TerminalAttachParams struct {
	SessionID  string  `json:"sessionId"`
	FromOffset *uint64 `json:"fromOffset,omitempty"`
	Backlog    *uint64 `json:"backlog,omitempty"`
}

type TerminalAttachResult struct {
	Channel uint32 `json:"channel"`
	Head    uint64 `json:"head"`
}

type TerminalDetachParams struct {
	Channel uint32 `json:"channel"`
}

type TerminalResizeParams struct {
	Channel uint32 `json:"channel"`
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

// Project is a git repository the daemon has been told about.
type Project struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Path      string     `json:"path"`
	Worktrees []Worktree `json:"worktrees"`
}

// Worktree is one worktree of a project. Branch is nil when no branch is
// checked out.
type Worktree struct {
	Path   string  `json:"path"`
	Branch *string `json:"branch"`
	Main   bool    `json:"main"`
	// Title says what is being worked on there, or is "".
	Title string `json:"title"`
	// Foreign says that it was made without Worky, and that nobody has worked
	// in it here.
	Foreign bool `json:"foreign,omitempty"`
}

type ProjectListResult struct {
	Projects []Project `json:"projects"`
}

type ProjectAddParams struct {
	Path string `json:"path"`
}

type ProjectResult struct {
	Project Project `json:"project"`
}

type ProjectRenameParams struct {
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
}

// ProjectIDParams is the params of project.remove and the data of
// project.removed.
type ProjectIDParams struct {
	ProjectID string `json:"projectId"`
}

type WorktreeCreateParams struct {
	ProjectID string `json:"projectId"`
	Branch    string `json:"branch"`
	Base      string `json:"base,omitempty"`
	Path      string `json:"path,omitempty"`
}

type WorktreeResult struct {
	Worktree Worktree `json:"worktree"`
}

type WorktreeRenameParams struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Title     string `json:"title"`
}

type WorktreeKeepParams struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
}

type WorktreeRemoveParams struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Force     bool   `json:"force,omitempty"`
}

// FileType says what a path leads to.
type FileType string

const (
	TypeFile  FileType = "file"
	TypeDir   FileType = "dir"
	TypeOther FileType = "other"
)

// FsEntry is one entry of a directory.
type FsEntry struct {
	Name string   `json:"name"`
	Type FileType `json:"type"`
	Link bool     `json:"link"`
	// Repo is true for a directory that holds a Git checkout. Branch is
	// the branch it is on, and empty when it is on none.
	Repo   bool   `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
}

type FsRootsResult struct {
	Roots []string `json:"roots"`
	Home  string   `json:"home"`
}

// FsPathParams is the params of fs.list, fs.stat, fs.mkdir and fs.watch.
type FsPathParams struct {
	Path string `json:"path"`
}

type FsListResult struct {
	Path      string    `json:"path"`
	Entries   []FsEntry `json:"entries"`
	Truncated bool      `json:"truncated"`
}

type FsStatResult struct {
	Path    string   `json:"path"`
	Type    FileType `json:"type"`
	Link    bool     `json:"link"`
	Size    int64    `json:"size"`
	Mtime   string   `json:"mtime"`
	Version string   `json:"version"`
}

type FsReadParams struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
	Length *int64 `json:"length,omitempty"`
}

// FsReadResult carries file content. Data is base64 on the wire.
type FsReadResult struct {
	Data    []byte `json:"data"`
	Size    int64  `json:"size"`
	Version string `json:"version"`
}

// FsWriteParams carries file content. Data is base64 on the wire.
type FsWriteParams struct {
	Path      string  `json:"path"`
	Data      []byte  `json:"data"`
	Expect    *string `json:"expect,omitempty"`
	Exclusive bool    `json:"exclusive,omitempty"`
	Append    bool    `json:"append,omitempty"`
}

type FsWriteResult struct {
	Size    int64  `json:"size"`
	Version string `json:"version"`
}

type FsRenameParams struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type FsRemoveParams struct {
	Path      string `json:"path"`
	Recursive bool   `json:"recursive,omitempty"`
}

type FsWatchResult struct {
	Watch uint32 `json:"watch"`
}

type FsUnwatchParams struct {
	Watch uint32 `json:"watch"`
}

// FsChanged is the data of fs.changed.
type FsChanged struct {
	Watch uint32   `json:"watch"`
	Names []string `json:"names,omitempty"`
	Ended bool     `json:"ended,omitempty"`
}
