//go:build !linux

package terminal

import "os"

// IsTerminal indica si f es un terminal de verdad. En plataformas sin la llamada ioctl
// concreta de Linux se aproxima por el tipo de fichero.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
