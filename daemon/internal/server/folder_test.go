package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/folders"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
	"github.com/sirin-interact/worky/daemon/internal/termlog"
)

// finderDaemon looks for folders in its work directory only.
func finderDaemon(t *testing.T) *testDaemon {
	options := testOptions(t, termlog.Options{})
	work := t.TempDir()
	options.Folders = func() *folders.Finder { return folders.Below(work) }
	return serveTestDaemon(t, work, options)
}

func paths(list protocol.FolderListResult) (out []string) {
	for _, folder := range list.Folders {
		out = append(out, filepath.Base(folder.Path))
	}
	return out
}

func TestFoldersToAdd(t *testing.T) {
	d := finderDaemon(t)
	c := connect(t, d)
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	t.Setenv("CODEX_HOME", home)
	added, other, mine := newRepo(t, d, "added"), newRepo(t, d, "other"), newRepo(t, d, "mine")
	c.mustCall(protocol.MethodProjectAdd, protocol.ProjectAddParams{Path: added}, nil)
	inside := filepath.Join(other, "docs")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	noted, _ := json.Marshal(map[string]any{"projects": map[string]any{added: 1, inside: 1, filepath.Join(other, "gone"): 1}})
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), noted, 0o600); err != nil {
		t.Fatal(err)
	}
	var list protocol.FolderListResult
	c.mustCall(protocol.MethodFolderRecent, protocol.FolderRecentParams{Also: []string{mine, added}}, &list)
	got := paths(list)
	slices.Sort(got)
	if !slices.Equal(got, []string{"mine", "other"}) {
		t.Errorf("worked in: %q", got)
	}
	if perr := c.call(protocol.MethodFolderRecent, protocol.FolderRecentParams{Also: make([]string, 65)}, nil); perr == nil {
		t.Error("any number of folders is taken")
	}
	c.mustCall(protocol.MethodFolderFind, protocol.FolderFindParams{Find: 7, Query: "OTH"}, &list)
	if got := paths(list); !slices.Equal(got, []string{"other"}) || !list.Folders[0].Repo || list.Folders[0].Branch != "main" || list.Truncated {
		t.Errorf("found: %+v", list)
	}
	c.mustCall(protocol.MethodFolderScan, protocol.FolderScanParams{Path: filepath.Dir(added)}, &list)
	if got := paths(list); !slices.Equal(got, []string{"added", "mine", "other"}) {
		t.Errorf("scanned: %q", got)
	}
	if perr := c.call(protocol.MethodFolderScan, protocol.FolderScanParams{Path: "added"}, nil); perr == nil {
		t.Error("a path that is not absolute is taken")
	}
	c.mustCall(protocol.MethodFolderStop, nil, nil)
}

// A client has one search at a time. The next one ends it, and so does stopping.
func TestOneSearchAtATime(t *testing.T) {
	d := finderDaemon(t)
	for i := range 60 {
		for j := range 20 {
			if err := os.MkdirAll(filepath.Join(d.workDir, string(rune('a'+i%26))+string(rune('a'+i/26)), string(rune('a'+j)), "shop-theme"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	c := connect(t, d)
	var done sync.WaitGroup
	for i := range 20 {
		done.Go(func() {
			if perr := c.call(protocol.MethodFolderFind, protocol.FolderFindParams{Find: uint32(i), Query: "shop"}, nil); perr != nil {
				t.Error(perr)
			}
		})
	}
	begun := time.Now()
	done.Wait()
	c.mustCall(protocol.MethodFolderStop, nil, nil)
	if spent := time.Since(begun); spent > 8*time.Second {
		t.Errorf("they took %v, as if none had ended another", spent)
	}
	var list protocol.FolderListResult
	c.mustCall(protocol.MethodFolderFind, protocol.FolderFindParams{Find: 99, Query: "shop"}, &list)
	if len(list.Folders) != 60 {
		t.Errorf("%d found after all that", len(list.Folders))
	}
	// Every event is for a search of this client's, and has something in it.
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, event := range c.events {
		var found protocol.FolderFound
		if event.Event == protocol.EventFolderFound && (json.Unmarshal(event.Data, &found) != nil || len(found.Folders) == 0) {
			t.Errorf("%s", event.Data)
		}
	}
}
