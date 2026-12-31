// Package account lets agents be signed in to several accounts at a time.
//
// Claude Code and Codex keep their login in the directory they keep everything
// else in, and take another directory from an environment variable. So every
// account here has a directory of its own, in which only the login is its own:
// conversations and what the user has set up lead back to the user's own
// directory.
//
// The agents do the signing in themselves. Worky does not look at their logins,
// and asks them who is signed in.
package account

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/guard"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/session"
	"github.com/sirin-interact/worky/daemon/internal/statefile"
)

const (
	maxName = 100

	// How long an agent may take to say who it is signed in as, and to sign
	// out. It is a program that starts, on a machine that may be busy.
	askLimit = 30 * time.Second
)

var agents = []protocol.Agent{protocol.AgentClaude, protocol.AgentCodex}

// Projects is what the accounts need to know about the projects.
type Projects interface {
	// ProjectOf returns the ID of the project that a path is in, or "".
	ProjectOf(path string) string
}

// Options configures a Manager.
type Options struct {
	// File is where the accounts are listed, and Dir has their directories.
	File, Dir string
	Projects  Projects
	// Ask and SignOut stand in for the agents in tests.
	Ask     func(ctx context.Context, agent protocol.Agent, login session.Login) (session.Identity, error)
	SignOut func(ctx context.Context, agent protocol.Agent, login session.Login) error
	Limits  func(ctx context.Context, login session.Login) (protocol.RateLimits, *protocol.Error)
}

// Manager owns the accounts.
type Manager struct {
	Options
	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup

	// foldersMu is held while the directory of an account is changed.
	foldersMu sync.Mutex
	// askMu has the agents asked one after another.
	askMu sync.Mutex
	// emitMu is held while an event is sent, so subscribers get events in the
	// order things happened.
	emitMu sync.Mutex

	mu       sync.Mutex
	own      []*account // one for each agent
	accounts []*account
	defaults map[string]string
	projects map[string]map[string]string
	subs     map[uint64]func(event string, data any)
	nextSub  uint64
	sessions func() []protocol.Session
}

// SetSessions sets what lists the sessions there are.
func (m *Manager) SetSessions(list func() []protocol.Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions = list
}

// asleep reports whether a session with an account sleeps, or is about to. No
// program uses the account then, and the conversation goes on with it all the same.
func (m *Manager) asleep(id string) bool {
	m.mu.Lock()
	list := m.sessions
	m.mu.Unlock()
	return list != nil && slices.ContainsFunc(list(), func(s protocol.Session) bool {
		return s.Account == id && (s.Asleep || s.Status == protocol.StatusRunning)
	})
}

// account is a login. What is saved of it has a tag.
type account struct {
	ID           string                `json:"id"`
	Agent        protocol.Agent        `json:"agent"`
	Name         string                `json:"name,omitempty"`
	State        protocol.AccountState `json:"state,omitempty"`
	Email        string                `json:"email,omitempty"`
	Organization string                `json:"organization,omitempty"`
	Plan         string                `json:"plan,omitempty"`

	own      bool
	uses     int  // sessions that run with it now
	removing bool // no program may start with it any more
	asked    bool // since the daemon started
	asking   bool
	again    bool // to be asked once more when the answer is there
}

type stored struct {
	Accounts []*account                   `json:"accounts"`
	Defaults map[string]string            `json:"defaults,omitempty"`
	Projects map[string]map[string]string `json:"projects,omitempty"`
}

// Open returns a Manager with the accounts saved in the options' file.
func Open(o Options) (*Manager, error) {
	if o.Ask == nil {
		o.Ask = session.AskIdentity
	}
	if o.SignOut == nil {
		o.SignOut = session.SignOut
	}
	if o.Limits == nil {
		o.Limits = session.ReadCodexAs
	}
	saved, err := statefile.Load[stored](o.File)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		Options:  o,
		defaults: make(map[string]string),
		projects: make(map[string]map[string]string),
		subs:     make(map[uint64]func(string, any)),
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	for _, agent := range agents {
		m.own = append(m.own, &account{ID: string(agent), Agent: agent, State: protocol.AccountUnknown, own: true})
	}
	for _, a := range saved.Accounts {
		// The ID is the name of a directory that gets removed one day.
		if a == nil || !validID(a.ID) || !slices.Contains(agents, a.Agent) || m.find(a.ID) != nil {
			continue
		}
		if a.State == "" {
			a.State = protocol.AccountUnknown
		}
		m.accounts = append(m.accounts, a)
	}
	maps.Copy(m.defaults, m.usable(saved.Defaults))
	for id, defaults := range saved.Projects {
		if defaults = m.usable(defaults); len(defaults) > 0 {
			m.projects[id] = defaults
		}
	}
	return m, nil
}

