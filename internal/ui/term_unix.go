//go:build darwin || linux || freebsd || netbsd || openbsd

package ui

import (
	"os"
	"syscall"
	"unsafe"
)

// TermWidth is the width of the terminal f is, or 0 when it is not one.
func TermWidth(f *os.File) int {
	var ws struct{ Row, Col, X, Y uint16 }
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws))); errno != 0 {
		return 0
	}
	return int(ws.Col)
}

// ansiTerminal: every terminal here understands colour codes.
func ansiTerminal(map[string]string) bool { return true }
