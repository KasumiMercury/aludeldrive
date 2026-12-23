//go:build unix

package admin

import "syscall"

func restrictUmask() func() {
	old := syscall.Umask(0o177)

	return func() { syscall.Umask(old) }
}
