package claude

import (
	"io/fs"
	"syscall"
	"time"
)

// madeAt returns when a file was made.
func madeAt(_ string, info fs.FileInfo) time.Time {
	if data, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(data.Birthtimespec.Sec, data.Birthtimespec.Nsec)
	}
	return info.ModTime()
}
