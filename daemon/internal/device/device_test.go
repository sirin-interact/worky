package device

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/sirin-interact/worky/daemon/internal/peer"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/team"
)

const waitLimit = 20 * time.Second

func TestMain(m *testing.M) {
	slog.SetLogLoggerLevel(slog.LevelError)
	lastWord = time.Second
	os.Exit(m.Run())
}

type noProjects struct{}

func (noProjects) List() []protocol.Project { return nil }

// computer is the part of a daemon that has to do with devices. The usual
// protocol is one that repeats what it hears.
type computer struct {
	*Manager
	t     *testing.T
	dir   string
	name  string
	teams *team.Manager

	mu     sync.Mutex
	events []protocol.Event
}

func start(t *testing.T, name string) *computer {
	t.Helper()
	c := &computer{t: t, dir: t.TempDir(), name: name}
	c.open()
	t.Cleanup(func() { c.close() })
	return c
}

func (c *computer) open() {
	c.t.Helper()
	port, err := peer.New(peer.Options{File: filepath.Join(c.dir, "identity.json")})
	if err != nil {
		c.t.Fatal(err)
	}
	if c.teams, err = team.Open(team.Options{Dir: c.dir, Projects: noProjects{}, Port: port}); err != nil {
		c.t.Fatal(err)
	}
	if c.Manager, err = Open(Options{File: filepath.Join(c.dir, "devices.json"), Port: port, Name: c.name}); err != nil {
		c.t.Fatal(err)
	}
	c.Subscribe(func(event string, data any) {
		raw, _ := json.Marshal(data)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.events = append(c.events, protocol.Event{Event: event, Data: raw})
	})
	c.Start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, ok := From(r.Context())
		if !ok {
			c.t.Error("a request comes from nobody")
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_ = ws.Write(r.Context(), websocket.MessageText, []byte(from))
		for {
			typ, data, err := ws.Read(r.Context())
			if err != nil || ws.Write(r.Context(), typ, data) != nil {
				return
			}
		}
	}))
}

func (c *computer) close() {
	c.Manager.Close()
	c.teams.Close()
	c.Port.Close()
}

func (c *computer) restart() {
	c.t.Helper()
	c.close()
	c.open()
}

func (c *computer) link() string {
	c.t.Helper()
	res, perr := c.Link()
	if perr != nil {
		c.t.Fatal(perr)
	}
	return res.Link
}

func (c *computer) connect(link string) (protocol.Device, *protocol.Error) {
	res, perr := c.Connect(c.t.Context(), protocol.DeviceLinkParams{Link: link})
	return res.Device, perr
}

func (c *computer) must(link string) protocol.Device {
	c.t.Helper()
	d, perr := c.connect(link)
	if perr != nil {
		c.t.Fatalf("%s cannot connect: %v", c.name, perr)
	}
	return d
}

// talks calls a device, and has it repeat something.
func (c *computer) talks(to *computer) (*Call, error) {
	call, perr := c.Dial(c.t.Context(), to.Port.ID())
	if perr != nil {
		return nil, perr
	}
	ctx, cancel := context.WithTimeout(c.t.Context(), waitLimit)
	defer cancel()
	if _, from, err := call.WS.Read(ctx); err != nil || string(from) != c.Port.ID() {
		return call, fmt.Errorf("it takes %s for %q, %v", c.name, from, err)
	}
	return call, echo(ctx, call, "hello")
}

func echo(ctx context.Context, call *Call, text string) error {
	if err := call.WS.Write(ctx, websocket.MessageText, []byte(text)); err != nil {
		return err
	}
	if _, back, err := call.WS.Read(ctx); err != nil || string(back) != text {
		return fmt.Errorf("it repeats %q, %w", back, err)
	}
	return nil
}

