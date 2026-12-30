package folders

import (
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// disks has the letters of the drives that are in this machine.
type disks map[byte]bool

func readDisks() disks {
	here := make(disks)
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return here
	}
	for i := range byte(26) {
		if letter := 'A' + i; mask&(1<<i) != 0 && inside(letter) {
			here[letter] = true
		}
	}
	return here
}

// inside asks Windows what a letter stands for, which it knows without going
// there.
func inside(letter byte) bool {
	root, err := windows.UTF16PtrFromString(string(rune(letter)) + `:\`)
	if err != nil {
		return false
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		return false
	}
	// A letter can also be another name for a folder, which can be anywhere.
	name, err := windows.UTF16PtrFromString(string(rune(letter)) + ":")
	if err != nil {
		return false
	}
	var target [1024]uint16
	n, err := windows.QueryDosDevice(name, &target[0], uint32(len(target)))
	return err == nil && strings.HasPrefix(windows.UTF16ToString(target[:n]), `\Device\`) && !strings.Contains(windows.UTF16ToString(target[:n]), "Redirector")
}

// has reports whether a path is on this machine, by its text alone.
func (d disks) has(path string) bool {
	volume := filepath.VolumeName(path)
	return len(volume) == 2 && volume[1] == ':' && d[volume[0]&^0x20]
}

// away tells the folders in which something else is mounted. On Windows those
// are links.
func (disks) away(string) bool { return false }

func (d disks) roots() []string {
	var roots []string
	for letter := byte('A'); letter <= 'Z'; letter++ {
		if d[letter] {
			roots = append(roots, string(rune(letter))+`:\`)
		}
	}
	return roots
}

// shut tells the folders that Windows hides, and those whose contents are still
// with a cloud service and would be fetched.
func shut(dir string, entry fs.DirEntry) bool {
	info, err := entry.Info()
	if err != nil {
		return true
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || data.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_OFFLINE|windows.FILE_ATTRIBUTE_RECALL_ON_OPEN) != 0 {
		return true
	}
	return entry.Type()&fs.ModeIrregular != 0 && !cloud(filepath.Join(dir, entry.Name()))
}

// cloud tells the folders of a cloud service that are here from others that
// something stands behind.
func cloud(path string) bool {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var found windows.Win32finddata
	handle, err := windows.FindFirstFile(name, &found)
	if err != nil {
		return false
	}
	windows.FindClose(handle)
	return found.Reserved0&^0xf000 == 0x9000001a // IO_REPARSE_TAG_CLOUD and its kin
}

// plain takes away what lets a path be longer than Windows used to allow.
func plain(path string) string { return strings.TrimPrefix(path, `\\?\`) }
