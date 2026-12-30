package protocol

// Finding folders is an optional extension of v1. Its methods are among the
// capabilities in hello. A client has one search at a time: another folder.find
// or folder.scan ends the one before, and so does folder.stop.
const (
	MethodFolderRecent = "folder.recent"
	MethodFolderFind   = "folder.find"
	MethodFolderScan   = "folder.scan"
	MethodFolderStop   = "folder.stop"

	EventFolderFound = "folder.found"
)

var FolderMethods = []string{MethodFolderRecent, MethodFolderFind, MethodFolderScan, MethodFolderStop}

type Folder struct {
	Path string `json:"path"`
	Repo bool   `json:"repo"`
	// Branch is "" when none is checked out, or when it is not known.
	Branch string `json:"branch"`
	// At is about when something last happened in it, in RFC 3339. Only
	// folder.recent has it.
	At string `json:"at,omitempty"`
}

type FolderRecentParams struct {
	// Also are folders the client remembers itself.
	Also []string `json:"also,omitempty"`
}

type FolderFindParams struct {
	// Find is the client's own name for the search, and comes with its events.
	Find  uint32 `json:"find"`
	Query string `json:"query"`
}

type FolderScanParams struct {
	Path string `json:"path"`
}

// FolderListResult is the result of folder.recent, folder.find and folder.scan.
type FolderListResult struct {
	Folders []Folder `json:"folders"`
	// Truncated is true when the search ended before it had looked everywhere.
	Truncated bool `json:"truncated"`
}

// FolderFound has the best of what a search has found so far, in place of what
// the event before it had.
type FolderFound struct {
	Find    uint32   `json:"find"`
	Folders []Folder `json:"folders"`
}