func wantCode(t *testing.T, what string, err error, code protocol.ErrorCode, message string) {
	t.Helper()
	var perr *protocol.Error
	if !errors.As(err, &perr) || perr == nil || perr.Code != code || !strings.Contains(perr.Message, message) {
		t.Errorf("%s: %v, and not %s: %s", what, err, code, message)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(waitLimit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func remake(link string, change func(*invitation)) string {
	inv, perr := parseLink(link)
	if perr != nil {
		panic(perr)
	}
	change(&inv)
	return inv.link()
}

func TestLink(t *testing.T) {
	t.Parallel()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	if studio.Port.Listening() || studio.Busy() || studio.Port.ID() != "" {
		t.Error("a daemon without devices is open, or has a key it does not need")
	}
	if entries, err := os.ReadDir(studio.dir); err != nil || len(entries) != 0 {
		t.Errorf("it left %v behind, %v", entries, err)
	}
	link := studio.link()
	if !studio.Port.Listening() || !studio.Busy() || studio.List().LinkUntil == "" {
		t.Error("nobody could use the link")
	}
	d := laptop.must(link)
	if d.ID != studio.Port.ID() || d.Name != "Studio" || d.OS != thisSystem() {
		t.Errorf("Laptop knows %+v", d)
	}
	allowed := studio.List()
	if len(allowed.Allowed) != 1 || len(allowed.Known) != 0 || allowed.LinkUntil != "" || allowed.Allowed[0].Name != "Laptop" || allowed.Allowed[0].ID != laptop.Port.ID() {
		t.Errorf("Studio lets in %+v", allowed)
	}
	if laptop.Port.Listening() || laptop.Busy() {
		t.Error("Laptop is open to others, and only connects to them")
	}

	call, err := laptop.talks(studio)
	if err != nil {
		t.Fatal(err)
	}
	if !studio.List().Allowed[0].Connected || !laptop.List().Known[0].Connected {
		t.Error("neither of them says that they are connected")
	}
	// Studio got no way to Laptop with it.
	if _, err := studio.talks(laptop); err == nil {
		t.Error("it works in the other direction as well")
	}
	call.End()
	eventually(t, "Studio notices the end", func() bool { return !studio.List().Allowed[0].Connected })

	studio.mu.Lock()
	defer studio.mu.Unlock()
	at := slices.IndexFunc(studio.events, func(e protocol.Event) bool { return e.Event == protocol.EventDeviceJoined })
	if at < 0 || !strings.Contains(string(studio.events[at].Data), `"Laptop"`) {
		t.Fatalf("the clients heard %v", studio.events)
	}
	// Whoever waits for a device must not hear first that the link is gone.
	var before protocol.DeviceListResult
	if json.Unmarshal(studio.events[at-1].Data, &before) != nil || before.LinkUntil == "" {
		t.Errorf("before that they heard %s", studio.events[at-1].Data)
	}
}

func TestLinkIsForOne(t *testing.T) {
	t.Parallel()
	studio := start(t, "Studio")
	var guests []*computer
	for i := range 6 {
		guests = append(guests, start(t, fmt.Sprint("Guest ", i)))
	}
	for round := range 5 {
		link := studio.link()
		var all sync.WaitGroup
		results := make([]*protocol.Error, len(guests))
		begin := make(chan struct{})
		for i, g := range guests {
			all.Go(func() {
				<-begin
				_, results[i] = g.connect(link)
			})
		}
		close(begin)
		all.Wait()
		in := 0
		for i, perr := range results {
			if perr == nil {
				in++
				if _, err := guests[i].talks(studio); err != nil {
					t.Error(err)
				}
			} else {
				wantCode(t, "a guest who was late", perr, protocol.ErrPermissionDenied, "has been used")
			}
		}
		if in != 1 || len(studio.List().Allowed) != 1 {
			t.Fatalf("round %d: %d are in, and %d on the list", round, in, len(studio.List().Allowed))
		}
		if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: studio.List().Allowed[0].ID, Side: protocol.DeviceAllowed}); perr != nil {
			t.Fatal(perr)
		}
	}
}

func TestLinkEnds(t *testing.T) {
	old := linkFor
	linkFor = 300 * time.Millisecond
	defer func() { linkFor = old }()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	link := studio.link()
	eventually(t, "the port closes with the link", func() bool { return !studio.Port.Listening() })
	if studio.Busy() || studio.List().LinkUntil != "" {
		t.Error("the link is still there")
	}
	// Open for another reason, it says what is wrong.
	linkFor = time.Minute
	second := studio.link()
	_, perr := laptop.connect(link)
	wantCode(t, "a link that is over", perr, protocol.ErrPermissionDenied, "the link has ended")

	// The time counts, and not that a timer has noticed.
	late := studio.link()
	studio.Manager.mu.Lock()
	studio.offer.timer.Stop()
	studio.offer.until = time.Now().Add(-time.Millisecond)
	studio.Manager.mu.Unlock()
	_, perr = laptop.connect(late)
	wantCode(t, "a link that is just over", perr, protocol.ErrPermissionDenied, "the link has ended")

	// A new one ends the one before.
	second = studio.link()
	third := studio.link()
	_, perr = laptop.connect(second)
	wantCode(t, "the link before", perr, protocol.ErrPermissionDenied, "the link has ended")
	if perr := studio.Unlink(protocol.DeviceLinkParams{Link: second}); perr != nil || studio.List().LinkUntil == "" {
		t.Errorf("ending the one before ended the other: %v", perr)
	}
	if perr := studio.Unlink(protocol.DeviceLinkParams{Link: third}); perr != nil || studio.Port.Listening() {
		t.Errorf("the link is not ended: %v", perr)
	}
	// It is in memory only.
	fourth := studio.link()
	studio.restart()
	studio.link()
	_, perr = laptop.connect(remake(fourth, func(i *invitation) { i.Routes = studio.Port.Routes() }))
	wantCode(t, "a link from before a restart", perr, protocol.ErrPermissionDenied, "the link has ended")
	if len(studio.List().Allowed) != 0 {
		t.Errorf("on the list: %+v", studio.List().Allowed)
	}
}

// Neither a machine that slept nor a clock that is set back makes a link last.
func TestOver(t *testing.T) {
	now := time.Now()
	o := offer{until: now.Add(linkFor)}
	for what, tt := range map[string]struct {
		at   time.Time
		over bool
	}{
		"right away":            {now, false},
		"just before":           {now.Add(linkFor - time.Second), false},
		"at the end":            {now.Add(linkFor), true},
		"by the wall clock":     {now.Add(linkFor).Round(0), true},
		"with the clock behind": {now.Add(-time.Hour).Round(0), false},
	} {
		if o.over(tt.at) != tt.over {
			t.Errorf("%s: it is over: %v", what, !tt.over)
		}
	}
}

func TestRemoved(t *testing.T) {
	t.Parallel()
	studio, laptop, tablet := start(t, "Studio"), start(t, "Laptop"), start(t, "Tablet")
	link := studio.link()
	laptop.must(link)
	tablet.must(studio.link())
	first, err := laptop.talks(studio)
	if err != nil {
		t.Fatal(err)
	}
	second, err := laptop.talks(studio)
	if err != nil {
		t.Fatal(err)
	}
	other, err := tablet.talks(studio)
	if err != nil {
		t.Fatal(err)
	}
	waiting := studio.link()
	if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: tablet.Port.ID(), Side: protocol.DeviceKnown}); perr == nil {
		t.Error("it was removed from the other list")
	}
	gone := time.Now()
	if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: laptop.Port.ID(), Side: protocol.DeviceAllowed}); perr != nil {
		t.Fatal(perr)
	}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	for _, call := range []*Call{first, second} {
		if echo(ctx, call, "still here?") == nil {
			t.Error("a removed device is still heard")
		}
	}
	if took := time.Since(gone); took > 2*time.Second {
		t.Errorf("it was cut after %v", took)
	}
	if err := echo(ctx, other, "me too?"); err != nil {
		t.Errorf("the other device was cut as well: %v", err)
	}
	out := func(when string) {
		t.Helper()
		_, err := laptop.talks(studio)
		wantCode(t, when, err, protocol.ErrPermissionDenied, "does not let this one in")
		_, perr := laptop.connect(remake(link, func(i *invitation) { i.Routes = studio.Port.Routes() }))
		wantCode(t, when+", with its old link", perr, protocol.ErrPermissionDenied, "")
	}
	out("a removed device")
	_, perr := laptop.connect(waiting)
	wantCode(t, "with a link it could have seen", perr, protocol.ErrPermissionDenied, "the link has ended")
	studio.restart()
	laptop.restart()
	out("after a restart")
	if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: laptop.Port.ID(), Side: protocol.DeviceAllowed}); perr == nil || perr.Code != protocol.ErrNotFound {
		t.Errorf("removed twice: %v", perr)
	}
	// A new link is a new decision.
	laptop.must(studio.link())
	if call, err := laptop.talks(studio); err != nil {
		t.Error(err)
	} else if perr := laptop.Remove(protocol.DeviceRemoveParams{DeviceID: studio.Port.ID(), Side: protocol.DeviceKnown}); perr != nil {
		t.Error(perr)
	} else if echo(ctx, call, "bye") == nil {
		t.Error("a device that this one forgot is still connected")
	}
	if _, err := laptop.talks(studio); err == nil {
		t.Error("it is still known")
	}
}

