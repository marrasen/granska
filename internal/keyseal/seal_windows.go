package keyseal

import (
	"errors"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

func seal(b []byte) ([]byte, error) {
	return dpapi(b, func(in, out *windows.DataBlob) error {
		return windows.CryptProtectData(in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, out)
	})
}

func open(b []byte) ([]byte, error) {
	return dpapi(b, func(in, out *windows.DataBlob) error {
		return windows.CryptUnprotectData(in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, out)
	})
}

// dpapi runs one of Windows' two calls to seal and open for the user signed in.
func dpapi(b []byte, call func(in, out *windows.DataBlob) error) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("nothing to seal or open")
	}
	var out windows.DataBlob
	if err := call(&windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, &out); err != nil {
		return nil, err
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))) }()
	return slices.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
