//go:build !windows && !darwin && !linux

package claude

import (
	"io/fs"
	"time"
)

// madeAt returns when a file was written last, for want of better. Then the
// output of a command is found only while it has put out nothing.
func madeAt(_ string, info fs.FileInfo) time.Time { return info.ModTime() }
