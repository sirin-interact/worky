package claude

import (
	"io/fs"
	"syscall"
	"time"
)

// madeAt returns when a file was made.
func madeAt(_ string, info fs.FileInfo) time.Time {
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return time.Unix(0, data.CreationTime.Nanoseconds())
	}
	return info.ModTime()
}
