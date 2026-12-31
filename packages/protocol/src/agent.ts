// The conversation of a session's agent, for an app to draw. See ../README.md
// for the meaning of each message. The Go side is
// daemon/internal/protocol/agent.go. Change both together.

type Empty = Record<string, never>;

/** The most text one `agent.send` or `agent.answer` carries, in bytes of UTF-8. */
export const MAX_AGENT_MESSAGE = 64 * 1024;

/** A subagent that runs in a session, for a list of sessions. */
export interface SessionAgent {
  id: string;
  /** Its kind and the start of its id, such as explore-a426. No other subagent of the session has the same. */
  name: string;
  /** What it was started for. */
  title: string;
  startedAt: string;
  /** It waits for an answer. */
  waiting?: boolean;
}

/** A text that may have been cut. It can hold SGR sequences, which set colors, and no other control sequence. */
export interface AgentText {
  text: string;
  /** How many the whole text has. */
  lines: number;
  /** What `agent.read` takes to read the whole text. Absent when nothing was cut. */
  more?: string;
}

/** What a step is. There can be more kinds than these: show those by their title and text. */
export type AgentStepKind = "prompt" | "text" | "thinking" | "tool" | "command" | "compaction" | "error" | "notice";

/**
 * How far a step or a task is. "waiting" is for the user's leave or answer.
 * "stopped" is by the user before it was done, and "refused" before it began.
 */
export type AgentState = "waiting" | "running" | "done" | "failed" | "stopped" | "refused";

export interface AgentStep {
  /** Stays the same while a view is open. */
  id: string;
  /** Steps are shown from the lowest to the highest. It does not change while a view is open. */
  pos: number;
  kind: AgentStepKind;
  state: AgentState;
  /** When it began. RFC 3339, UTC. */
  at: string;
  /** How long it took, once that is known. */
  ms?: number;
  /** One line for a command, such as /context, and for kinds a client does not know. */
  title?: string;
  /** Markdown for the kind "text". */
  text?: AgentText;
  /** What the kind "tool" is about. */
  tool?: AgentTool;
  /** How many pictures came with a prompt. */
  images?: number;
  /** The ones of them that `agent.picture` gives. */
  pictures?: AgentPicture[];
  /** Size of the conversation before and after a compaction. */
  tokensBefore?: number;
  tokensAfter?: number;
  /** Only shown when everything is. */
  quiet?: boolean;
}

/** A picture in a conversation. */
export interface AgentPicture {
  /** What `agent.picture` takes. */
  ref: string;
  /** Its media type, such as image/png. */
  type: string;
}

/** What a tool does, for how it is shown. There can be more types than these. */
export type AgentToolType =
  | "command"
  | "read"
  | "edit"
  | "search"
  | "web"
  | "mcp"
  | "agent"
  | "todos"
  | "question"
  | "plan"
  | "hook"
  | "other";

export interface AgentTool {
  /** What the agent's program calls it, or the server of an "mcp" tool. */
  name: string;
  type: AgentToolType;
  /** One line that says what it works on. A file is relative to the session's directory when it is in there. */
  what: string;
  /** The file it works on, if it is one. */
  path?: string;
  input?: AgentText;
  output?: AgentText;
  /** What the tool gave the agent to see. The output has [image] in the place of each. */
  pictures?: AgentPicture[];
  /** What changed in the file, in git's format without the header. */
  patch?: AgentText;
  added?: number;
  removed?: number;
  /** Of a command, when it is known. */
  exitCode?: number;
  /** How much a search found. */
  count?: number;
  todos?: AgentTodo[];
  /** The task that goes on when the step is done. */
  taskId?: string;
}

export interface AgentTodo {
  text: string;
  state: "open" | "doing" | "done";
}

/** A subagent or a command in the background. */
export interface AgentTask {
  id: string;
  /** `agent.open` gives the steps of an "agent", and `agent.follow` the output of a "command". */
  type: "agent" | "command" | "other";
  /** The one of SessionAgent, or "" for what is no subagent. */
  name: string;
  /** What a subagent was started for, or the command, in one line. */
  title: string;
  /** All that a subagent was told, or the whole command. */
  input?: AgentText;
  state: AgentState;
  startedAt: string;
  endedAt?: string;
  /** The step that started it, if that is in this conversation. */
  stepId?: string;
  /** What a subagent has used. */
  tools?: number;
  tokens?: number;
  exitCode?: number;
}

