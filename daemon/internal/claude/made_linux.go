package claude

import (
	"io/fs"
	"time"

	"golang.org/x/sys/unix"
)

// madeAt returns when a file was made, or was written last where the file
// system does not say. Then the output of a command is found only while it has
// put out nothing.
func madeAt(path string, info fs.FileInfo) time.Time {
	var data unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_BTIME, &data) == nil && data.Mask&unix.STATX_BTIME != 0 {
		return time.Unix(data.Btime.Sec, int64(data.Btime.Nsec))
	}
	return info.ModTime()
}
