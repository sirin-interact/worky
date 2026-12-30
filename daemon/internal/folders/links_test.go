package folders

import "os/exec"

// junction makes a link the way Windows lets everyone do it.
func junction(target, path string) ([]byte, error) {
	return exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput()
}
