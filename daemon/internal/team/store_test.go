package team

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

var testNow = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

func testStore(t *testing.T, durable bool) *store {
	t.Helper()
	s := blank()
	s.apply(&protocol.TeamDelta{Epoch: s.epoch, Rev: 1, Members: []protocol.TeamMember{{ID: "ann", Name: "Ann", Host: true, Rev: 1}, {ID: "bob", Name: "Bob", Rev: 1}}})
	st, err := createStore(t.TempDir(), s, durable)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.close)
	return st
}

func command(kind protocol.TeamCommandKind, id, item string) protocol.TeamCommand {
	return protocol.TeamCommand{ID: id, Kind: kind, ItemID: item, Title: "Title of " + id, Text: "Text of " + id}
}

func (s *store) must(t *testing.T, by string, c protocol.TeamCommand) {
	t.Helper()
	d, perr := s.plan(c, by, testNow)
	if perr != nil {
		t.Fatalf("%s: %v", c.Kind, perr)
	}
	if d == nil {
		return
	}
	if err := s.commit(d); err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, got, want *state, what string) {
	t.Helper()
	if !reflect.DeepEqual(got.items, want.items) || !reflect.DeepEqual(got.members, want.members) || got.rev != want.rev || got.size != want.size {
		t.Fatalf("%s: rev %d with %d items (%d bytes), want rev %d with %d items (%d bytes)",
			what, got.rev, len(got.items), got.size, want.rev, len(want.items), want.size)
	}
}

func copyDir(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	return to
}

func reopen(t *testing.T, dir string) *store {
	t.Helper()
	s, err := openStore(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}

// A machine that loses power leaves any part of the last line. What came
// before it is there, whole.
func TestJournalCutAnywhere(t *testing.T) {
	t.Parallel()
	st := testStore(t, true)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	st.must(t, "bob", command(protocol.TeamClaim, "claim-01", "item-one"))
	before, revBefore, epoch := st.written, st.rev, st.epoch
	st.must(t, "bob", command(protocol.TeamNoteAdd, "note-001", "item-one"))
	journal, err := os.ReadFile(filepath.Join(st.dir, journalName))
	if err != nil {
		t.Fatal(err)
	}
	dir := copyDir(t, st.dir)
	snap, _ := os.ReadFile(filepath.Join(dir, snapshotName))
	// No part of a line passes for a whole one, wherever it ends.
	end := int64(len(journal))
	for cut := before; cut < end; cut++ {
		if unline(journal[before:cut], new(protocol.TeamDelta)) {
			t.Fatalf("a line cut at %d is taken", cut)
		}
	}
	for _, cut := range []int64{before, before + 1, before + 9, (before + end) / 2, end - 1, end} {
		if err := errors.Join(os.WriteFile(filepath.Join(dir, snapshotName), snap, 0o600), os.WriteFile(filepath.Join(dir, journalName), journal[:cut], 0o600)); err != nil {
			t.Fatal(err)
		}
		got, err := openStore(dir, false)
		if err != nil {
			t.Fatalf("cut at %d: %v", cut, err)
		}
		want := revBefore
		if cut == end {
			want = st.rev
		}
		if got.rev != want || got.items["item-one"].Owner != "bob" {
			t.Fatalf("cut at %d: rev %d, want %d", cut, got.rev, want)
		}
		// Only when something is missing do the copies start over.
		if clean := cut == before || cut == end; clean != (got.epoch == epoch) {
			t.Fatalf("cut at %d: epoch kept: %v", cut, got.epoch == epoch)
		}
		got.must(t, "ann", command(protocol.TeamAdd, "item-two", ""))
		got.close()
		again, err := openStore(dir, false)
		if err != nil || again.items["item-two"] == nil {
			t.Fatalf("cut at %d: what came after it is lost: %v", cut, err)
		}
		again.close()
	}
}

// Power can go before the first line of a journal that was just emptied is on
// the disk. What is agreed to after that must not be taken for older.
func TestJournalThatIsEmpty(t *testing.T) {
	t.Parallel()
	st := testStore(t, true)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	if err := st.compact(); err != nil {
		t.Fatal(err)
	}
	dir := copyDir(t, st.dir)
	if err := os.Truncate(filepath.Join(dir, journalName), 0); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		s, err := openStore(dir, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.items) != i+1 || s.epoch != st.epoch {
			t.Fatalf("%d items after %d starts, epoch kept: %v", len(s.items), i, s.epoch == st.epoch)
		}
		s.must(t, "ann", command(protocol.TeamAdd, fmt.Sprintf("later-%03d", i), ""))
		s.close()
	}
}

