package team

import (
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// What a list may hold. Together with maxSize they bound what a host keeps in
// memory and on disk, and what it sends to a member that starts over.
const (
	maxTitle   = 200     // characters
	maxBody    = 8 << 10 // bytes, like the ones below
	maxNote    = 2 << 10
	maxBranch  = 200
	maxName    = 60 // characters
	maxNotes   = 20 // of one item; the oldest go first
	maxLive    = 500
	maxDone    = 100 // the oldest go first
	maxMembers = 32
	maxTombs   = 512

	// maxSize is for all items and members together, as JSON. With it a whole
	// list fits into one message of the protocol.
	maxSize = 768 << 10
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// tomb remembers that something was removed, for a copy that still has it.
type tomb struct {
	ID     string `json:"id"`
	Rev    int64  `json:"rev"`
	Member bool   `json:"member,omitempty"`
}

// state is a list at one revision. The items and members in it are never
// changed, only replaced.
type state struct {
	epoch, rev int64
	// floor is the oldest revision a delta can start from. What was removed
	// up to it is forgotten.
	floor   int64
	items   map[string]*protocol.TeamItem
	members map[string]*protocol.TeamMember
	tombs   []tomb
	size    int
}

func newState() *state {
	return &state{items: make(map[string]*protocol.TeamItem), members: make(map[string]*protocol.TeamMember)}
}

// sizeOf is what something weighs in a message.
func sizeOf(v any) int { return len(encode(v)) + 1 }

func encode(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // plain protocol structs only
	}
	return data
}

// apply brings the state to the revision of d. The host, the copies and the
// reading from disk all go through here.
func (s *state) apply(d *protocol.TeamDelta) {
	if d.Reset {
		*s = *newState()
		s.floor = d.Rev
	}
	s.epoch, s.rev = d.Epoch, d.Rev
	for i := range d.Items {
		item := d.Items[i]
		if old := s.items[item.ID]; old != nil {
			s.size -= sizeOf(old)
		}
		s.items[item.ID] = &item
		s.size += sizeOf(&item)
	}
	for i := range d.Members {
		member := d.Members[i]
		if old := s.members[member.ID]; old != nil {
			s.size -= sizeOf(old)
		}
		s.members[member.ID] = &member
		s.size += sizeOf(&member)
	}
	for _, id := range d.Removed {
		if old := s.items[id]; old != nil {
			s.size -= sizeOf(old)
			delete(s.items, id)
		}
		s.tombs = append(s.tombs, tomb{ID: id, Rev: d.Rev})
	}
	for _, id := range d.Left {
		if old := s.members[id]; old != nil {
			s.size -= sizeOf(old)
			delete(s.members, id)
		}
		s.tombs = append(s.tombs, tomb{ID: id, Rev: d.Rev, Member: true})
	}
	if extra := len(s.tombs) - maxTombs; extra > 0 {
		s.floor = max(s.floor, s.tombs[extra-1].Rev)
		s.tombs = slices.Clone(s.tombs[extra:])
	}
}

// since returns what takes a copy at rev to now. A copy that is of another
// line of revisions, or too old, gets everything.
func (s *state) since(epoch, rev int64) *protocol.TeamDelta {
	d := emptyDelta()
	d.Epoch, d.Rev = s.epoch, s.rev
	d.Reset = epoch != s.epoch || rev > s.rev || rev < s.floor
	if d.Reset {
		rev = -1
	}
	for _, item := range s.items {
		if item.Rev > rev {
			d.Items = append(d.Items, *item)
		}
	}
	for _, member := range s.members {
		if member.Rev > rev {
			d.Members = append(d.Members, *member)
		}
	}
	slices.SortFunc(d.Items, func(a, b protocol.TeamItem) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(d.Members, func(a, b protocol.TeamMember) int { return strings.Compare(a.ID, b.ID) })
	if !d.Reset {
		for _, t := range s.tombs {
			switch {
			case t.Rev <= rev:
			case t.Member && s.members[t.ID] == nil:
				d.Left = append(d.Left, t.ID)
			case !t.Member && s.items[t.ID] == nil:
				d.Removed = append(d.Removed, t.ID)
			}
		}
	}
	return d
}

// emptyDelta has lists rather than nil, for the JSON.
func emptyDelta() *protocol.TeamDelta {
	return &protocol.TeamDelta{
		Items: []protocol.TeamItem{}, Removed: []string{}, Members: []protocol.TeamMember{}, Left: []string{},
	}
}

func empty(d *protocol.TeamDelta) bool {
	return !d.Reset && len(d.Items)+len(d.Removed)+len(d.Members)+len(d.Left) == 0
}

// change starts the delta to the next revision.
func (s *state) change() *protocol.TeamDelta {
	d := emptyDelta()
	d.Epoch, d.Rev = s.epoch, s.rev+1
	return d
}

func (s *state) nameOf(id string) string {
	if m := s.members[id]; m != nil {
		return m.Name
	}
	return "a former member"
}

// admit cleans what a host sent for the copy here, and refuses what no list may
// hold. A host is trusted with the list, not with this machine.
func (s *state) admit(d *protocol.TeamDelta) error {
	base := s
	if d.Reset {
		base = newState()
	}
	size, items, members := base.size, len(base.items), len(base.members)
	for i := range d.Items {
		item := &d.Items[i]
		item.Title, item.Body, item.Branch = oneLine(item.Title), text(item.Body), oneLine(item.Branch)
		if !known(item.ID) || len([]rune(item.Title)) > maxTitle || len(item.Body) > maxBody || len(item.Branch) > maxBranch || len(item.Notes) > maxNotes {
			return errTooMuch
		}
		if item.Notes == nil {
			item.Notes = []protocol.TeamNote{}
		}
		for n := range item.Notes {
			note := &item.Notes[n]
			if note.Text = text(note.Text); !known(note.ID) || len(note.Text) > maxNote {
				return errTooMuch
			}
		}
		if old := base.items[item.ID]; old != nil {
			size -= sizeOf(old)
			items--
		}
		size += sizeOf(item)
		items++
	}
	for i := range d.Members {
		member := &d.Members[i]
		if member.Name = cleanName(member.Name); !known(member.ID) {
			return errTooMuch
		}
		if old := base.members[member.ID]; old != nil {
			size -= sizeOf(old)
			members--
		}
		size += sizeOf(member)
		members++
	}
	for _, id := range d.Removed {
		if !known(id) {
			return errTooMuch
		}
		if old := base.items[id]; old != nil {
			size -= sizeOf(old)
			items--
		}
	}
	for _, id := range d.Left {
		if !known(id) {
			return errTooMuch
		}
		if old := base.members[id]; old != nil {
			size -= sizeOf(old)
			members--
		}
	}
	// Some room beyond what this version allows, for a host of a later one.
	if size > maxSize+maxSize/4 || items > 2*(maxLive+maxDone) || members > 2*maxMembers || len(d.Removed)+len(d.Left) > 4*maxTombs {
		return errTooMuch
	}
	return nil
}

// known tells whether something from a host can be an id.
func known(id string) bool { return id != "" && len(id) <= 64 && id == oneLine(id) }

// check refuses a command that is malformed, whatever the list has in it.
func check(c *protocol.TeamCommand) *protocol.Error {
	if !idPattern.MatchString(c.ID) {
		return protocol.Errorf(protocol.ErrInvalidRequest, "a command needs an id of 8 to 64 letters and digits")
	}
	if c.Kind != protocol.TeamAdd && !idPattern.MatchString(c.ItemID) {
		return protocol.Errorf(protocol.ErrInvalidRequest, "the command names no item")
	}
	c.Title = oneLine(c.Title)
	c.Body = text(c.Body)
	c.Text = text(c.Text)
	switch c.Kind {
	case protocol.TeamAdd, protocol.TeamEdit:
		if c.Title == "" {
			return protocol.Errorf(protocol.ErrInvalidRequest, "an item needs a title")
		}
		if len([]rune(c.Title)) > maxTitle || len(c.Body) > maxBody {
			return protocol.Errorf(protocol.ErrLimit, "the text is too long")
		}
	case protocol.TeamNoteAdd:
		if c.Text == "" {
			return protocol.Errorf(protocol.ErrInvalidRequest, "a note needs a text")
		}
		if len(c.Text) > maxNote {
			return protocol.Errorf(protocol.ErrLimit, "the text is too long")
		}
	case protocol.TeamClaim:
		if c.Branch != oneLine(c.Branch) || len(c.Branch) > maxBranch {
			return protocol.Errorf(protocol.ErrInvalidRequest, "invalid branch name")
		}
	case protocol.TeamRelease, protocol.TeamDone, protocol.TeamReopen, protocol.TeamRemove:
	default:
		return protocol.Errorf(protocol.ErrInvalidRequest, "unknown command %q", c.Kind)
	}
	return nil
}

// plan returns the change that a command of a member makes, or nil when it has
// been made already. Every command can come a second time, after a connection
// was lost before its answer.
func (s *state) plan(c protocol.TeamCommand, by string, now time.Time) (*protocol.TeamDelta, *protocol.Error) {
	if perr := check(&c); perr != nil {
		return nil, perr
	}
	d := s.change()
	at := stamp(now)
	if c.Kind == protocol.TeamAdd {
		if s.items[c.ID] != nil || slices.ContainsFunc(s.tombs, func(t tomb) bool { return t.ID == c.ID }) {
			return nil, nil
		}
		if perr := s.crowded(); perr != nil {
			return nil, perr
		}
		d.Items = append(d.Items, protocol.TeamItem{
			ID: c.ID, Title: c.Title, Body: c.Body, State: protocol.TeamItemOpen, By: by, CreatedAt: at, StateAt: at,
			Notes: []protocol.TeamNote{}, TextRev: d.Rev, Rev: d.Rev,
		})
		return s.fit(d)
	}

	old := s.items[c.ItemID]
	if old == nil {
		if c.Kind == protocol.TeamRemove {
			return nil, nil
		}
		return nil, protocol.Errorf(protocol.ErrNotFound, "no such item")
	}
	item := *old
	item.Rev = d.Rev
	taken := item.State == protocol.TeamItemDoing && item.Owner != by && !c.Force
	occupied := func() *protocol.Error {
		return protocol.Errorf(protocol.ErrConflict, "%s works on it", s.nameOf(item.Owner))
	}
	move := func(to protocol.TeamItemState, owner string) { item.State, item.Owner, item.StateAt = to, owner, at }

	switch c.Kind {
	case protocol.TeamEdit:
		if item.Title == c.Title && item.Body == c.Body {
			return nil, nil
		}
		if c.Expect != item.TextRev {
			return nil, protocol.Errorf(protocol.ErrConflict, "someone else has changed the text")
		}
		item.Title, item.Body, item.TextRev = c.Title, c.Body, d.Rev
	case protocol.TeamClaim:
		if item.State == protocol.TeamItemDoing && item.Owner == by {
			if c.Branch == "" || c.Branch == item.Branch {
				return nil, nil
			}
			item.Branch = c.Branch
			break
		}
		if item.State == protocol.TeamItemDone {
			return nil, protocol.Errorf(protocol.ErrConflict, "it is done")
		}
		if taken {
			return nil, occupied()
		}
		move(protocol.TeamItemDoing, by)
		item.Branch = c.Branch
	case protocol.TeamRelease:
		if item.State != protocol.TeamItemDoing || taken {
			return nil, nil // the member does not have it, which is what was asked for
		}
		move(protocol.TeamItemOpen, "")
		item.Branch = ""
	case protocol.TeamDone:
		if item.State == protocol.TeamItemDone {
			return nil, nil
		}
		if taken {
			return nil, occupied()
		}
		owner := item.Owner
		if owner == "" || c.Force {
			owner = by
		}
		move(protocol.TeamItemDone, owner)
	case protocol.TeamReopen:
		if item.State != protocol.TeamItemDone {
			return nil, nil
		}
		if perr := s.crowded(); perr != nil {
			return nil, perr
		}
		move(protocol.TeamItemOpen, "")
		item.Branch = ""
	case protocol.TeamNoteAdd:
		if slices.ContainsFunc(item.Notes, func(n protocol.TeamNote) bool { return n.ID == c.ID }) {
			return nil, nil
		}
		notes := append(slices.Clone(item.Notes), protocol.TeamNote{ID: c.ID, By: by, At: at, Text: c.Text})
		item.Notes = notes[max(0, len(notes)-maxNotes):]
	case protocol.TeamRemove:
		if taken {
			return nil, occupied()
		}
		d.Removed = append(d.Removed, item.ID)
		return d, nil
	}
	d.Items = append(d.Items, item)
	return s.fit(d)
}

// crowded refuses another item that is not finished when there are too many.
func (s *state) crowded() *protocol.Error {
	if live := len(s.items) - len(s.done()); live >= maxLive {
		return protocol.Errorf(protocol.ErrLimit, "the list has %d open items, which is the most", live)
	}
	return nil
}

// done returns the finished items, the oldest first.
func (s *state) done() []*protocol.TeamItem {
	list := slices.DeleteFunc(slices.Collect(maps.Values(s.items)), func(i *protocol.TeamItem) bool { return i.State != protocol.TeamItemDone })
	slices.SortFunc(list, func(a, b *protocol.TeamItem) int {
		return cmp.Or(strings.Compare(a.StateAt, b.StateAt), strings.Compare(a.ID, b.ID))
	})
	return list
}

// fit makes room for a change by dropping what was finished longest ago. When
// that is not enough, the change is refused.
func (s *state) fit(d *protocol.TeamDelta) (*protocol.TeamDelta, *protocol.Error) {
	size, touched := s.size, make(map[string]bool)
	done := s.done()
	finished := len(done)
	for i := range d.Items {
		item := &d.Items[i]
		touched[item.ID] = true
		old := s.items[item.ID]
		if old != nil {
			size -= sizeOf(old)
		}
		size += sizeOf(item)
		if item.State == protocol.TeamItemDone && (old == nil || old.State != protocol.TeamItemDone) {
			finished++
		}
	}
	for i := range d.Members {
		if old := s.members[d.Members[i].ID]; old != nil {
			size -= sizeOf(old)
		}
		size += sizeOf(&d.Members[i])
	}
	for _, item := range done {
		if size <= maxSize && finished <= maxDone {
			break
		}
		if touched[item.ID] {
			continue
		}
		d.Removed = append(d.Removed, item.ID)
		size -= sizeOf(item)
		finished--
	}
	if size > maxSize {
		return nil, protocol.Errorf(protocol.ErrLimit, "the list is full; remove items that are not needed")
	}
	return d, nil
}

// leave returns the change that takes a member out. What the member worked on
// can be taken by others then.
func (s *state) leave(id string, now time.Time) *protocol.TeamDelta {
	if s.members[id] == nil {
		return nil
	}
	d := s.change()
	d.Left = append(d.Left, id)
	for _, old := range s.items {
		if old.Owner == id && old.State == protocol.TeamItemDoing {
			item := *old
			item.State, item.Owner, item.Branch, item.StateAt, item.Rev = protocol.TeamItemOpen, "", "", stamp(now), d.Rev
			d.Items = append(d.Items, item)
		}
	}
	return d
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// oneLine cleans what is shown in one line: a title or a name.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return printable(r)
	}, strings.ToValidUTF8(s, ""))), " ")
}

// text cleans what can have several lines.
func text(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return printable(r)
	}, s))
}

// printable drops the characters that turn the direction of a text around, and
// the tags that are never drawn. With them a text could show something else
// than an agent gets to read.
func printable(r rune) rune {
	if r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r >= 0xe0000 && r <= 0xe007f {
		return -1
	}
	return r
}

func cleanName(name string) string { return shorten(name, maxName) }

// shorten makes one line of a text, of so many characters at most.
func shorten(s string, most int) string {
	s = oneLine(s)
	if runes := []rune(s); len(runes) > most {
		s = strings.TrimSpace(string(runes[:most]))
	}
	return s
}