// usable returns the defaults that name an account of their agent.
func (m *Manager) usable(defaults map[string]string) map[string]string {
	out := make(map[string]string)
	for agent, id := range defaults {
		if a := m.find(id); a != nil && string(a.Agent) == agent {
			out[agent] = id
		}
	}
	return out
}

// ForgetInherited takes the variables of an account out of this process's
// environment. They are there when it was started from a session that has one,
// and would pass for the user's own. It is called before anything else looks at
// the environment.
func ForgetInherited() {
	if Of(os.Getenv(envClaudeHome)) != "" {
		_ = os.Unsetenv(envClaudeHome)
	}
	if Of(os.Getenv(envCodexHome)) != "" {
		_ = os.Unsetenv(envCodexHome)
		_ = os.Unsetenv(envCodexState)
	}
}

// Of returns the ID of the account that a directory belongs to, or "".
func Of(home string) string {
	if id := filepath.Base(home); validID(id) {
		return id
	}
	return ""
}

// Close ends what the accounts still have running.
func (m *Manager) Close() {
	m.cancel()
	m.work.Wait()
}

// Subscribe calls fn for every event until the returned function is called.
// fn must not block.
func (m *Manager) Subscribe(fn func(event string, data any)) (unsubscribe func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextSub
	m.nextSub++
	m.subs[id] = fn
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

func (m *Manager) changed() {
	m.emitMu.Lock()
	defer m.emitMu.Unlock()
	m.mu.Lock()
	list := m.listLocked()
	subs := slices.Collect(maps.Values(m.subs))
	m.mu.Unlock()
	for _, fn := range subs {
		fn(protocol.EventAccountChanged, list)
	}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails
	return "a_" + hex.EncodeToString(b)
}

func validID(id string) bool {
	hexed, ok := strings.CutPrefix(id, "a_")
	_, err := hex.DecodeString(hexed)
	return ok && err == nil && len(hexed) == 16
}

// find returns the account with an ID, or nil. The caller holds m.mu, or is
// the only one there is.
func (m *Manager) find(id string) *account {
	for _, a := range slices.Concat(m.own, m.accounts) {
		if a.ID == id {
			return a
		}
	}
	return nil
}

func (m *Manager) home(a *account) string { return filepath.Join(m.Dir, a.ID) }

// saveLocked writes the accounts to their file. The caller holds m.mu.
func (m *Manager) saveLocked() *protocol.Error {
	if err := statefile.Write(m.File, stored{Accounts: m.accounts, Defaults: m.defaults, Projects: m.projects}); err != nil {
		slog.Error("saving accounts", "err", err)
		return protocol.Errorf(protocol.ErrIO, "save the accounts: %v", err)
	}
	return nil
}

func (a *account) info() protocol.Account {
	return protocol.Account{
		ID: a.ID, Agent: a.Agent, Name: a.Name, Own: a.own, State: a.State,
		Email: a.Email, Organization: a.Organization, Plan: a.Plan, SignIn: signIn(a.Agent),
	}
}

func signIn(agent protocol.Agent) []string {
	if agent == protocol.AgentCodex {
		return []string{"codex", "login"}
	}
	return []string{"claude", "auth", "login"}
}

func (m *Manager) listLocked() protocol.AccountListResult {
	list := protocol.AccountListResult{
		Accounts: []protocol.Account{},
		Defaults: maps.Clone(m.defaults),
		Projects: make(map[string]map[string]string),
	}
	for _, a := range slices.Concat(m.own, m.accounts) {
		list.Accounts = append(list.Accounts, a.info())
	}
	for id, defaults := range m.projects {
		list.Projects[id] = maps.Clone(defaults)
	}
	return list
}

// List returns the accounts, the user's own first. The agents are asked about
// the ones they have not been asked about yet, or about all of them. What they
// say comes with an event.
func (m *Manager) List(p protocol.AccountListParams) protocol.AccountListResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range slices.Concat(m.own, m.accounts) {
		if p.Check || !a.asked {
			m.askLocked(a)
		}
	}
	return m.listLocked()
}

