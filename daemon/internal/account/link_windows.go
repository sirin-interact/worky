package account

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// link makes path a link to the directory target. It is a junction, because a
// symbolic link takes rights that users do not have by default. A junction
// cannot lead to another machine, which is when that is tried all the same.
func link(target, path string) error {
	err := junction(target, path)
	if err == nil {
		return nil
	}
	if linkErr := os.Symlink(target, path); linkErr != nil {
		return errors.Join(err, linkErr)
	}
	return nil
}

func junction(target, path string) error {
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	// The name as the system has it, and as it is shown.
	real, err := windows.UTF16FromString(`\??\` + target)
	if err != nil {
		return err
	}
	shown, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	// A REPARSE_DATA_BUFFER for a mount point. Both names end in a zero that
	// does not count for their length.
	names := append(real, shown...)
	data := binary.LittleEndian.AppendUint32(nil, windows.IO_REPARSE_TAG_MOUNT_POINT)
	for _, n := range []int{8 + 2*len(names), 0, 0, 2 * (len(real) - 1), 2 * len(real), 2 * (len(shown) - 1)} {
		data = binary.LittleEndian.AppendUint16(data, uint16(n))
	}
	for _, unit := range names {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	if len(data) > windows.MAXIMUM_REPARSE_DATA_BUFFER_SIZE {
		return errors.New("the path is too long for a link")
	}

	if err := os.Mkdir(path, 0o700); err != nil {
		return err
	}
	err = func() error {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		var n uint32
		return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &n, nil)
	}()
	if err == nil {
		// One that leads nowhere is of no use.
		_, err = os.Stat(path)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
