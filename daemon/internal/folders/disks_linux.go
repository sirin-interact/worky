package folders

import (
	"os"
	"strconv"
	"strings"
)

// The file systems of disks. One that is not among them is not gone into: it may
// be on the network, or not on a disk at all.
var onDisk = set("ext2", "ext3", "ext4", "xfs", "btrfs", "zfs", "f2fs", "jfs", "reiserfs", "bcachefs", "ntfs", "ntfs3", "fuseblk", "vfat", "exfat",
	"hfsplus", "apfs", "overlay", "tmpfs")

func readDisks() disks {
	note, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return disks{}
	}
	return parseMounts(string(note))
}

// parseMounts reads lines such as
// 36 35 98:0 / /mnt rw,noatime master:1 - ext3 /dev/root rw
func parseMounts(note string) disks {
	mounts := make(disks)
	for line := range strings.Lines(note) {
		head, tail, ok := strings.Cut(line, " - ")
		fields, kind := strings.Fields(head), strings.Fields(tail)
		if !ok || len(fields) < 5 || len(kind) == 0 {
			continue
		}
		// The last one on a place covers those before it.
		mounts[unescape(fields[4])] = onDisk[kind[0]]
	}
	return mounts
}

// unescape reads \040 and the like, which stand for blanks in a path.
func unescape(path string) string {
	var out strings.Builder
	for i := 0; i < len(path); i++ {
		if path[i] == '\\' && i+3 < len(path) {
			if code, err := strconv.ParseUint(path[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(code))
				i += 3
				continue
			}
		}
		out.WriteByte(path[i])
	}
	return out.String()
}
