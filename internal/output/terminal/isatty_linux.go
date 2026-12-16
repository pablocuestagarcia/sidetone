//go:build linux

package terminal

import (
	"os"
	"syscall"
	"unsafe"
)

// IsTerminal indica si f es un terminal de verdad. Consulta la configuración de la
// terminal con ioctl(TCGETS); un fichero normal, una tubería o /dev/null devuelven falso.
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	var termios syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&termios)))
	return errno == 0
}