/**
 * What an agent may do without asking. "ask": nothing that changes or runs
 * something. "edits": change files. "sandbox": anything in its directory. "plan": only make a plan. "auto": what
 * something else than the user decides. "deny": what is allowed, and the rest
 * is refused. "all": anything.
 */
export type AgentMode = "ask" | "edits" | "sandbox" | "plan" | "auto" | "deny" | "all";

/** Something a client can do with a session. */
export type AgentAbility =
  | "send"
  | "send_now"
  | "send_files"
  | "interrupt"
  | "set_mode"
  | "set_model"
  | "commands"
  | "context";

/** What holds for an agent now. */
export interface AgentStatus {
  /** The conversation the steps are from. */
  conversation: string;
  /** Null when it is not known. */
  mode: AgentMode | null;
  /** The ones that `agent.setMode` takes. */
  modes: AgentMode[];
  /** Both "" when they are not known. */
  model: string;
  effort: string;
  context: AgentContext | null;
  /** What goes on, or null when nothing does. */
  now: AgentNow | null;
  asks: AgentAsk[];
  queue: AgentMessage[];
  can: AgentAbility[];
  /** There seems to be text in the terminal that was not sent. */
  draft?: boolean;
}

/** How full the agent's memory of the conversation is. */
export interface AgentContext {
  tokens: number;
  /** Of what there is before the conversation is compacted. */
  usedPercent: number;
  /** How many tokens the model takes, where that is known. */
  window?: number;
}

/** What fills the context, by the agent's own estimate. */
export interface AgentContextResult {
  tokens: number;
  window: number;
  /** In the order of the agent's program. They add up to the window. */
  parts: AgentContextPart[];
}

/** One kind of what is in the context, or could be. */
export interface AgentContextPart {
  /** The program's own, such as "messages" or "mcp_tools". There can be more than a client knows. */
  id: string;
  name: string;
  /** "used", "free", or "kept" for what the program does not fill. */
  state: string;
  tokens: number;
  /** What it consists of, the largest first, where that is known. */
  items?: AgentContextItem[];
}

export interface AgentContextItem {
  name: string;
  tokens: number;
}

/** What goes on in a conversation. */
export interface AgentNow {
  /** What `agent.interrupt` takes, or "" when there is nothing to interrupt. */
  turn: string;
  /** "agents": its turn is over and subagents run. There can be more than these. */
  doing: "thinking" | "writing" | "tool" | "asking" | "agents" | "compacting";
  /** What the agent says that it does, or "". */
  text: string;
  startedAt: string;
  /** Of the turn so far. */
  tokensIn: number;
  tokensOut: number;
}

/** A message that the agent has not read yet. */
export interface AgentMessage {
  /** The one from `agent.send`, or one of the daemon's for a message typed in the terminal. */
  id: string;
  text: string;
  files?: number;
  /** The agent has it already, so that `agent.takeBack` cannot. */
  fixed?: boolean;
}

/** Something that an agent waits for its user to answer. */
export interface AgentAsk {
  /** Of this one request. An answer names it, and reaches no other. */
  id: string;
  /**
   * "permission" to use the tool and "plan" to carry out the text have choices.
   * "question" has questions. "trust" to start in the directory in the text has
   * choices. "other" can only be answered in the terminal, and so are kinds a
   * client does not know.
   */
  kind: "permission" | "plan" | "question" | "trust" | "other";
  at: string;
  /** `agent.answer` can answer it. Otherwise only the terminal shows it. */
  here: boolean;
  /** The agent goes on without an answer. Messages can be sent meanwhile. */
  optional?: boolean;
  /** The subagent that asks. Absent for the agent itself. */
  taskId?: string;
  /** The step that waits for this. */
  stepId?: string;
  /** A plan, or what the agent says about a tool. */
  text?: AgentText;
  tool?: AgentTool;
  choices?: AgentChoice[];
  questions?: AgentQuestion[];
}

/** One way to answer. The client puts what it does in words. */
export interface AgentChoice {
  id: string;
  decision: "allow" | "deny";
  /** What is not asked about again, such as "pnpm test *" or a directory. */
  rule?: string;
  /** How long the rule holds. "project" is for this user in this project. */
  scope?: "session" | "project" | "user";
  /** The mode that the agent goes over to. */
  mode?: AgentMode;
  /** `agent.answer` takes a text, which the agent reads. */
  reply?: boolean;
}

