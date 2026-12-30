package folders

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// fold makes names alike that a user would call the same. Case does not count,
// and neither does whether a Korean syllable is one character or is put together
// from its letters, as macOS has it in the names of files.
func fold(name string) string {
	name = strings.ToLower(name)
	if !strings.ContainsFunc(name, func(r rune) bool { return r >= 0x1100 && r <= 0x11ff }) {
		return name
	}
	const (
		leads, vowels, tails    = 19, 21, 28
		lead, vowel, tail, hang = 0x1100, 0x1161, 0x11a7, 0xac00
	)
	var out []rune
	for _, r := range name {
		if last := len(out) - 1; last >= 0 {
			before := out[last]
			if before >= lead && before < lead+leads && r >= vowel && r < vowel+vowels {
				out[last] = hang + ((before-lead)*vowels+(r-vowel))*tails
				continue
			}
			if before >= hang && before < hang+leads*vowels*tails && (before-hang)%tails == 0 && r > tail && r < tail+tails {
				out[last] = before + (r - tail)
				continue
			}
		}
		out = append(out, r)
	}
	return string(out)
}

// match reports how well a name has the words in it. The least is the best.
func match(name string, words []string) (score int, ok bool) {
	for _, word := range words {
		at := strings.Index(name, word)
		if at < 0 {
			return 0, false
		}
		switch {
		case name == word:
		case at == 0:
			score++
		case strings.ContainsRune("-_. ", rune(name[at-1])):
			score += 2
		default:
			score += 3
		}
	}
	return score, true
}

type hit struct {
	folder protocol.Folder
	score  int
	depth  int
}

// better orders hits: by how well the name fits, repositories first, and then
// the ones that are easier to get to.
func better(a, b hit) int {
	repo := func(h hit) int {
		if h.folder.Repo {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.score, b.score), cmp.Compare(repo(a), repo(b)), cmp.Compare(a.depth, b.depth),
		cmp.Compare(len(a.folder.Path), len(b.folder.Path)), strings.Compare(a.folder.Path, b.folder.Path))
}

// best keeps the best hits, in order.
type best struct {
	mu      sync.Mutex
	max     int
	hits    []hit
	over    bool
	changed bool
}

// wants reports whether a folder would be among the best, whatever Git says of
// it. That is asked only then.
func (b *best) wants(score, depth int, path string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.hits) < b.max {
		return true
	}
	b.over = true
	return better(hit{folder: protocol.Folder{Path: path, Repo: true}, score: score, depth: depth}, b.hits[len(b.hits)-1]) < 0
}

func (b *best) add(h hit) {
	b.mu.Lock()
	defer b.mu.Unlock()
	at, _ := slices.BinarySearchFunc(b.hits, h, better)
	if at >= b.max {
		return
	}
	b.hits = slices.Insert(b.hits, at, h)
	if len(b.hits) > b.max {
		b.hits, b.over = b.hits[:b.max], true
	}
	b.changed = true
}

func (b *best) list() []protocol.Folder {
	out := make([]protocol.Folder, len(b.hits))
	for i, h := range b.hits {
		out[i] = h.folder
	}
	return out
}

// news returns the best hits, or nil when they are the same as the last time.
func (b *best) news() []protocol.Folder {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.changed {
		return nil
	}
	b.changed = false
	return b.list()
}

func (b *best) result(cut bool) protocol.FolderListResult {
	b.mu.Lock()
	defer b.mu.Unlock()
	return protocol.FolderListResult{Folders: b.list(), Truncated: cut || b.over}
}