// The last device that is removed while it is connected hears why, though the
// port closes after it.
func TestLastWord(t *testing.T) {
	t.Parallel()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	laptop.must(studio.link())
	if _, err := laptop.talks(studio); err != nil {
		t.Fatal(err)
	}
	if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: laptop.Port.ID(), Side: protocol.DeviceAllowed}); perr != nil {
		t.Fatal(perr)
	}
	if studio.Busy() {
		t.Error("the daemon stays for nobody")
	}
	_, err := laptop.talks(studio)
	wantCode(t, "right after it was removed", err, protocol.ErrPermissionDenied, "does not let this one in")
	eventually(t, "the port closes", func() bool { return !studio.Port.Listening() })
}

// A device is out even when its removal cannot be written down.
func TestRemovedWithoutADisk(t *testing.T) {
	t.Parallel()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	laptop.must(studio.link())
	if err := os.Remove(studio.File); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(studio.File, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: laptop.Port.ID(), Side: protocol.DeviceAllowed})
	wantCode(t, "a removal that is not saved", perr, protocol.ErrIO, "")
	studio.link()
	_, err := laptop.talks(studio)
	wantCode(t, "after it", err, protocol.ErrPermissionDenied, "")
	// And nobody new gets in who would be forgotten.
	_, perr = laptop.connect(studio.link())
	wantCode(t, "a new device", perr, protocol.ErrIO, "")
	if len(studio.List().Allowed) != 0 {
		t.Errorf("on the list: %+v", studio.List().Allowed)
	}
	if err := os.RemoveAll(studio.File); err != nil {
		t.Fatal(err)
	}
}