// askLocked has the agent say who it is signed in as. The caller holds m.mu.
func (m *Manager) askLocked(a *account) {
	if a.removing || m.ctx.Err() != nil {
		return
	}
	if a.asking {
		a.again = true
		return
	}
	a.asking, a.asked = true, true
	m.work.Go(func() {
		if !guard.Do("asking about an account", func() { m.ask(a) }) {
			m.mu.Lock()
			a.asking = false
			m.mu.Unlock()
		}
	})
}

func (m *Manager) ask(a *account) {
	// An agent that finds no directory makes one.
	removed := errors.New("the account is being removed")
	is := func() (session.Identity, error) {
		m.askMu.Lock()
		defer m.askMu.Unlock()
		m.mu.Lock()
		removing := a.removing
		m.mu.Unlock()
		if removing {
			return session.Identity{}, removed
		}
		ctx, cancel := context.WithTimeout(m.ctx, askLimit)
		defer cancel()
		return m.Ask(ctx, a.Agent, m.loginOf(a))
	}
	for {
		is, err := is()
		m.mu.Lock()
		if err == removed {
			a.asking, a.again = false, false
			m.mu.Unlock()
			return
		}
		before := a.info()
		switch {
		case err != nil:
			// What is known of it is still the best there is to show.
			slog.Info("an agent did not say who is signed in", "agent", a.Agent, "account", a.ID, "err", err)
			a.State = protocol.AccountUnknown
		case is.SignedIn:
			a.State, a.Email, a.Organization, a.Plan = protocol.AccountSignedIn, is.Email, is.Organization, is.Plan
		default:
			// The address stays, to tell whose login has ended.
			a.State = protocol.AccountSignedOut
		}
		after := a.info()
		different := before.State != after.State || before.Email != after.Email ||
			before.Organization != after.Organization || before.Plan != after.Plan
		if different && !a.own {
			m.saveLocked()
		}
		again := a.again && !a.removing && m.ctx.Err() == nil
		a.again, a.asking = false, again
		m.mu.Unlock()
		if different {
			m.changed()
		}
		if !again {
			return
		}
	}
}

func cleanName(name string) (string, *protocol.Error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > maxName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", protocol.Errorf(protocol.ErrInvalidRequest, "a name has up to %d characters, all of them printable", maxName)
	}
	return name, nil
}

// Add makes an account that nobody is signed in to yet.
func (m *Manager) Add(p protocol.AccountAddParams) (protocol.Account, *protocol.Error) {
	fail := func(perr *protocol.Error) (protocol.Account, *protocol.Error) { return protocol.Account{}, perr }
	if !slices.Contains(agents, p.Agent) {
		return fail(protocol.Errorf(protocol.ErrInvalidRequest, "no such agent: %q", p.Agent))
	}
	name, perr := cleanName(p.Name)
	if perr != nil {
		return fail(perr)
	}
	a := &account{ID: newID(), Agent: p.Agent, Name: name, State: protocol.AccountSignedOut, asked: true}
	if err := m.prepare(a); err != nil {
		_ = removeFolder(m.home(a))
		return fail(protocol.Errorf(protocol.ErrIO, "make the directory of the account: %v", err))
	}
	m.mu.Lock()
	m.accounts = append(m.accounts, a)
	if perr := m.saveLocked(); perr != nil {
		m.accounts = m.accounts[:len(m.accounts)-1]
		m.mu.Unlock()
		_ = removeFolder(m.home(a))
		return fail(perr)
	}
	info := a.info()
	m.mu.Unlock()
	m.changed()
	return info, nil
}

// addedLocked returns an account that was added in Worky. The caller holds
// m.mu.
func (m *Manager) addedLocked(id string) (*account, *protocol.Error) {
	a := m.find(id)
	if a == nil || a.removing {
		return nil, protocol.Errorf(protocol.ErrNotFound, "no account %q", id)
	}
	if a.own {
		return nil, protocol.Errorf(protocol.ErrInvalidRequest, "%s's own login is not Worky's to change", a.Agent)
	}
	return a, nil
}

// Rename gives an account another name.
func (m *Manager) Rename(p protocol.AccountRenameParams) *protocol.Error {
	name, perr := cleanName(p.Name)
	if perr != nil {
		return perr
	}
	m.mu.Lock()
	a, perr := m.addedLocked(p.AccountID)
	if perr != nil {
		m.mu.Unlock()
		return perr
	}
	before := a.Name
	a.Name = name
	if perr := m.saveLocked(); perr != nil {
		a.Name = before
		m.mu.Unlock()
		return perr
	}
	m.mu.Unlock()
	if name != before {
		m.changed()
	}
	return nil
}

