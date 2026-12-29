package protocol

// Teams are an optional extension of v1. Its methods are among the
// capabilities in hello. A team is a list of things to do that several people
// share. One member's daemon, the host's, keeps it. The others' have a copy.
const (
	MethodTeamList         = "team.list"
	MethodTeamGet          = "team.get"
	MethodTeamCreate       = "team.create"
	MethodTeamInvite       = "team.invite"
	MethodTeamJoin         = "team.join"
	MethodTeamLeave        = "team.leave"
	MethodTeamRemoveMember = "team.removeMember"
	MethodTeamLink         = "team.link"
	MethodTeamDo           = "team.do"
	MethodTeamDiscard      = "team.discard"
	MethodTeamHost         = "team.host"

	EventTeamChanged = "team.changed"
	EventTeamRemoved = "team.removed"
)

var TeamMethods = []string{
	MethodTeamList, MethodTeamGet, MethodTeamCreate, MethodTeamInvite, MethodTeamJoin, MethodTeamLeave,
	MethodTeamRemoveMember, MethodTeamLink, MethodTeamDo, MethodTeamDiscard, MethodTeamHost,
}

// TeamItemState is how far something to do has come.
type TeamItemState string

const (
	TeamItemOpen  TeamItemState = "open"
	TeamItemDoing TeamItemState = "doing"
	TeamItemDone  TeamItemState = "done"
)

// TeamStatus says whether the list can be changed at the moment.
type TeamStatus string

const (
	// TeamOpen is a list that is kept here, or whose host is connected.
	TeamOpen TeamStatus = "open"
	// TeamConnecting is the first attempt to reach the host.
	TeamConnecting TeamStatus = "connecting"
	// TeamOffline is a host that does not answer. It is tried again.
	TeamOffline TeamStatus = "offline"
	// TeamRemoved is a host that does not know this device, or the team, any
	// more.
	TeamRemoved TeamStatus = "removed"
	// TeamDamaged is a list that cannot be read from this device's disk.
	TeamDamaged TeamStatus = "damaged"
)

// TeamCommandKind is what a TeamCommand does.
type TeamCommandKind string

const (
	TeamAdd     TeamCommandKind = "add"
	TeamEdit    TeamCommandKind = "edit"
	TeamClaim   TeamCommandKind = "claim"
	TeamRelease TeamCommandKind = "release"
	TeamDone    TeamCommandKind = "done"
	TeamReopen  TeamCommandKind = "reopen"
	TeamNoteAdd TeamCommandKind = "note"
	TeamRemove  TeamCommandKind = "remove"
)

type TeamNote struct {
	ID   string `json:"id"`
	By   string `json:"by"`
	At   string `json:"at"`
	Text string `json:"text"`
}

// TeamItem is something to do.
type TeamItem struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Body  string        `json:"body"`
	State TeamItemState `json:"state"`
	// Owner is the member who works on it or has done it, or "".
	Owner string `json:"owner"`
	// Branch is where the owner works on it, or "".
	Branch    string     `json:"branch"`
	By        string     `json:"by"`
	CreatedAt string     `json:"createdAt"`
	StateAt   string     `json:"stateAt"`
	Notes     []TeamNote `json:"notes"`
	// TextRev is the revision that last changed the title or the body.
	TextRev int64 `json:"textRev"`
	// Rev is the revision that last changed anything here.
	Rev int64 `json:"rev"`
}

type TeamMember struct {
	// ID is the fingerprint of the key the member's daemon proves itself with.
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     bool   `json:"host"`
	JoinedAt string `json:"joinedAt"`
	// SeenAt is about when the member was last connected.
	SeenAt string `json:"seenAt"`
	Rev    int64  `json:"rev"`
}