func TestAnotherKeyAtTheAddress(t *testing.T) {
	t.Parallel()
	studio, laptop, wrong := start(t, "Studio"), start(t, "Laptop"), start(t, "Wrong")
	laptop.must(studio.link())
	wrong.link()
	at := wrong.Port.Routes()
	laptop.Manager.mu.Lock()
	laptop.lists.Known[0].Routes = at
	laptop.Manager.mu.Unlock()
	_, err := laptop.talks(studio)
	wantCode(t, "another daemon at the address", err, protocol.ErrUnavailable, "does not answer")
	link := studio.link()
	_, perr := laptop.connect(remake(link, func(i *invitation) { i.Routes = at }))
	wantCode(t, "a link that leads elsewhere", perr, protocol.ErrUnavailable, "does not answer")
	if len(wrong.List().Allowed) != 0 || wrong.List().LinkUntil == "" {
		t.Errorf("the other daemon has %+v", wrong.List())
	}
	_, perr = studio.connect(link)
	wantCode(t, "a link to oneself", perr, protocol.ErrInvalidRequest, "this device itself")
}

func TestTeamsAndDevicesAreApart(t *testing.T) {
	t.Parallel()
	studio, member, friend := start(t, "Studio"), start(t, "Member"), start(t, "Friend")
	created, perr := studio.teams.Create(protocol.TeamCreateParams{Name: "App"})
	if perr != nil {
		t.Fatal(perr)
	}
	id := protocol.TeamInviteParams{TeamID: created.Team.ID}
	invite, perr := studio.teams.Invite(id)
	if perr != nil {
		t.Fatal(perr)
	}
	if _, perr := member.teams.Join(protocol.TeamJoinParams{Link: invite.Link}); perr != nil {
		t.Fatal(perr)
	}
	// What a team's link says, as a member can read it.
	var team map[string]any
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(invite.Link, "worky://team/"))
	if err != nil || json.Unmarshal(data, &team) != nil {
		t.Fatal(err)
	}
	forge := func(secret string) string {
		return invitation{Version: 1, Key: studio.Port.ID(), Secret: secret, Name: "x", Routes: studio.Port.Routes()}.link()
	}
	_, perr = member.connect(forge(team["s"].(string)))
	wantCode(t, "a member with the secret of the team", perr, protocol.ErrPermissionDenied, "the link has ended")
	_, perr = member.connect(invite.Link)
	wantCode(t, "a member with the link of the team", perr, protocol.ErrInvalidRequest, "not a link to a device")
	_, _, perr = member.reach(t.Context(), studio.Port.ID(), studio.Port.Routes(), "")
	wantCode(t, "a member with its key alone", perr, protocol.ErrPermissionDenied, "does not let this one in")

	// The reverse, while a link is good and after it was used.
	link := studio.link()
	inv, _ := parseLink(link)
	pose := func() *protocol.Error {
		team["s"] = inv.Secret
		data, _ := json.Marshal(team)
		_, perr := friend.teams.Join(protocol.TeamJoinParams{Link: "worky://team/" + base64.RawURLEncoding.EncodeToString(data)})
		return perr
	}
	wantCode(t, "a guest with the secret of a device's link", pose(), protocol.ErrUnauthorized, "")
	if studio.List().LinkUntil == "" {
		t.Error("the link was used up by that")
	}
	friend.must(link)
	wantCode(t, "a device that wants to be a member", pose(), protocol.ErrUnauthorized, "")
	delta, perr := studio.teams.Get(protocol.TeamGetParams{TeamID: created.Team.ID})
	if perr != nil || len(delta.Members) != 2 || len(studio.List().Allowed) != 1 {
		t.Errorf("%d members, and the devices %+v, %v", len(delta.Members), studio.List().Allowed, perr)
	}
	if call, err := friend.talks(studio); err != nil {
		t.Error(err)
	} else {
		call.End()
	}

	// Each keeps the port open without the other.
	if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: friend.Port.ID(), Side: protocol.DeviceAllowed}); perr != nil || !studio.Port.Listening() {
		t.Errorf("the port closed under the team: %v", perr)
	}
	friend.must(studio.link())
	if perr := studio.teams.Leave(protocol.TeamIDParams{TeamID: created.Team.ID}); perr != nil {
		t.Fatal(perr)
	}
	if call, err := friend.talks(studio); err != nil {
		t.Errorf("the port closed under the devices: %v", err)
	} else {
		call.End()
	}
	if perr := studio.Remove(protocol.DeviceRemoveParams{DeviceID: friend.Port.ID(), Side: protocol.DeviceAllowed}); perr != nil {
		t.Fatal(perr)
	}
	eventually(t, "the port closes when nobody needs it", func() bool { return !studio.Port.Listening() })
}

