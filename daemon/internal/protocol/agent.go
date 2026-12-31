package protocol

// The agent view is an optional extension of v1. Its methods are among the
// capabilities in hello. With it an app draws the conversation of a session's
// agent itself, answers what the agent asks and sends it messages. The
// terminal is there all the same, and shows what this cannot.
//
// Nothing here is about one agent. What an agent does not have is left out.
const (
	MethodAgentSubscribe = "agent.subscribe"
	MethodAgentOpen      = "agent.open"
	MethodAgentMore      = "agent.more"
	MethodAgentClose     = "agent.close"
	MethodAgentRead      = "agent.read"
	MethodAgentFollow    = "agent.follow"
	MethodAgentUnfollow  = "agent.unfollow"
	MethodAgentAnswer    = "agent.answer"
	MethodAgentHandBack  = "agent.handBack"
	MethodAgentSend      = "agent.send"
	MethodAgentTakeBack  = "agent.takeBack"
	MethodAgentInterrupt = "agent.interrupt"
	MethodAgentSetMode   = "agent.setMode"
	MethodAgentSetModel  = "agent.setModel"
	MethodAgentCommands  = "agent.commands"
	MethodAgentContext   = "agent.context"
	MethodAgentPicture   = "agent.picture"

	// AgentModelVersions says that agent.setModel takes one version of a model,
	// also when that is not the newest of its kind.
	AgentModelVersions = "agent.modelVersions"

	EventAgentChanged = "agent.changed"
	EventAgentOutput  = "agent.output"
)

// AgentMethods are the ones that work with at least one agent.
var AgentMethods = []string{
	MethodAgentSubscribe, MethodAgentOpen, MethodAgentMore, MethodAgentClose, MethodAgentRead, MethodAgentFollow,
	MethodAgentUnfollow, MethodAgentAnswer, MethodAgentHandBack, MethodAgentSend, MethodAgentTakeBack,
	MethodAgentInterrupt, MethodAgentSetMode, MethodAgentSetModel, MethodAgentCommands, MethodAgentContext,
	MethodAgentPicture,
}

// MaxAgentMessage is the most text one agent.send or agent.answer carries, in
// bytes of UTF-8.
const MaxAgentMessage = 64 << 10

// SessionAgent is a subagent that runs in a session, for a list of sessions.
type SessionAgent struct {
	ID string `json:"id"`
	// Name is its kind and the start of its ID, such as explore-a426. No other
	// subagent of the session has the same.
	Name string `json:"name"`
	// Title is what it was started for.
	Title     string `json:"title"`
	StartedAt string `json:"startedAt"`
	// Waiting is set while it waits for an answer.
	Waiting bool `json:"waiting,omitempty"`
}

// AgentText is a text that may have been cut. It can hold SGR sequences, which
// set colors, and no other control sequence.
type AgentText struct {
	Text string `json:"text"`
	// Lines is how many the whole text has.
	Lines int `json:"lines"`
	// More is what agent.read takes to read the whole text. It is left out when
	// nothing was cut.
	More string `json:"more,omitempty"`
}

// AgentStepKind is what a step is. There can be more kinds than these.
type AgentStepKind string

const (
	StepPrompt     AgentStepKind = "prompt"     // what the user said
	StepText       AgentStepKind = "text"       // what the agent said, as Markdown
	StepThinking   AgentStepKind = "thinking"   // often without its text
	StepTool       AgentStepKind = "tool"       // has Tool
	StepCommand    AgentStepKind = "command"    // a command of the agent's program and what it put out
	StepCompaction AgentStepKind = "compaction" // the conversation was made shorter
	StepError      AgentStepKind = "error"      // the turn failed
	StepNotice     AgentStepKind = "notice"     // anything else worth a line
)

// AgentState is how far a step or a task is.
type AgentState string