// Remove signs out of an account and forgets it. The conversations that were
// held with it stay. What only the account has goes with force.
func (m *Manager) Remove(p protocol.AccountRemoveParams) *protocol.Error {
	// Asked first: a session that starts meanwhile is a use by the time those are
	// looked at.
	asleep := m.asleep(p.AccountID)
	m.mu.Lock()
	a, perr := m.addedLocked(p.AccountID)
	if perr == nil && (a.uses > 0 || asleep) {
		perr = protocol.Errorf(protocol.ErrInUse, "close the sessions that run with the account first")
	}
	if perr != nil {
		m.mu.Unlock()
		return perr
	}
	a.removing = true
	m.mu.Unlock()

	if perr := m.clear(a, p.Force); perr != nil {
		m.mu.Lock()
		a.removing = false
		// It may have been signed out of already.
		m.askLocked(a)
		m.mu.Unlock()
		return perr
	}

	m.mu.Lock()
	m.accounts = slices.DeleteFunc(m.accounts, func(other *account) bool { return other == a })
	drop := func(_, id string) bool { return id == a.ID }
	maps.DeleteFunc(m.defaults, drop)
	for id, defaults := range m.projects {
		if maps.DeleteFunc(defaults, drop); len(defaults) == 0 {
			delete(m.projects, id)
		}
	}
	perr = m.saveLocked()
	m.mu.Unlock()
	m.changed()
	return perr
}

// clear signs out of an account and removes its directory.
func (m *Manager) clear(a *account, force bool) *protocol.Error {
	home := m.home(a)
	if !force {
		// This shares what can be.
		if err := m.prepare(a); err != nil {
			slog.Info("an account to be removed is not up to date", "account", a.ID, "err", err)
		}
		if only := unshared(a.Agent, home); len(only) > 0 {
			return protocol.Errorf(protocol.ErrNotEmpty, "only this account has %s in %s", strings.Join(only, ", "), home)
		}
	}
	// Not while an agent is being asked, see there.
	m.askMu.Lock()
	defer m.askMu.Unlock()
	// The login may be in the system's own store, where it would stay.
	ctx, cancel := context.WithTimeout(m.ctx, askLimit)
	defer cancel()
	if err := m.SignOut(ctx, a.Agent, m.loginOf(a)); err != nil {
		slog.Warn("removing an account without signing out of it", "agent", a.Agent, "account", a.ID, "err", err)
	}
	m.foldersMu.Lock()
	defer m.foldersMu.Unlock()
	if err := removeFolder(home); err != nil {
		return protocol.Errorf(protocol.ErrIO, "remove the directory of the account: %v", err)
	}
	if user, err := os.UserHomeDir(); err == nil {
		if file, err := UsageFile(user, a.ID); err == nil {
			_ = os.Remove(file)
		}
	}
	return nil
}

// SetDefault says which account sessions get that name none.
func (m *Manager) SetDefault(p protocol.AccountSetDefaultParams, known func(projectID string) bool) *protocol.Error {
	if !slices.Contains(agents, p.Agent) {
		return protocol.Errorf(protocol.ErrInvalidRequest, "no such agent: %q", p.Agent)
	}
	if p.ProjectID != "" && !known(p.ProjectID) {
		return protocol.Errorf(protocol.ErrNotFound, "no project %q", p.ProjectID)
	}
	m.mu.Lock()
	if p.AccountID != "" {
		a := m.find(p.AccountID)
		if a == nil || a.removing {
			m.mu.Unlock()
			return protocol.Errorf(protocol.ErrNotFound, "no account %q", p.AccountID)
		}
		if a.Agent != p.Agent {
			m.mu.Unlock()
			return protocol.Errorf(protocol.ErrInvalidRequest, "%q is an account of %s", p.AccountID, a.Agent)
		}
	}
	defaults := m.defaults
	if p.ProjectID != "" {
		if defaults = m.projects[p.ProjectID]; defaults == nil {
			defaults = make(map[string]string)
			m.projects[p.ProjectID] = defaults
		}
	}
	before, had := defaults[string(p.Agent)]
	if p.AccountID == "" {
		delete(defaults, string(p.Agent))
	} else {
		defaults[string(p.Agent)] = p.AccountID
	}
	perr := m.saveLocked()
	if perr != nil {
		delete(defaults, string(p.Agent))
		if had {
			defaults[string(p.Agent)] = before
		}
	}
	if len(defaults) == 0 && p.ProjectID != "" {
		delete(m.projects, p.ProjectID)
	}
	m.mu.Unlock()
	if perr == nil && before != p.AccountID {
		m.changed()
	}
	return perr
}

