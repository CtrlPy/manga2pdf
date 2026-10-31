//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package termimg

import "golang.org/x/sys/unix"

// rawNonBlocking puts the terminal into the one mode a probe may use: no
// echo, no line discipline, and VMIN=0 with VTIME=1 so that read(2) returns
// after at most a tenth of a second whatever happens. That is what makes the
// probe structurally unable to hang rather than merely unlikely to.
//
// The returned function restores what was there, and the caller defers it so
// that it runs on a panic as well.
func rawNonBlocking(fd int) (func(), error) {
	old, err := unix.IoctlGetTermios(fd, tcGet)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG | unix.IEXTEN
	raw.Iflag &^= unix.IXON | unix.ICRNL | unix.BRKINT | unix.INPCK | unix.ISTRIP
	raw.Cc[unix.VMIN] = 0
	raw.Cc[unix.VTIME] = 1
	if err := unix.IoctlSetTermios(fd, tcSet, &raw); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, tcSet, old) }, nil
}
