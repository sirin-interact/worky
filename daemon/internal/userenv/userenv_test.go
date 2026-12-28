package userenv

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == PrintCommand {
		if Print() != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func list(dirs ...string) string { return strings.Join(dirs, string(filepath.ListSeparator)) }

func TestChanges(t *testing.T) {
	const gone = "<unset>"
	tests := []struct {
		name                 string
		current, seen, fresh []string
		whole                bool
		want                 map[string]string
	}{
		{
			name:    "what the process was started with stays",
			current: []string{"KEY=mine", "SAME=1", "ONLY=here"},
			fresh:   []string{"KEY=user's", "SAME=1", "NEW=2"},
			want:    map[string]string{"NEW": "2"},
		},
		{
			name:    "what came from the user follows the user",
			current: []string{"KEY=old", "GONE=x", "MINE=y"},
			seen:    []string{"KEY=old", "GONE=x", "MINE=z"},
			fresh:   []string{"KEY=new"},
			want:    map[string]string{"KEY": "new", "GONE": gone},
		},
		{
			name:    "a search path of its own gets what is missing",
			current: []string{"PATH=" + list("/mine", "/bin")},
			fresh:   []string{"PATH=" + list("/bin", "/new", "/new")},
			want:    map[string]string{"PATH": list("/mine", "/bin", "/new")},
		},
		{
			name:    "a poor environment is replaced",
			current: []string{"PATH=/bin", "KEY=old", "ONLY=here"},
			fresh:   []string{"PATH=" + list("/brew/bin", "/bin"), "KEY=new"},
			whole:   true,
			want:    map[string]string{"PATH": list("/brew/bin", "/bin"), "KEY": "new"},
		},
	}
	if runtime.GOOS == "windows" {
		tests = append(tests, tests[0])
		last := &tests[len(tests)-1]
		last.name = "names differ in case, and keep the one they have"
		last.current = []string{"Path=" + list(`C:\Mine`, `C:\Bin`), "key=mine"}
		last.fresh = []string{"PATH=" + list(`c:\bin`, `C:\New`), "KEY=user's", "http_proxy=x"}
		last.want = map[string]string{"Path": list(`C:\Mine`, `C:\Bin`, `C:\New`), "http_proxy": "x"}
	}
	for _, tt := range tests {
		got := make(map[string]string)
		set, unset := changes(parse(tt.current), parse(tt.seen), parse(tt.fresh), tt.whole)
		for _, v := range set {
			got[v.name] = v.value
		}
		for _, name := range unset {
			got[name] = gone
		}
		if !maps.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestKeeper(t *testing.T) {
	const name = "WORKY_USERENV_TEST"
	t.Setenv(name, "")
	os.Unsetenv(name)
	value, stale := "one", true
	k := &Keeper{
		read:  func() (vars, error) { return parse([]string{name + "=" + value}), nil },
		stale: func() bool { return stale },
	}
	expect := func(what, want string) {
		t.Helper()
		if got := os.Getenv(name); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	k.Touch()
	expect("after the first reading", "one")
	value, stale = "two", false
	k.Touch()
	expect("while nothing is known to have changed", "one")
	k.Update()
	expect("after an update", "two")
}

func TestKeeperAddsDirectories(t *testing.T) {
	t.Setenv("PATH", list("/mine", "/bin"))
	fresh := []string{"PATH=" + list("/bin", "/user")}
	k := &Keeper{
		read: func() (vars, error) {
			if fresh == nil {
				return nil, nil // it has the right environment
			}
			return parse(fresh), nil
		},
		stale: func() bool { return true },
		extra: []string{"/agents", "/bin"},
	}
	for _, want := range []string{list("/mine", "/bin", "/user", "/agents"), list("/mine", "/bin", "/user", "/agents")} {
		k.Touch()
		if got := os.Getenv("PATH"); got != want {
			t.Errorf("PATH is %q, want %q", got, want)
		}
	}
	t.Setenv("PATH", "/bin")
	fresh, k.seen = nil, nil
	k.Update()
	if got, want := os.Getenv("PATH"), list("/bin", "/agents"); got != want {
		t.Errorf("from a terminal, PATH is %q, want %q", got, want)
	}
}

// New has to work where the tests run, whatever that gives.
func TestNew(t *testing.T) {
	path := os.Getenv("PATH")
	t.Setenv("PATH", path)
	k := New()
	k.Update()
	k.Touch()
	if os.Getenv("PATH") == "" {
		t.Error("the search path is gone")
	}
}
