//go:build linux

package termimg

import "golang.org/x/sys/unix"

// The ioctls that read and write a termios differ by name between Linux and
// the BSDs, and the product ships for both.
const (
	tcGet = unix.TCGETS
	tcSet = unix.TCSETS
)
