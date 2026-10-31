//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package termimg

import "golang.org/x/sys/unix"

const (
	tcGet = unix.TIOCGETA
	tcSet = unix.TIOCSETA
)
