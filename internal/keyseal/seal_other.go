//go:build !windows

package keyseal

func seal(b []byte) ([]byte, error) { return b, nil }
func open(b []byte) ([]byte, error) { return b, nil }
