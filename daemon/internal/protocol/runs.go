package protocol

// OrchestrationV1 is an optional extension to the version 1 JSON channel.
const OrchestrationV1 = "orchestration.v1"

const (
	MethodRunCreate             = "run.create"
	MethodRunExtend             = "run.extend"
	MethodRunStart              = "run.start"
	MethodRunCancel             = "run.cancel"
	MethodRunRelease            = "run.release"
	MethodRunList               = "run.list"
	MethodRunGet                = "run.get"
	MethodRunEvents             = "run.events"
	MethodRunSubscribe          = "run.subscribe"
	MethodCommandGet            = "command.get"
	MethodAttemptGet            = "attempt.get"
	MethodAttemptReport         = "attempt.report"
	MethodAttemptAsk            = "attempt.ask"
	MethodAttemptResolveUnknown = "attempt.resolveUnknown"
	MethodDecisionResolve       = "decision.resolve"
	MethodTaskRetry             = "task.retry"
	EventRunChanged             = "run.changed"
)

type TaskMode string

const (
	TaskModeAuto   TaskMode = "auto"
	TaskModeManual TaskMode = "manual"
	TaskModeCheck  TaskMode = "check"
	TaskModeMerge  TaskMode = "merge"
)

type RunStatus string

const (
	RunDraft     RunStatus = "draft"
	RunRunning   RunStatus = "running"
	RunAttention RunStatus = "attention"
	RunSucceeded RunStatus = "succeeded"
	RunFailed    RunStatus = "failed"
	RunCancelled RunStatus = "cancelled"
)

type TaskStatus string

const (
	TaskBlocked          TaskStatus = "blocked"
	TaskBlockedFailed    TaskStatus = "blocked_failed"
	TaskReady            TaskStatus = "ready"
	TaskPreparing        TaskStatus = "preparing"
	TaskLaunching        TaskStatus = "launching"
	TaskRunning          TaskStatus = "running"
	TaskWaitingInput     TaskStatus = "waiting_input"
	TaskResumeReady      TaskStatus = "resume_ready"
	TaskReported         TaskStatus = "reported"
	TaskAwaitingReport   TaskStatus = "awaiting_report"
	TaskCollecting       TaskStatus = "collecting"
	TaskVerifyReady      TaskStatus = "verify_ready"
	TaskVerifying        TaskStatus = "verifying"
	TaskAwaitingApproval TaskStatus = "awaiting_approval"
	TaskConflict         TaskStatus = "conflict"
	TaskPassed           TaskStatus = "passed"
	TaskFailed           TaskStatus = "failed"
	TaskCancelled        TaskStatus = "cancelled"
	TaskStopping         TaskStatus = "stopping"
	TaskUnknown          TaskStatus = "unknown"
)

// EventStatus is the run status or, for a task event, the task status.
type EventStatus string

type ManagedSession struct {
	RunID     string `json:"runId"`
	TaskID    string `json:"taskId"`
	AttemptID string `json:"attemptId"`
	Verifier  bool   `json:"verifier"`
}

type RunPlan struct {
	ProjectID string     `json:"projectId"`
	Title     string     `json:"title"`
	Base      string     `json:"base"`
	Limit     int        `json:"limit"`
	Tasks     []TaskSpec `json:"tasks"`
}

// DependsOn passes code. After only requires a successful result.
type TaskSpec struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Mode                 TaskMode `json:"mode"`
	Spec                 string   `json:"spec,omitempty"`
	Command              []string `json:"command,omitempty"`
	Verify               []string `json:"verify"`
	VerifyTimeoutSeconds int      `json:"verifyTimeoutSeconds,omitempty"`
	DependsOn            []string `json:"dependsOn,omitempty"`
	After                []string `json:"after,omitempty"`
	Paths                []string `json:"paths,omitempty"`
	StrictPaths          bool     `json:"strictPaths,omitempty"`
	Outputs              []string `json:"outputs,omitempty"`
	Approval             bool     `json:"approval,omitempty"`
}

type RunSummary struct {
	Scoped    bool      `json:"scoped,omitempty"`
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	Title     string    `json:"title"`
	Status    RunStatus `json:"status"`
	CreatedAt string    `json:"createdAt"`
	UpdatedAt string    `json:"updatedAt"`
	Seq       int64     `json:"seq"`
	Released  bool      `json:"released"`
	Passed    int       `json:"passed"`
	Total     int       `json:"total"`
}

type Run struct {
	RunSummary
	ProjectPath string         `json:"projectPath"`
	Base        string         `json:"base"`
	BaseSHA     string         `json:"baseSHA"`
	Limit       int            `json:"limit"`
	Tasks       []RunTask      `json:"tasks"`
	Warnings    []string       `json:"warnings,omitempty"`
	Updates     []WorkerUpdate `json:"updates,omitempty"`
	// Limited names the agents that ran into a usage limit. Their queued
	// tasks are held until one of them is retried.
	Limited []Agent `json:"limited,omitempty"`
}

type UpdateTopic string
type UpdateState string