func TestStrangers(t *testing.T) {
	t.Parallel()
	studio, laptop, eve := start(t, "Studio"), start(t, "Laptop"), start(t, "Eve")
	laptop.must(studio.link())
	link := studio.link()
	for range 40 {
		_, perr := eve.connect(remake(link, func(i *invitation) { i.Secret = peer.NewSecret() }))
		wantCode(t, "a guess", perr, protocol.ErrPermissionDenied, "the link has ended")
	}
	if len(studio.List().Allowed) != 1 || studio.List().LinkUntil == "" {
		t.Errorf("after the guesses: %+v", studio.List())
	}
	// Those who take all the room there is and say nothing do not keep the
	// others out for long.
	address := strings.TrimPrefix(studio.Port.Routes()[0], "tcp://")
	var silent []net.Conn
	for range 40 {
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		silent = append(silent, c)
	}
	_, err := laptop.talks(studio)
	wantCode(t, "without room", err, protocol.ErrUnavailable, "")
	for _, c := range silent {
		c.Close()
	}
	eventually(t, "Laptop gets in again", func() bool {
		call, err := laptop.talks(studio)
		if err == nil {
			call.End()
		}
		return err == nil
	})
	eve.must(link)
}

func TestFoundAgain(t *testing.T) {
	t.Parallel()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	laptop.must(studio.link())
	if perr := laptop.Rename(protocol.DeviceRenameParams{DeviceID: studio.Port.ID(), Side: protocol.DeviceKnown, Name: "Upstairs"}); perr != nil {
		t.Fatal(perr)
	}
	call, err := laptop.talks(studio)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	studio.close()
	if echo(ctx, call, "anyone?") == nil {
		t.Error("a daemon that ended goes on")
	}
	_, err = laptop.talks(studio)
	wantCode(t, "while it is away", err, protocol.ErrUnavailable, "")
	studio.open()
	if call, err = laptop.talks(studio); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	call.End()

	// Something else is at its port when it starts again.
	was := studio.Port.Routes()
	studio.close()
	squatter, err := net.Listen("tcp", strings.TrimPrefix(was[0], "tcp://"))
	if err != nil {
		t.Fatal(err)
	}
	defer squatter.Close()
	go func() {
		for {
			c, err := squatter.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	studio.open()
	if slices.Equal(studio.Port.Routes(), was) {
		t.Fatal("it has not moved")
	}
	// One of the ways to it still works, and brings the others along.
	laptop.Manager.mu.Lock()
	laptop.lists.Known[0].Routes = append([]string{"relay://later/on"}, append(was, studio.Port.Routes()...)...)
	laptop.Manager.mu.Unlock()
	if call, err = laptop.talks(studio); err != nil {
		t.Fatalf("over another way: %v", err)
	}
	call.End()
	laptop.restart() // it is on disk
	laptop.Manager.mu.Lock()
	known := laptop.lists.Known[0]
	laptop.Manager.mu.Unlock()
	if !slices.Equal(known.Routes, studio.Port.Routes()) || known.Name != "Upstairs" {
		t.Errorf("Laptop has %+v", known)
	}

	// None of them does. A new link says where it is.
	laptop.Manager.mu.Lock()
	laptop.lists.Known[0].Routes = was
	laptop.Manager.mu.Unlock()
	_, err = laptop.talks(studio)
	wantCode(t, "after it moved", err, protocol.ErrUnavailable, "")
	if d := laptop.must(studio.link()); d.Name != "Upstairs" || len(laptop.List().Known) != 1 || len(studio.List().Allowed) != 1 {
		t.Errorf("Laptop knows %+v, and Studio %+v", laptop.List().Known, studio.List().Allowed)
	}
	if _, err = laptop.talks(studio); err != nil {
		t.Error(err)
	}
}

// A workyd from before the devices hangs up on them.
func TestTooOld(t *testing.T) {
	t.Parallel()
	laptop := start(t, "Laptop")
	old, err := peer.New(peer.Options{File: filepath.Join(t.TempDir(), "identity.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(old.Close)
	old.Serve(peer.Teams, func(*peer.Guest) {})
	if err := old.Open(peer.Teams); err != nil {
		t.Fatal(err)
	}
	link := invitation{Version: 1, Key: old.ID(), Secret: peer.NewSecret(), Name: "Old", Routes: old.Routes()}.link()
	_, perr := laptop.connect(link)
	wantCode(t, "an old workyd", perr, protocol.ErrUnsupportedProtocol, "too old")

	// One that speaks another version says so.
	old.Serve(peer.Devices, func(g *peer.Guest) { _ = g.WriteFrame(answer{Refused: refusedVersion}) })
	_, perr = laptop.connect(link)
	wantCode(t, "another version", perr, protocol.ErrUnsupportedProtocol, "")
	studio := start(t, "Studio")
	studio.link()
	if err := laptop.Port.Identify(); err != nil {
		t.Fatal(err)
	}
	l, err := laptop.Port.Self().Dial(t.Context(), studio.Port.ID(), studio.Port.Routes())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var a answer
	if err := l.WriteFrame(map[peer.Kind]hello{peer.Devices: {Version: wireVersion + 1}}); err != nil || l.ReadFrame(&a, maxAnswer, waitLimit) != nil || a.Refused != refusedVersion {
		t.Errorf("a later version is told %+v, %v", a, err)
	}
}

func TestListIsFull(t *testing.T) {
	t.Parallel()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	link := studio.link()
	studio.Manager.mu.Lock()
	for i := range maxDevices {
		studio.lists.Allowed = append(studio.lists.Allowed, record{ID: fmt.Sprint("device ", i), Name: "x"})
	}
	studio.Manager.mu.Unlock()
	_, perr := laptop.connect(link)
	wantCode(t, "one too many", perr, protocol.ErrLimit, "")
	if _, perr := studio.Link(); perr == nil || perr.Code != protocol.ErrLimit {
		t.Errorf("a link for one too many: %v", perr)
	}
}

// A broken list lets nobody in, rather than keeping the daemon from starting.
func TestBrokenList(t *testing.T) {
	t.Parallel()
	studio, laptop := start(t, "Studio"), start(t, "Laptop")
	laptop.must(studio.link())
	studio.close()
	if err := os.WriteFile(studio.File, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	studio.open()
	if list := studio.List(); len(list.Allowed) != 0 || studio.Port.Listening() {
		t.Errorf("it lets in %+v", list.Allowed)
	}
}

func TestLinkForm(t *testing.T) {
	routes := []string{
		"tcp://100.64.100.100:7434", "tcp://192.168.100.100:7434", "tcp://10.100.100.100:7434", "tcp://[fd7a:115c:a1e0:1234:1234:1234:1234:1234]:7434",
		"tcp://172.16.100.100:7434",
	}
	inv := invitation{Version: 1, Key: strings.Repeat("k", 43), Secret: peer.NewSecret(), Name: strings.Repeat("작업실 ", 10), Routes: routes}
	link := inv.link()
	got, perr := parseLink(link[:40] + "\r\n  " + link[40:] + "\n")
	if perr != nil {
		t.Fatal(perr)
	}
	if len(link) > maxLink || len(got.Routes) < 3 || !slices.Equal(got.Routes, routes[:len(got.Routes)]) {
		t.Errorf("%d characters, and it leads to %v", len(link), got.Routes)
	}
	if !strings.HasPrefix(got.Name, "작업실 작업실") || !strings.HasPrefix(inv.Name, got.Name) {
		t.Errorf("the name is %q", got.Name)
	}
	inv.Name, inv.Routes = "Studio", []string{"tcp://192.0.2.7:7434", "tcp://192.0.2.7:9000", "tcp://[fd00::7]:7434", "relay://example/x"}
	if got, _ = parseLink(inv.link()); !slices.Equal(got.Routes, inv.Routes) {
		t.Errorf("it leads to %v", got.Routes)
	}
	t.Log(len(inv.link()), "characters for", inv.Routes)
	// However many ways there are, those through two relays are among them.
	inv.Routes = append(slices.Repeat([]string{"tcp://192.0.2.107:7434"}, 10), "relay://relay-one.example.com", "relay://relay-two.example.com")
	link = inv.link()
	if got, _ = parseLink(link); len(link) > maxLink || len(got.Routes) < 3 || !slices.Equal(got.Routes[len(got.Routes)-2:], inv.Routes[10:]) {
		t.Errorf("%d characters, and it leads to %v", len(link), got.Routes)
	}
	inv.Routes = []string{"tcp://192.0.2.107:7434", "tcp://192.0.2.108:7434"}
	for _, name := range peer.OwnRelays {
		inv.Routes = append(inv.Routes, "relay://"+name)
	}
	link = inv.link()
	if got, _ = parseLink(link); len(link) > maxLink || len(got.Routes) < 1+len(peer.OwnRelays) || got.Name != inv.Name {
		t.Errorf("%d characters for %s, and it leads to %v", len(link), got.Name, got.Routes)
	}

	// The longest name of a relay fits as well, at the cost of the device's.
	inv.Name = strings.Repeat("한", 60)
	longest := "relay://" + strings.Repeat("a", 53) + ".xy.com"
	inv.Routes = []string{"tcp://192.0.2.107:7434", "tcp://192.0.2.108:7434", longest, "relay://b" + longest[9:]}
	link = inv.link()
	if got, _ = parseLink(link); len(link) > maxLink || !slices.Equal(got.Routes, []string{"tcp://192.0.2.107:7434", longest}) || len(got.Name) < minLinkName-2 || strings.Trim(got.Name, "한") != "" {
		t.Errorf("%d characters for %q, which leads to %v", len(link), got.Name, got.Routes)
	}
	if err := peer.CheckRelay(strings.TrimPrefix(longest, "relay://")); err != nil {
		t.Error(err)
	}
	if peer.CheckRelay("a"+strings.TrimPrefix(longest, "relay://")) == nil {
		t.Error("a longer one is a relay")
	}

	raw := func(text string) string { return linkPrefix + base64.RawURLEncoding.EncodeToString([]byte(text)) }
	for what, bad := range map[string]string{
		"nothing": "", "an address": "https://example.com", "another link": "worky://team/e30", "no JSON": raw("{"), "no key": raw(`{"v":1}`),
		"a short secret": remakeUnchecked(inv, func(i *invitation) { i.Secret = "A" }),
		"no secret":      remakeUnchecked(inv, func(i *invitation) { i.Secret = "" }),
		"a strange key":  remakeUnchecked(inv, func(i *invitation) { i.Key = "../" + i.Key[3:] }),
	} {
		_, perr := parseLink(bad)
		wantCode(t, what, perr, protocol.ErrInvalidRequest, "not a link to a device")
	}
	_, perr = parseLink(remakeUnchecked(inv, func(i *invitation) { i.Version = 2 }))
	wantCode(t, "a later version", perr, protocol.ErrUnsupportedProtocol, "")
	if text := fmt.Sprintf("%v", inv); strings.Contains(text, inv.Secret) {
		t.Error("the secret would get into a log")
	}
}

func remakeUnchecked(i invitation, change func(*invitation)) string {
	change(&i)
	return i.link()
}
