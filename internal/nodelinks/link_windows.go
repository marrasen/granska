package nodelinks

import (
	"encoding/binary"
	"os"

	"golang.org/x/sys/windows"
)

// link makes a junction, since Windows lets only administrators and developers make a symbolic link.
func link(at, to string) error {
	if err := os.Mkdir(at, 0o755); err != nil {
		return err
	}
	if err := junction(at, to); err != nil {
		_ = os.Remove(at)
		return &os.LinkError{Op: "junction", Old: to, New: at, Err: err}
	}
	return nil
}

func junction(at, to string) error {
	name, err := windows.UTF16PtrFromString(at)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	real, err := windows.UTF16FromString(`\??\` + to) // both end with a zero
	if err != nil {
		return err
	}
	shown, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	// A REPARSE_DATA_BUFFER for a mount point: a head of 8 bytes, where the two names lie and how long they are, and the names.
	le := binary.LittleEndian
	b := le.AppendUint32(nil, windows.IO_REPARSE_TAG_MOUNT_POINT)
	b = le.AppendUint16(b, uint16(8+2*len(real)+2*len(shown)))
	b = le.AppendUint16(b, 0)
	for _, n := range []int{0, 2 * (len(real) - 1), 2 * len(real), 2 * (len(shown) - 1)} {
		b = le.AppendUint16(b, uint16(n))
	}
	for _, u := range append(real, shown...) {
		b = le.AppendUint16(b, u)
	}
	var got uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &b[0], uint32(len(b)), nil, 0, &got, nil)
}