const (
	TopicInterface UpdateTopic = "interface"
	TopicChange    UpdateTopic = "change"
	TopicDecision  UpdateTopic = "decision"
	TopicResult    UpdateTopic = "result"
	TopicBlocker   UpdateTopic = "blocker"

	UpdateSent    UpdateState = "sent"
	UpdateFetched UpdateState = "fetched"
	UpdateApplied UpdateState = "applied"
	UpdateSkipped UpdateState = "skipped"
	UpdateExpired UpdateState = "expired"
)

// A worker update is a targeted fact, never an instruction or an approval.
// The sequence of the send event is its stable ID within the run.
type WorkerUpdate struct {
	Seq     int64       `json:"seq"`
	From    string      `json:"from"`
	To      string      `json:"to"`
	Topic   UpdateTopic `json:"topic"`
	Message string      `json:"message"`
	State   UpdateState `json:"state"`
}

// WorkerRequest belongs to the local, grant-scoped HTTP endpoint. The
// daemon derives the run, sender and attempt from the grant alone.
type WorkerRequest struct {
	Kind    string      `json:"kind"`
	Message string      `json:"message,omitempty"`
	To      string      `json:"to,omitempty"`
	Topic   UpdateTopic `json:"topic,omitempty"`
	Seq     int64       `json:"seq,omitempty"`
}

type RunTask struct {
	TaskSpec
	Status  TaskStatus `json:"status"`
	Reason  string     `json:"reason,omitempty"`
	Attempt *Attempt   `json:"attempt,omitempty"`
}

type Attempt struct {
	ID              string    `json:"id"`
	Generation      int       `json:"generation"`
	InputSHA        string    `json:"inputSHA"`
	Parents         []string  `json:"parents,omitempty"`
	Worktree        string    `json:"worktree,omitempty"`
	Branch          string    `json:"branch,omitempty"`
	VerifyPath      string    `json:"verifyPath"`
	SessionID       string    `json:"sessionId,omitempty"`
	VerifySessionID string    `json:"verifySessionId,omitempty"`
	PID             int       `json:"pid,omitempty"`
	ExitCode        *int      `json:"exitCode,omitempty"`
	VerifyExitCode  *int      `json:"verifyExitCode,omitempty"`
	OutputSHA       string    `json:"outputSHA,omitempty"`
	Summary         string    `json:"summary,omitempty"`
	Changes         []string  `json:"changes,omitempty"`
	MoreChanges     bool      `json:"moreChanges,omitempty"`
	VerifyLog       string    `json:"verifyLog,omitempty"`
	Decision        *Decision `json:"decision,omitempty"`
	StartedAt       string    `json:"startedAt"`
	FinishedAt      string    `json:"finishedAt,omitempty"`
}

type Decision struct {
	Manual     bool   `json:"manual,omitempty"`
	Async      bool   `json:"async,omitempty"`
	ID         string `json:"id"`
	Question   string `json:"question"`
	ArtifactID string `json:"artifactId,omitempty"`
	Answer     string `json:"answer,omitempty"`
	ClientID   string `json:"clientId,omitempty"`
}

type RunEvent struct {
	RunReceipt
	At        string      `json:"at"`
	Kind      string      `json:"kind"`
	Status    EventStatus `json:"status"`
	TaskID    string      `json:"taskId,omitempty"`
	AttemptID string      `json:"attemptId,omitempty"`
	ClientID  string      `json:"clientId,omitempty"`
	Message   string      `json:"message,omitempty"`
}

// RunReceipt is also the high water mark carried by a run.changed hint.
type RunReceipt struct {
	RunID string `json:"runId"`
	Seq   int64  `json:"seq"`
}

type RunCommand struct {
	StoreID     string     `json:"storeId"`
	CommandID   string     `json:"commandId"`
	Plan        *RunPlan   `json:"plan,omitempty"`
	Tasks       []TaskSpec `json:"tasks,omitempty"`
	JoinInto    string     `json:"joinInto,omitempty"`
	RunID       string     `json:"runId,omitempty"`
	ExpectedSeq int64      `json:"expectedSeq,omitempty"`
	TaskID      string     `json:"taskId,omitempty"`
	AttemptID   string     `json:"attemptId,omitempty"`
	Generation  int        `json:"generation,omitempty"`
	DecisionID  string     `json:"decisionId,omitempty"`
	ArtifactID  string     `json:"artifactId,omitempty"`
	Choice      string     `json:"choice,omitempty"`
	Message     string     `json:"message,omitempty"`
}

type RunQuery struct {
	OpenOnly  bool   `json:"openOnly,omitempty"`
	RunID     string `json:"runId,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Before    int64  `json:"before,omitempty"`
	AfterSeq  int64  `json:"afterSeq,omitempty"`
	CommandID string `json:"commandId,omitempty"`
	AttemptID string `json:"attemptId,omitempty"`
}

type RunListResult struct {
	Runs []RunSummary `json:"runs"`
	Next int64        `json:"next,omitempty"`
}

type RunEventsResult struct {
	Events []RunEvent `json:"events"`
	Seq    int64      `json:"seq"`
}