const (
	AgentWaiting AgentState = "waiting" // for the user's leave or answer
	AgentRunning AgentState = "running"
	AgentDone    AgentState = "done"
	AgentFailed  AgentState = "failed"
	AgentStopped AgentState = "stopped" // by the user, before it was done
	AgentRefused AgentState = "refused" // by the user or a rule, before it began
)

// AgentStep is one step of a conversation.
type AgentStep struct {
	// ID stays the same while a view is open.
	ID string `json:"id"`
	// Pos says where the step belongs: steps are shown from the lowest to the
	// highest. It does not change while a view is open.
	Pos   float64       `json:"pos"`
	Kind  AgentStepKind `json:"kind"`
	State AgentState    `json:"state"`
	// At is when it began. RFC 3339, UTC.
	At string `json:"at"`
	// Ms is how long it took, once that is known.
	Ms int64 `json:"ms,omitempty"`
	// Title is one line for a StepCommand, such as /context, and for kinds that
	// a client does not know.
	Title string     `json:"title,omitempty"`
	Text  *AgentText `json:"text,omitempty"`
	Tool  *AgentTool `json:"tool,omitempty"`
	// Images is how many pictures came with a StepPrompt.
	Images int `json:"images,omitempty"`
	// Pictures are the ones of Images that agent.picture gives.
	Pictures []AgentPicture `json:"pictures,omitempty"`
	// TokensBefore and TokensAfter are the size of a conversation around a
	// StepCompaction.
	TokensBefore int64 `json:"tokensBefore,omitempty"`
	TokensAfter  int64 `json:"tokensAfter,omitempty"`
	// Quiet is set for what is only shown when everything is.
	Quiet bool `json:"quiet,omitempty"`
}

// AgentPicture is a picture in a conversation.
type AgentPicture struct {
	// Ref is what agent.picture takes.
	Ref string `json:"ref"`
	// Type is its media type, such as image/png.
	Type string `json:"type"`
}

// AgentToolType is what a tool does, for how it is shown. There can be more
// types than these.
type AgentToolType string

const (
	ToolCommand  AgentToolType = "command"
	ToolRead     AgentToolType = "read"
	ToolEdit     AgentToolType = "edit" // has Patch
	ToolSearch   AgentToolType = "search"
	ToolWeb      AgentToolType = "web"
	ToolMCP      AgentToolType = "mcp"
	ToolAgent    AgentToolType = "agent" // starts a subagent, which is the task TaskID
	ToolTodos    AgentToolType = "todos" // has Todos
	ToolQuestion AgentToolType = "question"
	ToolPlan     AgentToolType = "plan"
	ToolHook     AgentToolType = "hook" // the user's own command, which the agent's program ran
	ToolOther    AgentToolType = "other"
)

// AgentTool is what a StepTool, or an ask, is about.
type AgentTool struct {
	// Name is what the agent's program calls it, or the server of a ToolMCP.
	Name string        `json:"name"`
	Type AgentToolType `json:"type"`
	// What is one line that says what it works on. A file is relative to the
	// session's directory when it is in there.
	What string `json:"what"`
	// Path is the file that it works on, if it is one.
	Path   string     `json:"path,omitempty"`
	Input  *AgentText `json:"input,omitempty"`
	Output *AgentText `json:"output,omitempty"`
	// Pictures are what the tool gave the agent to see. Output has [image] in the
	// place of each.
	Pictures []AgentPicture `json:"pictures,omitempty"`
	// Patch is what changed in the file, in git's format without the header. Of
	// several files, each part begins with the lines --- and +++.
	Patch   *AgentText `json:"patch,omitempty"`
	Added   int        `json:"added,omitempty"`
	Removed int        `json:"removed,omitempty"`
	// ExitCode is the one of a ToolCommand, when it is known.
	ExitCode *int `json:"exitCode,omitempty"`
	// Count is how much a search found.
	Count *int        `json:"count,omitempty"`
	Todos []AgentTodo `json:"todos,omitempty"`
	// TaskID is the task that goes on when the step is done.
	TaskID string `json:"taskId,omitempty"`
}