// A host is trusted with the list, and not with the disk and memory here.
func TestWhatAHostMaySend(t *testing.T) {
	t.Parallel()
	st := testStore(t, false)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	item := func(id string, change func(*protocol.TeamItem)) *protocol.TeamDelta {
		d := st.change()
		i := protocol.TeamItem{ID: id, Title: "T", State: protocol.TeamItemOpen, Rev: d.Rev}
		if change != nil {
			change(&i)
		}
		d.Items = append(d.Items, i)
		return d
	}
	many := st.change()
	for i := range 2*(maxLive+maxDone) + 1 {
		many.Items = append(many.Items, protocol.TeamItem{ID: fmt.Sprintf("item-%06d", i), Title: "T"})
	}
	gone := st.change()
	gone.Removed = []string{strings.Repeat("x", 1<<20)}
	left := st.change()
	left.Left = make([]string, 4*maxTombs+1)
	for i := range left.Left {
		left.Left[i] = fmt.Sprint("m", i)
	}
	for what, d := range map[string]*protocol.TeamDelta{
		"a long text":     item("item-two", func(i *protocol.TeamItem) { i.Body = strings.Repeat("x", maxBody+1) }),
		"a long id":       item(strings.Repeat("x", 65), nil),
		"many notes":      item("item-two", func(i *protocol.TeamItem) { i.Notes = make([]protocol.TeamNote, maxNotes+1) }),
		"many items":      many,
		"a long removal":  gone,
		"many that leave": left,
	} {
		if err := st.admit(d); err == nil {
			t.Errorf("%s is taken", what)
		}
	}
	d := item("item-two", func(i *protocol.TeamItem) { i.Title = "a\u202eb\U000e0041\n c" })
	if err := st.admit(d); err != nil || d.Items[0].Title != "ab c" || d.Items[0].Notes == nil {
		t.Errorf("%+v, %v", d.Items[0], err)
	}
	full := testStore(t, false)
	for i := 0; ; i++ {
		c := command(protocol.TeamAdd, fmt.Sprintf("item-%06d", i), "")
		c.Body = strings.Repeat("x", maxBody)
		d, perr := full.plan(c, "ann", testNow)
		if perr != nil {
			break
		}
		if err := full.commit(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.admit(full.since(0, 0)); err != nil {
		t.Errorf("a full list: %v", err)
	}
}

func TestJournalWithABadLineInTheMiddle(t *testing.T) {
	t.Parallel()
	st := testStore(t, true)
	for i := range 5 {
		st.must(t, "ann", command(protocol.TeamAdd, fmt.Sprintf("item-%04d", i), ""))
	}
	path := filepath.Join(st.dir, journalName)
	data, _ := os.ReadFile(path)
	lines := strings.SplitAfter(string(data), "\n")
	lines[2] = "x" + lines[2][1:]
	dir := copyDir(t, st.dir)
	if err := os.WriteFile(filepath.Join(dir, journalName), []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	got := reopen(t, dir)
	if len(got.items) != 4 || got.epoch == st.epoch || got.rev != st.rev {
		t.Fatalf("%d items, rev %d, new epoch %v", len(got.items), got.rev, got.epoch != st.epoch)
	}
}

// The machine goes down after the snapshot and before the journal is emptied.
func TestJournalOlderThanTheSnapshot(t *testing.T) {
	t.Parallel()
	st := testStore(t, true)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	st.must(t, "ann", command(protocol.TeamRemove, "remove-1", "item-one"))
	old, _ := os.ReadFile(filepath.Join(st.dir, journalName))
	if err := st.compact(); err != nil {
		t.Fatal(err)
	}
	dir := copyDir(t, st.dir)
	if err := os.WriteFile(filepath.Join(dir, journalName), old, 0o600); err != nil {
		t.Fatal(err)
	}
	got := reopen(t, dir)
	same(t, got.state, st.state, "after the crash")
	if got.epoch != st.epoch {
		t.Error("the copies have to start over for nothing")
	}
}

func TestDamagedSnapshotIsNotAnEmptyList(t *testing.T) {
	t.Parallel()
	st := testStore(t, true)
	dir := copyDir(t, st.dir)
	for _, bad := range []string{"", "{}", `{"epoch":1,"items":[`} {
		if err := os.WriteFile(filepath.Join(dir, snapshotName), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := openStore(dir, true); !errors.Is(err, errDamaged) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// Whatever happens to a list, a copy that gets its deltas is the same, and so
// is what comes back from the disk. The files do not grow.
func TestCopiesAndDisk(t *testing.T) {
	t.Parallel()
	st := testStore(t, false)
	replica := newState()
	random := rand.New(rand.NewPCG(1, 2))
	kinds := []protocol.TeamCommandKind{
		protocol.TeamAdd, protocol.TeamAdd, protocol.TeamAdd, protocol.TeamClaim, protocol.TeamDone, protocol.TeamDone, protocol.TeamReopen,
		protocol.TeamNoteAdd, protocol.TeamNoteAdd, protocol.TeamRelease, protocol.TeamRemove, protocol.TeamEdit,
	}
	var ids []string
	changes, largest := 0, int64(0)
	for i := range 6000 {
		c := command(kinds[random.IntN(len(kinds))], fmt.Sprintf("c-%06d", i), "none-000")
		if len(ids) > 0 {
			c.ItemID = ids[max(0, len(ids)-1-random.IntN(400))]
		}
		if item := st.items[c.ItemID]; item != nil {
			c.Expect = item.TextRev
		}
		if c.Kind == protocol.TeamAdd {
			c.Body = strings.Repeat("가", random.IntN(200))
			ids = append(ids, c.ID)
		}
		d, _ := st.plan(c, []string{"ann", "bob"}[random.IntN(2)], testNow.Add(time.Duration(i)*time.Second))
		if d == nil {
			continue
		}
		if err := st.commit(d); err != nil {
			t.Fatal(err)
		}
		changes++
		if random.IntN(40) == 0 { // the copy was away for a while
			replica.apply(st.since(replica.epoch, replica.rev))
			same(t, replica, st.state, fmt.Sprint("the copy after ", i))
		}
		if i%50 == 0 {
			largest = max(largest, diskUse(t, st.dir))
		}
	}
	if changes < 2000 {
		t.Fatalf("only %d changes", changes)
	}
	if len(st.done()) > maxDone || len(st.tombs) > maxTombs || st.size > maxSize {
		t.Errorf("%d done, %d removed, %d bytes", len(st.done()), len(st.tombs), st.size)
	}
	t.Logf("%d changes, %d items, %d bytes, at most %d on disk", changes, len(st.items), st.size, largest)
	if limit := int64(2*st.size + 2*maxJournal); largest > limit {
		t.Errorf("%d bytes on disk, want at most %d", largest, limit)
	}
	same(t, reopen(t, copyDir(t, st.dir)).state, st.state, "from disk")
}

func diskUse(t *testing.T, dir string) (total int64) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

func TestCommandsTwice(t *testing.T) {
	t.Parallel()
	st := testStore(t, false)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	for _, c := range []protocol.TeamCommand{
		command(protocol.TeamAdd, "item-one", ""), command(protocol.TeamClaim, "claim-01", "item-one"),
		command(protocol.TeamNoteAdd, "note-001", "item-one"), command(protocol.TeamDone, "done-001", "item-one"),
		command(protocol.TeamReopen, "reopen-1", "item-one"), command(protocol.TeamRemove, "remove-1", "item-one"),
	} {
		st.must(t, "bob", c)
		if d, perr := st.plan(c, "bob", testNow); d != nil || perr != nil {
			t.Errorf("%s a second time: %v, %v", c.Kind, d, perr)
		}
	}
	// An addition that comes again after the item is gone does not bring it back.
	if d, perr := st.plan(command(protocol.TeamAdd, "item-one", ""), "ann", testNow); d != nil || perr != nil {
		t.Errorf("adding what was removed: %v, %v", d, perr)
	}
}

func TestOneOwner(t *testing.T) {
	t.Parallel()
	st := testStore(t, false)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	st.must(t, "ann", command(protocol.TeamClaim, "claim-01", "item-one"))
	for _, kind := range []protocol.TeamCommandKind{protocol.TeamClaim, protocol.TeamDone, protocol.TeamRemove} {
		if _, perr := st.plan(command(kind, "other-01", "item-one"), "bob", testNow); perr == nil || perr.Code != protocol.ErrConflict || !strings.Contains(perr.Message, "Ann") {
			t.Errorf("%s by another: %v", kind, perr)
		}
	}
	take := command(protocol.TeamClaim, "claim-02", "item-one")
	take.Force = true
	st.must(t, "bob", take)
	if st.items["item-one"].Owner != "bob" {
		t.Error("it was not taken over")
	}
	if err := st.commit(st.leave("bob", testNow)); err != nil {
		t.Fatal(err)
	}
	if item := st.items["item-one"]; item.State != protocol.TeamItemOpen || item.Owner != "" {
		t.Errorf("after the owner left: %+v", item)
	}
	edit := command(protocol.TeamEdit, "edit-001", "item-one")
	if _, perr := st.plan(edit, "ann", testNow); perr == nil || perr.Code != protocol.ErrConflict {
		t.Errorf("an edit of an older text: %v", perr)
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	st := testStore(t, false)
	fill := func(prefix string, size int) *protocol.Error {
		for i := range maxLive + 1 {
			c := command(protocol.TeamAdd, fmt.Sprintf("%s-%06d", prefix, i), "")
			c.Body = strings.Repeat("x", size)
			d, perr := st.plan(c, "ann", testNow)
			if perr != nil {
				return perr
			}
			if err := st.commit(d); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	if perr := fill("large", maxBody); perr == nil || perr.Code != protocol.ErrLimit || st.size > maxSize {
		t.Errorf("large items: %v at %d bytes", perr, st.size)
	}
	if whole := len(encode(frame{Delta: st.since(0, 0)})); whole > maxFrame {
		t.Errorf("a full list has %d bytes and does not fit into a frame", whole)
	}
	for id := range st.items {
		st.must(t, "ann", command(protocol.TeamDone, "finish-1", id))
	}
	// Finished items make way.
	if perr := fill("small", 10); perr == nil || perr.Code != protocol.ErrLimit || len(st.items)-len(st.done()) != maxLive {
		t.Errorf("small items: %v at %d", perr, len(st.items))
	}
	d := st.change()
	closed := *st.items["small-000000"]
	closed.State, closed.Rev = protocol.TeamItemDone, d.Rev
	d.Items = append(d.Items, closed)
	if err := st.commit(d); err != nil {
		t.Fatal(err)
	}
	st.must(t, "ann", command(protocol.TeamAdd, "the-last", ""))
	if _, perr := st.plan(command(protocol.TeamReopen, "reopen-1", closed.ID), "ann", testNow); perr == nil || perr.Code != protocol.ErrLimit {
		t.Errorf("one item more by opening it again: %v", perr)
	}
	long := command(protocol.TeamAdd, "long-title", "")
	long.Title = strings.Repeat("가", maxTitle+1)
	if _, perr := st.plan(long, "ann", testNow); perr == nil || perr.Code != protocol.ErrLimit {
		t.Errorf("a long title: %v", perr)
	}
	tricky := command(protocol.TeamAdd, "tricky-1", "")
	tricky.Title = "a\x1b[31m\u202eb\n c"
	if perr := check(&tricky); perr != nil || tricky.Title != "a [31mb c" {
		t.Errorf("%q, %v", tricky.Title, perr)
	}
}

// A disk that takes no more: the change is refused, and nothing else is lost.
func TestDiskFull(t *testing.T) {
	t.Parallel()
	st := testStore(t, true)
	st.must(t, "ann", command(protocol.TeamAdd, "item-one", ""))
	rev := st.rev
	good := st.journal
	readOnly, err := os.Open(good.Name())
	if err != nil {
		t.Fatal(err)
	}
	st.journal = readOnly
	d, _ := st.plan(command(protocol.TeamAdd, "item-two", ""), "ann", testNow)
	if err := st.commit(d); err == nil || st.rev != rev || st.items["item-two"] != nil {
		t.Fatalf("a change that was not written counts: %v", err)
	}
	readOnly.Close()
	st.journal = good
	st.must(t, "ann", command(protocol.TeamAdd, "item-two", ""))
	same(t, reopen(t, copyDir(t, st.dir)).state, st.state, "from disk")
}

func FuzzUnline(f *testing.F) {
	f.Add(string(line(header{Gen: 1})))
	f.Add("00000000 {}\n")
	f.Fuzz(func(t *testing.T, raw string) {
		var d protocol.TeamDelta
		if unline([]byte(raw), &d) {
			newState().apply(&d)
		}
	})
}