// ForgetProject drops the defaults of a project that is gone.
func (m *Manager) ForgetProject(id string) {
	m.mu.Lock()
	_, had := m.projects[id]
	if had {
		delete(m.projects, id)
		m.saveLocked()
	}
	m.mu.Unlock()
	if had {
		m.changed()
	}
}

// pickLocked returns the account that an agent gets in a project when none is
// named. leaving says that it may be one that is being removed. The caller
// holds m.mu.
func (m *Manager) pickLocked(agent protocol.Agent, project string, leaving bool) *account {
	for _, defaults := range []map[string]string{m.projects[project], m.defaults} {
		if a := m.find(defaults[string(agent)]); a != nil && (leaving || !a.removing) {
			return a
		}
	}
	return m.find(string(agent))
}

// Login returns how to start a program with an account: the one with an ID,
// or, when that is "", the one set for the directory the program starts in.
// A program that is no agent, such as a shell, gets what the agents that are
// started from it need.
func (m *Manager) Login(argv []string, id, cwd string) (session.Login, *protocol.Error) {
	agent := session.AgentOf(argv[0])
	project := ""
	if m.Projects != nil {
		project = m.Projects.ProjectOf(cwd)
	}
	// The one the session is for, and all that something in it may use.
	main, using, perr := m.choose(agent, id, project)
	if perr != nil {
		return session.Login{}, perr
	}

	login := session.Login{Env: make(map[string]string), Done: func() {}}
	if main != nil {
		login.Account, login.SignedOut = main.ID, m.signedOut(main)
		// Nothing is taken from a shell that is for no account: a key in its
		// environment may be there for other programs.
		login.Drop = m.loginOf(main).Drop
		signing := slices.ContainsFunc(argv[1:], func(arg string) bool { return arg == "login" || arg == "logout" })
		login.Done = sync.OnceFunc(func() { m.release(main, signing) })
	}
	for _, a := range using {
		if a.own {
			continue
		}
		if err := m.prepare(a); err != nil {
			if a == main {
				login.Done()
				return session.Login{}, protocol.Errorf(protocol.ErrIO, "the directory of the account: %v", err)
			}
			slog.Warn("the directory of an account is not as it should be", "account", a.ID, "err", err)
		}
		maps.Copy(login.Env, m.loginOf(a).Env)
	}
	return login, nil
}

// choose returns the account that a session is for, which a shell need not
// have, and one for every agent that may run in it. The first counts as used
// until it is released.
func (m *Manager) choose(agent protocol.Agent, id, project string) (main *account, using []*account, perr *protocol.Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id != "" {
		if main = m.find(id); main == nil {
			return nil, nil, protocol.Errorf(protocol.ErrNotFound, "no account %q", id)
		}
		if agent != "" && main.Agent != agent {
			return nil, nil, protocol.Errorf(protocol.ErrInvalidRequest, "%q is an account of %s", id, main.Agent)
		}
	} else if agent != "" {
		main = m.pickLocked(agent, project, true)
	}
	for _, each := range agents {
		switch {
		case main != nil && main.Agent == each:
			using = append(using, main)
		case agent == "":
			using = append(using, m.pickLocked(each, project, false))
		}
	}
	if main != nil && main.removing {
		return nil, nil, protocol.Errorf(protocol.ErrNotFound, "the account %q is being removed", main.ID)
	}
	if main != nil {
		main.uses++
	}
	return main, using, nil
}

func (m *Manager) signedOut(a *account) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return a.State == protocol.AccountSignedOut
}

// release says that a session with an account is over.
func (m *Manager) release(a *account, signing bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a.uses--
	// One that nobody was signed in to may have been signed in to meanwhile.
	if signing || a.asked && a.State != protocol.AccountSignedIn {
		m.askLocked(a)
	}
}

// loginOf returns what has an agent use an account.
func (m *Manager) loginOf(a *account) session.Login {
	login := session.Login{Account: a.ID}
	if a.own {
		return login
	}
	switch home := m.home(a); a.Agent {
	case protocol.AgentClaude:
		login.Env = map[string]string{envClaudeHome: home}
		login.Drop = claudePrivate
	case protocol.AgentCodex:
		login.Env = map[string]string{envCodexHome: home, envCodexState: codexState()}
		login.Drop = codexPrivate
	}
	return login
}
