package agentview

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir()) // which is behind a link itself on a Mac
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(root, "real"), filepath.Join(root, "link")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	folders := map[string]Folder{"real": InFolder(real), "gone": InFolder(filepath.Join(root, "gone"))}
	if err := os.Symlink(real, link); err == nil {
		folders["link"] = InFolder(link)
	} else {
		t.Log("no links here:", err) // Windows allows them to few
	}
	for _, c := range []struct{ in, path, want string }{
		{"real", filepath.Join(real, "src", "a.go"), "src/a.go"},
		{"real", filepath.Join(root, "realm", "a.go"), filepath.ToSlash(filepath.Join(root, "realm", "a.go"))},
		{"real", "src/a.go", "src/a.go"},
		{"real", "", ""},
		{"gone", filepath.Join(root, "gone", "a.go"), "a.go"},
		{"link", filepath.Join(link, "src", "a.go"), "src/a.go"},
		{"link", filepath.Join(real, "src", "a.go"), "src/a.go"},
		{"link", filepath.Join(root, "a.go"), filepath.ToSlash(filepath.Join(root, "a.go"))},
	} {
		if f, ok := folders[c.in]; ok && f.Short(c.path) != c.want {
			t.Errorf("%s in %s is %s, not %s", c.path, c.in, f.Short(c.path), c.want)
		}
	}
	if got := Folder(nil).Short("a/b"); got != "a/b" {
		t.Errorf("without a folder it is %s", got)
	}
}
