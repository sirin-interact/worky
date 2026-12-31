// Package server is the daemon's network surface: a health endpoint and the
// WebSocket that carries the protocol.
package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/account"
	"github.com/sirin-interact/worky/daemon/internal/agentview"
	"github.com/sirin-interact/worky/daemon/internal/auth"
	"github.com/sirin-interact/worky/daemon/internal/device"
	"github.com/sirin-interact/worky/daemon/internal/folders"
	"github.com/sirin-interact/worky/daemon/internal/orchestration"
	"github.com/sirin-interact/worky/daemon/internal/project"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/team"
	"github.com/sirin-interact/worky/daemon/internal/watch"
)

// The most a report may weigh, in bytes.
const maxReport = 4 << 10

// The origins the Worky app's pages are served from.
var appOrigins = []string{
	"tauri://localhost",
	"http://tauri.localhost",
	"https://tauri.localhost",
}

// Options configures the server.
type Options struct {
	// Runs is optional for hosts that only serve terminal sessions.
	Runs *orchestration.Manager
	// Accounts is optional as well. Without it agents have their own login.
	Accounts *account.Manager
	// Teams is optional too.
	Teams *team.Manager
	// Devices is optional as well. Without it no other device works with this
	// one.
	Devices *device.Manager
	// Agents is as well. Without it agents have their terminal only.
	Agents *agentview.Hub
	// Token is what a client must present.
	Token string
	// Version is the daemon's build version.
	Version string
	// Sessions holds the daemon's sessions.
	Sessions *session.Manager
	// Projects holds the daemon's projects.
	Projects *project.Manager
	// Watcher watches directories for the clients.
	Watcher *watch.Watcher
	// Folders returns what finds folders. Unless a test says otherwise, that
	// looks on all disks of the machine.
	Folders func() *folders.Finder
	// AllowedOrigins lists web origins that may connect besides the app's
	// own, for example a development server.
	AllowedOrigins []string
	// Stop ends the daemon. It must not block.
	Stop func()
	// HelloTimeout is how long a new connection may take to send hello.
	// Zero means 5 seconds.
	HelloTimeout time.Duration
}

type server struct {
	Options
	origins map[string]bool
	// touched counts the requests that may have changed what git says about
	// a worktree.
	touched atomic.Uint64
	trees   treeLocks
}

// New returns the daemon's handler.
func New(o Options) http.Handler {
	if o.HelloTimeout == 0 {
		o.HelloTimeout = 5 * time.Second
	}
	if o.Folders == nil {
		o.Folders = folders.New
	}
	// A session belongs to the worktree it runs in, and is matched again
	// whenever the worktrees change.
	o.Sessions.SetWorktreeOf(func(path string) string {
		worktree := o.Projects.WorktreeOf(path)
		o.Projects.NoteUse(worktree)
		return worktree
	})
	o.Projects.OnWorktrees(o.Sessions.Relocate)
	o.Sessions.Relocate()
	// What was worked on in a worktree is remembered with the worktree, and
	// so outlives the session.
	o.Sessions.OnTitle(o.Projects.NoteTitle)
	if o.Accounts != nil {
		o.Sessions.SetAccounts(o.Accounts)
		o.Accounts.SetSessions(o.Sessions.List)
		o.Projects.Subscribe(func(event string, data any) {
			if gone, ok := data.(protocol.ProjectIDParams); ok && event == protocol.EventProjectRemoved {
				o.Accounts.ForgetProject(gone.ProjectID)
			}
		})
	}

	s := &server{Options: o, origins: make(map[string]bool)}
	for _, origin := range append(appOrigins, o.AllowedOrigins...) {
		s.origins[strings.ToLower(origin)] = true
	}

	mux := http.NewServeMux()
	mux.Handle("GET /v1/health", auth.Require(o.Token, http.HandlerFunc(s.health)))
	// The token for this one travels in the first message, not in a header.
	mux.HandleFunc("GET /v1/ws", s.serveWebSocket)
	// This one is for the programs in the sessions, which are given a key for
	// it and never see the token.
	mux.HandleFunc("POST /v1/report/{key}", s.report)
	if o.Agents != nil {
		mux.HandleFunc("POST /v1/hook", s.hook)
	}
	if o.Runs != nil {
		mux.HandleFunc("POST /v1/worker", s.worker)
	}
	if o.Devices != nil {
		mux.HandleFunc("GET /v1/devices/{id}/ws", s.serveDevice)
	}
	return onlyProtocol(mux)
}

func (s *server) report(w http.ResponseWriter, r *http.Request) {
	var body protocol.Report
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReport)).Decode(&body); err != nil {
		http.Error(w, "malformed report", http.StatusBadRequest)
		return
	}
	if perr := s.Sessions.Report(r.PathValue("key"), body); perr != nil {
		status := http.StatusBadRequest
		if perr.Code == protocol.ErrNotFound {
			status = http.StatusNotFound
		}
		http.Error(w, perr.Message, status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(protocol.Health{
		Name:     "workyd",
		Version:  s.Version,
		Protocol: protocol.Supported,
	})
}

// originAllowed reports whether a request may open a WebSocket. A request
// without an Origin header does not come from a web page.
func (s *server) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || s.origins[strings.ToLower(origin)]
}
