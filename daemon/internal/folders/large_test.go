package folders

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// BenchmarkFind goes through 200,000 folders, and says how much memory that
// takes and how long the first hit does. To make them takes some minutes, so
// WORKY_LARGE_TREE can name a folder in which they stay for the next time:
//
//	go test -v -run - -bench Find -benchtime 2x ./internal/folders
func BenchmarkFind(b *testing.B) {
	root := os.Getenv("WORKY_LARGE_TREE")
	if root == "" {
		root = b.TempDir()
	}
	root = canonical(root)
	var making sync.WaitGroup
	for i := range 40 {
		making.Go(func() {
			area := filepath.Join(root, fmt.Sprintf("area-%02d", i))
			if _, err := os.Stat(area); err == nil {
				return
			}
			for j := range 50 {
				part := filepath.Join(area, fmt.Sprintf("part-%02d", j))
				if err := os.MkdirAll(part, 0o755); err != nil {
					b.Error(err)
				}
				for k := range 100 {
					name := fmt.Sprintf("folder-%03d", k)
					if j == 25 && k == 50 {
						name = "shop-theme"
					}
					if err := os.Mkdir(filepath.Join(part, name), 0o755); err != nil {
						b.Error(err)
					}
				}
			}
		})
	}
	making.Wait()
	b.Run("as it is", func(b *testing.B) {
		for b.Loop() {
			measure(b, root, limits{})
		}
	})
	b.Run("to the end", func(b *testing.B) {
		for b.Loop() {
			measure(b, root, limits{time: 20 * time.Minute, waiting: 1_000_000})
		}
	})
}

func measure(b *testing.B, root string, limits limits) {
	runtime.GC()
	var before, now runtime.MemStats
	runtime.ReadMemStats(&before)
	most := before.HeapInuse
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			runtime.ReadMemStats(&now)
			most = max(most, now.HeapInuse)
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	f := Below(root)
	f.limits = limits
	begun, first, last, found := time.Now(), time.Duration(0), time.Duration(0), 0
	result := f.Find(context.Background(), "shop", func(folders []protocol.Folder) {
		if first == 0 {
			first = time.Since(begun)
		}
		last, found = time.Since(begun), len(folders)
	})
	all := time.Since(begun)
	close(stop)
	<-done
	if len(result.Folders) != 40 && !result.Truncated {
		b.Errorf("%d found", len(result.Folders))
	}
	b.Logf("first hit after %v, %d of them after %v, all looked at after %v (cut short: %v), at most %.1f MB more memory",
		first.Round(time.Millisecond), found, last.Round(time.Millisecond), all.Round(time.Millisecond), result.Truncated, float64(most-before.HeapInuse)/(1<<20))
}
