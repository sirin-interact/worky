// Package agentview keeps what clients see of the agents in the sessions: their
// conversations, what they ask and the messages that wait for them.
//
// It knows no agent. What it is told comes from a Source, of which there is one
// for every session that runs an agent somebody wrote one for. A session
// without a source has its terminal, as ever.
package agentview

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
)

// Factory returns the source for a session, or nil when it is for another
// agent. It must not wait for anything. The source tells what it knows with the
// methods of a that are in host.go, from now on and until its Close.
type Factory func(s *session.Session, a *Agent) Source

// Source is the side of an agent's program. Its methods can be called at the
// same time, and while it tells something. The interfaces below are for what
// not every agent can do. An ability in State.Can needs the one that goes with it.
type Source interface {
	// History returns the last steps of a conversation that come before a place
	// in it: at most limit, and fewer when that is enough for a page. agent is
	// "" for the session's own conversation, or the ID of a subagent, and
	// before is "" for the end of it, or what Watch or a Page has said.
	History(ctx context.Context, agent, before string, limit int) (Page, error)
	// Watch has the source tell the steps of a conversation from here on, until
	// stop is called. at is where that begins, for History to give what is
	// before. There is one watch at a time for a conversation.
	Watch(agent string) (at string, stop func(), err error)
	// Read returns a part of a text that was cut, and what to read next.
	Read(ctx context.Context, ref string) (text, next string, err error)
	// Close ends the source. Nothing is told after it returns.
	Close()
}

// Page is a part of a conversation. The Pos of its steps goes up along the
// conversation, and is the same whenever the step is read. Before is what
// History takes for what comes before the page, or "".
type Page struct {
	Steps  []protocol.AgentStep
	Before string
}

// Answerer is a source that can carry an answer to its agent.
type Answerer interface {
	// Answer passes on an answer that fits the ask. It returns ErrOver when the
	// agent does not wait for it any more.
	Answer(ctx context.Context, ask protocol.AgentAsk, answer protocol.AgentAnswerParams) error
	// HandBack has the agent's own terminal see to an ask. A source whose
	// terminal shows it anyway has nothing to do.
	HandBack(ask string)
}

// Sender is a source that can send a message (CanSend, CanSendNow,
// CanSendFiles).
type Sender interface {
	// Send returns once the agent has the message. An error says that it does
	// not.
	Send(ctx context.Context, m Message) error
}

// Message is what a user sends. Now is set when the agent is to read it while
// it works. Otherwise it does not work.
type Message struct {
	ID    string
	Text  string
	Files []string
	Now   bool

	// How often the agent said no to it from the queue, and when it last did.
	refused   int
	refusedAt time.Time
}

// Refuser is a source whose agent can say no to a message. In the queue such a
// message would hold up all that come after it.
type Refuser interface {
	// Refuses returns why the agent will never take a message, or nil. It is
	// asked before the message is put into the queue, and does not wait.
	Refuses(m Message) error
	// Unsent is told of a message that has left the queue because the agent goes
	// on saying no to it, with ErrRefused. The source shows its words to the
	// user, who has them nowhere else.
	Unsent(m Message, why error)
}

// Discarder is a source that types into a terminal, where there can be a text
// that was not sent. State.Draft is a guess from the keys that a user typed.
// Drafted looks, and Discard throws such a text away.
type Discarder interface {
	Drafted(ctx context.Context) (bool, error)
	Discard(ctx context.Context) error
}

// Interrupter is a source that can end a turn (CanInterrupt).
type Interrupter interface {
	Interrupt(ctx context.Context, turn string) error
}

// Follower is a source that has the output of commands while they run. Commands
// in the background need it as well.
type Follower interface {
	// Follow returns the end of what there is, and calls more with what comes
	// after until stop is called or it has said that the output has ended.
	Follow(id string, more func(Output)) (now Output, stop func(), err error)
}

// Output is a piece of the output of a command. See protocol.AgentOutput.
type Output struct {
	Text    string
	Skipped bool
	Ended   bool
	More    string
}

// Commander is a source that knows the commands of its agent (CanCommands).
type Commander interface {
	Commands(ctx context.Context) ([]protocol.AgentCommand, error)
}

// ContextReader is a source that knows what fills the context (CanContext).
type ContextReader interface {
	Context(ctx context.Context) (protocol.AgentContextResult, error)
}

// With Claude Code the user does the next two in the terminal.

// ModeSetter is a source that can change the mode (CanSetMode).
type ModeSetter interface {
	SetMode(ctx context.Context, mode protocol.AgentMode) error
}

// ModelSetter is a source that can change the model (CanSetModel).
type ModelSetter interface {
	SetModel(ctx context.Context, model, effort string) error
}

// HookReceiver is a source whose agent runs hooks that call the daemon. Such a
// call came from this machine, with the key of the session.
type HookReceiver interface {
	Hook(w http.ResponseWriter, r *http.Request, body io.Reader)
}

var (
	// ErrOver is for something that was waited for and is not any more.
	ErrOver = errors.New("that is over")
	// ErrNotFound is for a conversation, a text or a task that is not there.
	ErrNotFound = errors.New("there is no such thing")
	// ErrDraft is for a message that would run into a text that was typed.
	ErrDraft = errors.New("there is text in the terminal that was not sent")
	// ErrRefused is for a message that the agent itself said no to. What is in
	// its way can pass.
	ErrRefused = errors.New("the agent does not take this message")
	// ErrDialog is for keys that would go to something else than the input.
	ErrDialog = errors.New("the terminal shows something that waits for its user")
)
