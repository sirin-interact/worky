package protocol

type GitRemoteParams struct {
	Path   string `json:"path"`
	Remote string `json:"remote,omitempty"`
}

type GitRemoteAddParams struct {
	Path    string `json:"path"`
	Remote  string `json:"remote"`
	Address string `json:"address"`
}

// Read entirely from local refs and configuration. Addresses are only
// returned when they can be used without exposing embedded credentials.
type GitRemote struct {
	Remotes  []string `json:"remotes"`
	Remote   string   `json:"remote"`
	FetchURL string   `json:"fetchUrl"`
	PushURL  string   `json:"pushUrl"`
	Head     string   `json:"head"`
	Branch   string   `json:"branch"`
	Target   string   `json:"target"`
	Tracking string   `json:"tracking"`
	Dirty    bool     `json:"dirty"`
	Known    bool     `json:"known"`
	Ahead    int      `json:"ahead"`
	Behind   int      `json:"behind"`
	Outgoing []string `json:"outgoing"`
	Incoming []string `json:"incoming"`
}

// SyncAction is what git.sync does.
type SyncAction string

const (
	SyncFetch SyncAction = "fetch"
	SyncPull  SyncAction = "pull"
	SyncPush  SyncAction = "push"
)

type GitSyncParams struct {
	Path    string     `json:"path"`
	Remote  string     `json:"remote"`
	Action  SyncAction `json:"action"`
	Address string     `json:"address"`
	Branch  string     `json:"branch"`
	Target  string     `json:"target"`
	Head    string     `json:"head"`
}

type GitSyncResult struct {
	Changed        bool `json:"changed"`
	TrackingFailed bool `json:"trackingFailed"`
}