// AgentTodoState is how far something on the agent's own list is.
type AgentTodoState string

const (
	AgentTodoOpen  AgentTodoState = "open"
	AgentTodoDoing AgentTodoState = "doing"
	AgentTodoDone  AgentTodoState = "done"
)

type AgentTodo struct {
	Text  string         `json:"text"`
	State AgentTodoState `json:"state"`
}

// AgentTaskType is what goes on beside the conversation.
type AgentTaskType string

const (
	TaskAgent   AgentTaskType = "agent"   // a subagent, whose steps agent.open gives
	TaskCommand AgentTaskType = "command" // whose output agent.follow gives
	TaskOther   AgentTaskType = "other"
)

// AgentTask is a subagent or a command in the background.
type AgentTask struct {
	ID   string        `json:"id"`
	Type AgentTaskType `json:"type"`
	// Name is the one of SessionAgent, or "" for what is no subagent.
	Name string `json:"name"`
	// Title is what a subagent was started for, or the command, in one line.
	Title string `json:"title"`
	// Input is all that a subagent was told, or the whole command.
	Input     *AgentText `json:"input,omitempty"`
	State     AgentState `json:"state"`
	StartedAt string     `json:"startedAt"`
	EndedAt   string     `json:"endedAt,omitempty"`
	// StepID is the step that started it, if that is in this conversation.
	StepID string `json:"stepId,omitempty"`
	// Tools and Tokens are what a subagent has used.
	Tools    int   `json:"tools,omitempty"`
	Tokens   int64 `json:"tokens,omitempty"`
	ExitCode *int  `json:"exitCode,omitempty"`
}

// AgentMode is what an agent may do without asking.
type AgentMode string

const (
	ModeAsk     AgentMode = "ask"     // it asks before it changes or runs something
	ModeEdits   AgentMode = "edits"   // it may change files
	ModeSandbox AgentMode = "sandbox" // it may do anything in its directory, and asks beyond that
	ModePlan    AgentMode = "plan"    // it only makes a plan
	ModeAuto    AgentMode = "auto"    // something else than the user decides what needs asking
	ModeDeny    AgentMode = "deny"    // what is not allowed is refused, and nothing asked
	ModeAll     AgentMode = "all"     // it may do anything
)

// AgentAbility is something a client can do with a session.
type AgentAbility string

const (
	CanSend      AgentAbility = "send"
	CanSendNow   AgentAbility = "send_now" // agent.send with now
	CanSendFiles AgentAbility = "send_files"
	CanInterrupt AgentAbility = "interrupt"
	CanSetMode   AgentAbility = "set_mode"
	CanSetModel  AgentAbility = "set_model"
	CanCommands  AgentAbility = "commands"
	CanContext   AgentAbility = "context"
)

// AgentStatus is what holds for an agent now.
type AgentStatus struct {
	// Conversation is the one the steps are from.
	Conversation string `json:"conversation"`
	// Mode is nil when it is not known.
	Mode *AgentMode `json:"mode"`
	// Modes are the ones that agent.setMode takes.
	Modes []AgentMode `json:"modes"`
	// Model and Effort are "" when they are not known.
	Model   string        `json:"model"`
	Effort  string        `json:"effort"`
	Context *AgentContext `json:"context"`
	// Now is what goes on, or nil when nothing does.
	Now   *AgentNow      `json:"now"`
	Asks  []AgentAsk     `json:"asks"`
	Queue []AgentMessage `json:"queue"`
	Can   []AgentAbility `json:"can"`
	// Draft says that there seems to be text in the terminal that was not sent.
	Draft bool `json:"draft,omitempty"`
}

// AgentContext is how full the agent's memory of the conversation is.
type AgentContext struct {
	Tokens int64 `json:"tokens"`
	// UsedPercent is of what there is before the conversation is compacted.
	UsedPercent float64 `json:"usedPercent"`
	// Window is how many tokens the model takes, or 0 when that is not known.
	Window int64 `json:"window,omitempty"`
}