export interface AgentQuestion {
  id: string;
  /** A word or two for a tab. */
  title: string;
  text: string;
  options: AgentOption[];
  /** More than one option can be chosen. */
  many?: boolean;
  /** A text of the user's own is an answer as well. */
  other?: boolean;
}

export interface AgentOption {
  id: string;
  label: string;
  /** Says more about it, or "". */
  text: string;
}

export interface AgentOpenResult {
  view: number;
  /** Absent for a subagent. */
  status?: AgentStatus;
  steps: AgentStep[];
  /** Absent when there are none, and for a subagent. */
  tasks?: AgentTask[];
  /** What `agent.more` takes for the steps before these. Absent when there are none. */
  before?: string;
  /** A directory of the daemon's for what is sent to the agent. It is removed with the session. */
  files?: string;
}

/** Data of `agent.changed`. What is absent has not changed. */
export interface AgentChanged {
  view: number;
  /** This is everything, as from `agent.open`. What there was is dropped. */
  reset?: boolean;
  status?: AgentStatus;
  /** New, or whole in place of the one with the same id. The tasks too. */
  steps?: AgentStep[];
  /** Goes to the end of a step's text. */
  append?: { id: string; text: string }[];
  tasks?: AgentTask[];
  /** Ids of steps and tasks that are no more. */
  gone?: string[];
  /** Comes with `reset` only. */
  before?: string;
}

/** A piece of what a command puts out. */
export interface AgentOutput {
  view: number;
  id: string;
  /** Goes behind the text of before. */
  text: string;
  /** Something was left out in front of `text`. */
  skipped?: boolean;
  /** Nothing more comes. */
  ended?: boolean;
  /** What `agent.read` takes to read all there is so far. Comes with the result of `agent.follow` only. */
  more?: string;
}

export interface AgentAnswerParams {
  sessionId: string;
  askId: string;
  /** Id of a choice, and the reply to it. */
  choice?: string;
  text?: string;
  /** One for every question: the ids of the options chosen, and the user's own text. */
  answers?: { questionId: string; options: string[]; text?: string }[];
}

export interface AgentSendParams {
  sessionId: string;
  /** Made by the client. Sending again with the same one does not do it twice. */
  id: string;
  text: string;
  /** Paths on the daemon's machine. */
  files?: string[];
  /** Has an agent that works read it at its next step, and not only when its turn is over. */
  now?: boolean;
  /** Throws away what is in the terminal and was not sent. */
  clear?: boolean;
}

/** What a message can start with to have the agent's program do something. */
export interface AgentCommand {
  /** Without the slash in front. */
  name: string;
  /** What it does, in the words of the agent's program. */
  text: string;
  /** What can follow the name, or "". */
  hint: string;
  /** It shows something in the terminal that waits for keys there. */
  terminal?: boolean;
}

export interface AgentMethods {
  "agent.subscribe": { params: Empty; result: Empty };
  "agent.open": { params: { sessionId: string; agentId?: string; limit?: number }; result: AgentOpenResult };
  "agent.more": { params: { view: number; before: string; limit?: number }; result: { steps: AgentStep[]; before?: string } };
  "agent.close": { params: { view: number }; result: Empty };
  "agent.read": { params: { sessionId: string; ref: string }; result: { text: string; next?: string } };
  /** `path` is a file on the daemon's machine, for `fs.read`. */
  "agent.picture": { params: { sessionId: string; ref: string }; result: { path: string } };
  "agent.follow": { params: { view: number; id: string }; result: AgentOutput };
  "agent.unfollow": { params: { view: number; id: string }; result: Empty };
  "agent.answer": { params: AgentAnswerParams; result: Empty };
  "agent.handBack": { params: { sessionId: string; askId?: string }; result: Empty };
  "agent.send": { params: AgentSendParams; result: { queued: boolean } };
  "agent.takeBack": { params: { sessionId: string; id: string }; result: { text: string; files: string[] } };
  "agent.interrupt": { params: { sessionId: string; turn: string }; result: Empty };
  "agent.setMode": { params: { sessionId: string; mode: AgentMode }; result: Empty };
  "agent.setModel": { params: { sessionId: string; model: string; effort?: string }; result: Empty };
  "agent.commands": { params: { sessionId: string }; result: { commands: AgentCommand[] } };
  "agent.context": { params: { sessionId: string }; result: AgentContextResult };
}