// TeamDelta takes a list from one revision to another. With Reset it is the
// whole list, and what the receiver had is dropped.
type TeamDelta struct {
	// Epoch names one line of revisions. Another one makes the revisions of
	// before meaningless.
	Epoch   int64        `json:"epoch"`
	Rev     int64        `json:"rev"`
	Reset   bool         `json:"reset"`
	Items   []TeamItem   `json:"items"`
	Removed []string     `json:"removed"`
	Members []TeamMember `json:"members"`
	Left    []string     `json:"left"`
}

// TeamCommand changes a list. ID is made by whoever asks. Asking again with
// the same one does not do it twice. It becomes the ID of what TeamAdd and
// TeamNoteAdd make.
type TeamCommand struct {
	ID     string          `json:"id"`
	Kind   TeamCommandKind `json:"kind"`
	ItemID string          `json:"itemId,omitempty"`
	Title  string          `json:"title,omitempty"`
	Body   string          `json:"body,omitempty"`
	Text   string          `json:"text,omitempty"`
	Branch string          `json:"branch,omitempty"`
	// Expect is the TextRev that an edit started from.
	Expect int64 `json:"expect,omitempty"`
	// Force acts on something another member works on.
	Force bool `json:"force,omitempty"`
}

// TeamPending is a command that waits for the host, or that the host refused.
type TeamPending struct {
	Command TeamCommand `json:"command"`
	At      string      `json:"at"`
	// Error says why it was refused, or is "".
	Error string `json:"error"`
}

// Team is what there is to know about a team besides its list.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Repo is the address of the repository it is about, such as
	// github.com/owner/name, or "".
	Repo string `json:"repo"`
	// ProjectID is this daemon's project for that repository, or "".
	ProjectID string `json:"projectId"`
	// Host says that this daemon keeps the list.
	Host   bool       `json:"host"`
	Status TeamStatus `json:"status"`
	// HostSeenAt is when this daemon lost its last connection to the host.
	HostSeenAt string `json:"hostSeenAt,omitempty"`
	// Me is this daemon's ID among the members.
	Me      string        `json:"me"`
	Online  []string      `json:"online"`
	Pending []TeamPending `json:"pending"`
	Epoch   int64         `json:"epoch"`
	Rev     int64         `json:"rev"`
	// Size and Limit are in bytes.
	Size  int `json:"size"`
	Limit int `json:"limit"`
}

type TeamListParams struct {
	// Check has hosts that did not answer tried again now.
	Check bool `json:"check,omitempty"`
}

type TeamListResult struct {
	Teams []Team `json:"teams"`
}

type TeamGetParams struct {
	TeamID string `json:"teamId"`
	Epoch  int64  `json:"epoch"`
	Since  int64  `json:"since"`
}

type TeamCreateParams struct {
	Name      string `json:"name"`
	ProjectID string `json:"projectId,omitempty"`
	// As is what the others see this user as.
	As string `json:"as,omitempty"`
}

type TeamResult struct {
	Team Team `json:"team"`
}

type TeamIDParams struct {
	TeamID string `json:"teamId"`
}

type TeamInviteParams struct {
	TeamID string `json:"teamId"`
	// Renew makes the link of before useless.
	Renew bool `json:"renew,omitempty"`
}

type TeamInviteResult struct {
	Link      string `json:"link"`
	ExpiresAt string `json:"expiresAt"`
}

type TeamJoinParams struct {
	Link string `json:"link"`
	As   string `json:"as,omitempty"`
	// Force gives up a list this daemon keeps itself for the one of the link.
	Force bool `json:"force,omitempty"`
}

type TeamMemberParams struct {
	TeamID   string `json:"teamId"`
	MemberID string `json:"memberId"`
}

type TeamLinkParams struct {
	TeamID    string `json:"teamId"`
	ProjectID string `json:"projectId"`
}

type TeamDoParams struct {
	TeamID  string      `json:"teamId"`
	Command TeamCommand `json:"command"`
}

type TeamDoResult struct {
	// Queued says that the host is not there and gets it later.
	Queued bool `json:"queued"`
}

type TeamDiscardParams struct {
	TeamID    string `json:"teamId"`
	CommandID string `json:"commandId"`
}