// AgentDoing is what an agent does. There can be more than these.
type AgentDoing string

const (
	DoingThink   AgentDoing = "thinking" // it is not known what it writes, or whether it does
	DoingWrite   AgentDoing = "writing"
	DoingTool    AgentDoing = "tool"
	DoingAsk     AgentDoing = "asking"
	DoingAgents  AgentDoing = "agents" // its turn is over and subagents run
	DoingCompact AgentDoing = "compacting"
)

// AgentNow is what goes on in a conversation.
type AgentNow struct {
	// Turn is what agent.interrupt takes, or "" when there is nothing to
	// interrupt.
	Turn  string     `json:"turn"`
	Doing AgentDoing `json:"doing"`
	// Text is what the agent says that it does, or "".
	Text      string `json:"text"`
	StartedAt string `json:"startedAt"`
	// TokensIn and TokensOut are those of the turn so far.
	TokensIn  int64 `json:"tokensIn"`
	TokensOut int64 `json:"tokensOut"`
}

// AgentMessage is a message that the agent has not read yet.
type AgentMessage struct {
	// ID is the one from agent.send, or one of the daemon's for a message that
	// was typed in the terminal.
	ID    string `json:"id"`
	Text  string `json:"text"`
	Files int    `json:"files,omitempty"`
	// Fixed says that the agent has it already, so that agent.takeBack cannot.
	Fixed bool `json:"fixed,omitempty"`
}

// AgentAskKind is what an agent wants from its user. There can be more kinds
// than these.
type AgentAskKind string

const (
	AskPermission AgentAskKind = "permission" // to use Tool. Has Choices
	AskPlan       AgentAskKind = "plan"       // to carry out the plan in Text. Has Choices
	AskQuestion   AgentAskKind = "question"   // has Questions
	AskTrust      AgentAskKind = "trust"      // to start in the directory in Text. Has Choices
	AskOther      AgentAskKind = "other"      // something only the terminal can show
)

// AgentAsk is something that an agent waits for its user to answer.
type AgentAsk struct {
	// ID is of this one request. An answer names it, and reaches no other.
	ID   string       `json:"id"`
	Kind AgentAskKind `json:"kind"`
	At   string       `json:"at"`
	// Here says that agent.answer can answer it. Otherwise the terminal shows
	// it, and only there it can be answered.
	Here bool `json:"here"`
	// Optional says that the agent goes on without an answer. Messages can be
	// sent meanwhile.
	Optional bool `json:"optional,omitempty"`
	// TaskID is the subagent that asks. It is left out for the agent itself.
	TaskID string `json:"taskId,omitempty"`
	// StepID is the step that waits for this.
	StepID string `json:"stepId,omitempty"`
	// Text is a plan, or what the agent says about a tool, or left out.
	Text      *AgentText      `json:"text,omitempty"`
	Tool      *AgentTool      `json:"tool,omitempty"`
	Choices   []AgentChoice   `json:"choices,omitempty"`
	Questions []AgentQuestion `json:"questions,omitempty"`
}

// AgentDecision is what a choice comes to.
type AgentDecision string

const (
	Allow AgentDecision = "allow"
	Deny  AgentDecision = "deny"
)

// AgentScope is how long a rule holds.
type AgentScope string

const (
	ScopeSession AgentScope = "session"
	ScopeProject AgentScope = "project" // for this user in this project
	ScopeUser    AgentScope = "user"
)

// AgentChoice is one way to answer. What it does beside the decision is said
// in the other fields, for the client to put in words.
type AgentChoice struct {
	ID       string        `json:"id"`
	Decision AgentDecision `json:"decision"`
	// Rule is what is not asked about again, such as "pnpm test *" or a
	// directory, and Scope how long.
	Rule  string     `json:"rule,omitempty"`
	Scope AgentScope `json:"scope,omitempty"`
	// Mode is the mode that the agent goes over to.
	Mode AgentMode `json:"mode,omitempty"`
	// Reply says that agent.answer takes a text, which the agent reads.
	Reply bool `json:"reply,omitempty"`
}

