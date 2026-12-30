package protocol

// Accounts are an optional extension of v1. Its methods are among the
// capabilities in hello.
const (
	MethodAccountList       = "account.list"
	MethodAccountAdd        = "account.add"
	MethodAccountRename     = "account.rename"
	MethodAccountRemove     = "account.remove"
	MethodAccountSetDefault = "account.setDefault"
	MethodAccountUsage      = "account.usage"
	MethodSessionMove       = "session.move"

	EventAccountChanged = "account.changed"
)

var AccountMethods = []string{
	MethodAccountList, MethodAccountAdd, MethodAccountRename, MethodAccountRemove, MethodAccountSetDefault,
	MethodAccountUsage, MethodSessionMove,
}

// Agent is a program that can be signed in to several accounts side by side.
type Agent string

const (
	AgentClaude Agent = "claude"
	AgentCodex  Agent = "codex"
)

// AccountState says whether the agent is signed in to an account.
type AccountState string

const (
	AccountSignedIn  AccountState = "signed_in"
	AccountSignedOut AccountState = "signed_out"
	// AccountUnknown is the state until the agent has been asked, and when it
	// gave no answer.
	AccountUnknown AccountState = "unknown"
)

// Account is a login of an agent.
type Account struct {
	ID    string `json:"id"`
	Agent Agent  `json:"agent"`
	// Name is what the user called it, or "".
	Name string `json:"name"`
	// Own is set for the login the agent has outside Worky too. Its ID is the
	// name of the agent.
	Own   bool         `json:"own"`
	State AccountState `json:"state"`
	// What the agent says about the account, each "" when it does not.
	Email        string `json:"email"`
	Organization string `json:"organization"`
	Plan         string `json:"plan"`
	// SignIn is the command of the session that signs in to the account.
	SignIn []string `json:"signIn"`
}

type AccountListParams struct {
	// Check has the agents asked again who they are signed in as.
	Check bool `json:"check,omitempty"`
}

// AccountListResult is the result of account.list and the data of
// account.changed.
type AccountListResult struct {
	Accounts []Account `json:"accounts"`
	// Defaults has the accounts that sessions get which name none, by agent.
	Defaults map[string]string `json:"defaults"`
	// Projects has the same for single projects, by their ID.
	Projects map[string]map[string]string `json:"projects"`
}

type AccountAddParams struct {
	Agent Agent  `json:"agent"`
	Name  string `json:"name,omitempty"`
}

type AccountResult struct {
	Account Account `json:"account"`
}

type AccountIDParams struct {
	AccountID string `json:"accountId"`
}

// AccountUsage says how much of its limits an account has used.
type AccountUsage struct {
	RateLimits
	// At is when that was so, or nil when nothing is known. RFC 3339, UTC.
	At *string `json:"at"`
}

type AccountRenameParams struct {
	AccountID string `json:"accountId"`
	Name      string `json:"name"`
}

type AccountRemoveParams struct {
	AccountID string `json:"accountId"`
	// Force removes what only this account has as well.
	Force bool `json:"force,omitempty"`
}

type AccountSetDefaultParams struct {
	Agent Agent `json:"agent"`
	// AccountID is left out to go back to what holds without this default.
	AccountID string `json:"accountId,omitempty"`
	// ProjectID is left out for the default of every project.
	ProjectID string `json:"projectId,omitempty"`
}

type SessionMoveParams struct {
	ExpectedConversation *string `json:"expectedConversation,omitempty"`
	ExpectedAccount      *string `json:"expectedAccount,omitempty"`
	SessionID            string  `json:"sessionId"`
	// Account is the ID of the account to go on with.
	Account string `json:"account"`
	// Force moves a session that works, waits for an answer, or has text that
	// was not sent.
	Force bool `json:"force,omitempty"`
}
