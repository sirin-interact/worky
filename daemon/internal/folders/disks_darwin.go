package folders

import "golang.org/x/sys/unix"

func readDisks() disks {
	mounts := make(disks)
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return mounts
	}
	// One can come in between.
	list := make([]unix.Statfs_t, n+8)
	if n, err = unix.Getfsstat(list, unix.MNT_NOWAIT); err != nil {
		return mounts
	}
	for _, mount := range list[:n] {
		mounts[unix.ByteSliceToString(mount.Mntonname[:])] = mount.Flags&unix.MNT_LOCAL != 0
	}
	return mounts
}