type AgentQuestion struct {
	ID string `json:"id"`
	// Title is a word or two for a tab.
	Title   string        `json:"title"`
	Text    string        `json:"text"`
	Options []AgentOption `json:"options"`
	// Many says that more than one option can be chosen.
	Many bool `json:"many,omitempty"`
	// Other says that a text of the user's own is an answer as well.
	Other bool `json:"other,omitempty"`
}

type AgentOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Text says more about it, or is "".
	Text string `json:"text"`
}

type AgentOpenParams struct {
	SessionID string `json:"sessionId"`
	// AgentID opens the conversation of a subagent, the ID of a TaskAgent.
	AgentID string `json:"agentId,omitempty"`
	// Limit is the most steps wanted, from the end. 0 is for 60.
	Limit int `json:"limit,omitempty"`
}

type AgentOpenResult struct {
	View uint32 `json:"view"`
	// Status and Tasks are left out for a subagent, and Tasks when there are
	// none.
	Status *AgentStatus `json:"status,omitempty"`
	Steps  []AgentStep  `json:"steps"`
	Tasks  []AgentTask  `json:"tasks,omitempty"`
	// Before is what agent.more takes for the steps before these. It is left
	// out when there are none.
	Before string `json:"before,omitempty"`
	// Files is a directory of the daemon's for what is sent to the agent. It
	// is removed with the session.
	Files string `json:"files,omitempty"`
}

type AgentMoreParams struct {
	View   uint32 `json:"view"`
	Before string `json:"before"`
	Limit  int    `json:"limit,omitempty"`
}

type AgentMoreResult struct {
	Steps  []AgentStep `json:"steps"`
	Before string      `json:"before,omitempty"`
}

type AgentViewParams struct {
	View uint32 `json:"view"`
}

// AgentAppend adds to the end of a step's Text.
type AgentAppend struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// AgentChanged is the data of agent.changed. What is left out has not changed.
type AgentChanged struct {
	View uint32 `json:"view"`
	// Reset says that this is everything, as from agent.open, and that what the
	// client had is dropped.
	Reset  bool         `json:"reset,omitempty"`
	Status *AgentStatus `json:"status,omitempty"`
	// Steps and Tasks are new, or whole in place of those with the same ID.
	Steps  []AgentStep   `json:"steps,omitempty"`
	Append []AgentAppend `json:"append,omitempty"`
	Tasks  []AgentTask   `json:"tasks,omitempty"`
	// Gone has the IDs of steps and tasks that are no more.
	Gone []string `json:"gone,omitempty"`
	// Before comes with Reset only.
	Before string `json:"before,omitempty"`
}

type AgentReadParams struct {
	SessionID string `json:"sessionId"`
	// Ref is the More of a text, or the Next of the last part.
	Ref string `json:"ref"`
}

type AgentReadResult struct {
	Text string `json:"text"`
	Next string `json:"next,omitempty"`
}

type AgentPictureParams struct {
	SessionID string `json:"sessionId"`
	// Ref is the one of an AgentPicture.
	Ref string `json:"ref"`
}

type AgentPictureResult struct {
	// Path is a file on the daemon's machine, for fs.read. One that the daemon
	// made for this is removed with the session.
	Path string `json:"path"`
}

type AgentFollowParams struct {
	View uint32 `json:"view"`
	// ID is the one of a StepTool of the type ToolCommand that runs, or of a
	// TaskCommand.
	ID string `json:"id"`
}

// AgentOutput is a piece of what a command puts out. It is the result of
// agent.follow and, with View and ID, the data of agent.output.
type AgentOutput struct {
	View uint32 `json:"view"`
	ID   string `json:"id"`
	// Text goes behind the text of before.
	Text string `json:"text"`
	// Skipped says that something was left out in front of Text.
	Skipped bool `json:"skipped,omitempty"`
	// Ended says that nothing more comes.
	Ended bool `json:"ended,omitempty"`
	// More is what agent.read takes to read all there is so far. It comes with
	// the result only.
	More string `json:"more,omitempty"`
}

type AgentAnswerParams struct {
	SessionID string `json:"sessionId"`
	AskID     string `json:"askId"`
	// Choice is the ID of an AgentChoice, and Text the reply to it.
	Choice string `json:"choice,omitempty"`
	Text   string `json:"text,omitempty"`
	// Answers has one for every AgentQuestion.
	Answers []AgentAnswer `json:"answers,omitempty"`
}

type AgentAnswer struct {
	QuestionID string `json:"questionId"`
	// Options are the IDs of those chosen, and Text is the user's own.
	Options []string `json:"options"`
	Text    string   `json:"text,omitempty"`
}

type AgentHandBackParams struct {
	SessionID string `json:"sessionId"`
	// AskID is left out for all there are.
	AskID string `json:"askId,omitempty"`
}

type AgentSendParams struct {
	SessionID string `json:"sessionId"`
	// ID is made by the client. Sending again with the same one does not do it
	// twice.
	ID   string `json:"id"`
	Text string `json:"text"`
	// Files are paths on the daemon's machine.
	Files []string `json:"files,omitempty"`
	// Now has an agent that works read it at its next step, and not only when
	// its turn is over.
	Now bool `json:"now,omitempty"`
	// Clear throws away what is in the terminal and was not sent.
	Clear bool `json:"clear,omitempty"`
}

type AgentSendResult struct {
	// Queued says that the message waits in the queue.
	Queued bool `json:"queued"`
}

type AgentTakeBackParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
}

type AgentTakeBackResult struct {
	Text  string   `json:"text"`
	Files []string `json:"files"`
}

type AgentInterruptParams struct {
	SessionID string `json:"sessionId"`
	// Turn is the one in AgentNow.
	Turn string `json:"turn"`
}

type AgentSetModeParams struct {
	SessionID string    `json:"sessionId"`
	Mode      AgentMode `json:"mode"`
}

type AgentSetModelParams struct {
	SessionID string `json:"sessionId"`
	// Model is a name that the agent's program takes. Effort is left out to
	// keep the one there is.
	Model  string `json:"model"`
	Effort string `json:"effort,omitempty"`
}

type AgentCommandsParams struct {
	SessionID string `json:"sessionId"`
}

type AgentCommandsResult struct {
	Commands []AgentCommand `json:"commands"`
}

type AgentContextParams struct {
	SessionID string `json:"sessionId"`
}

// AgentContextResult is what fills the context, by the agent's own estimate.
type AgentContextResult struct {
	Tokens int64 `json:"tokens"`
	Window int64 `json:"window"`
	// Parts are in the order of the agent's program, and add up to the window.
	Parts []AgentContextPart `json:"parts"`
}

// AgentContextPart is one kind of what is in the context, or could be.
type AgentContextPart struct {
	// ID is the program's own, such as "messages" or "mcp_tools". There can be
	// others than a client knows, for which it has the name.
	ID   string `json:"id"`
	Name string `json:"name"`
	// State is "used", "free", or "kept" for what the program does not fill.
	State  string `json:"state"`
	Tokens int64  `json:"tokens"`
	// Items are what the part consists of, the largest first, where that is known.
	Items []AgentContextItem `json:"items,omitempty"`
}

type AgentContextItem struct {
	Name   string `json:"name"`
	Tokens int64  `json:"tokens"`
}

// AgentCommand is what a message can start with to have the agent's program do
// something.
type AgentCommand struct {
	// Name is without the slash in front.
	Name string `json:"name"`
	// Text says what it does, in the words of the agent's program.
	Text string `json:"text"`
	// Hint says what can follow the name, or is "".
	Hint string `json:"hint"`
	// Terminal says that it shows something in the terminal that waits for
	// keys there.
	Terminal bool `json:"terminal,omitempty"`
}
