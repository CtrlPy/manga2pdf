// Package termprobe detects terminal inline-image capabilities without ever
// blocking the application.
//
// Design rules (these are the whole point of the package):
//
//  1. Never issue a blocking read on the tty. We put the tty into raw mode with
//     VMIN=0 VTIME=1, so read(2) returns after at most 100ms with whatever has
//     arrived. We then poll in a loop until a global deadline. There is no
//     goroutine that can be left wedged in read(2), because read(2) itself
//     cannot block for more than 100ms.
//
//  2. Always terminate the query batch with a primary device-attributes request
//     (DA1, "ESC [ c"). Essentially every terminal ever made answers DA1. Its
//     reply is therefore a sentinel: once we see it, every earlier query that
//     was going to be answered has already been answered, and we can stop
//     waiting immediately instead of burning the full timeout.
//
//  3. Degrade, never fail. Any error -- no tty, ioctl refused, timeout,
//     garbage reply -- yields Caps{Best: Halfblocks}. The caller gets a usable
//     renderer in every case.
//
//  4. Restore the termios on every path, including panic.
package termprobe

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Protocol is an inline-image transport, ordered worst to best so that
// `>` means "higher fidelity".
type Protocol int

const (
	// Halfblocks is the universal fallback: ordinary UTF-8 text plus SGR
	// truecolor. It works in literally every terminal and needs no probing.
	Halfblocks Protocol = iota
	Sixel
	ITerm2
	Kitty
)

func (p Protocol) String() string {
	switch p {
	case Kitty:
		return "kitty"
	case ITerm2:
		return "iterm2"
	case Sixel:
		return "sixel"
	default:
		return "halfblocks"
	}
}

// Caps is the result of probing.
type Caps struct {
	Kitty      bool
	ITerm2     bool
	Sixel      bool
	Best       Protocol
	TrueColor  bool

	// CellW/CellH are the pixel dimensions of one character cell. Zero means
	// unknown -- the caller must then assume a ratio (see FallbackCell) rather
	// than dividing by zero.
	CellW, CellH int
	// CellSource records how CellW/CellH were obtained, for diagnostics.
	CellSource string

	// InTmux is true when running inside a tmux pane.
	InTmux bool
	// TmuxOuterTerm is the outer terminal's name as tmux reports it
	// (`#{client_termname}`), empty if unknown.
	TmuxOuterTerm string
	// TmuxPassthrough is true when tmux's allow-passthrough is on or all.
	TmuxPassthrough bool
	// TmuxSixel is true when the tmux server itself was built with sixel.
	TmuxSixel bool
	// TmuxFeatures is tmux's `#{client_termfeatures}` for the outer terminal,
	// e.g. "bpaste,ccolour,clipboard,cstyle,focus,RGB,sixel,title".
	TmuxFeatures string

	// Why records the evidence for each decision, for a --debug flag.
	Why []string
	// Raw is the raw reply bytes, with ESC shown as \e, for debugging.
	Raw string
}

func (c *Caps) note(f string) { c.Why = append(c.Why, f) }

// FallbackCell returns cell pixel dimensions, substituting a typical 8x17
// monospace cell when the terminal would not tell us. Images sized with a
// guessed cell are slightly wrong but never catastrophically so.
func (c Caps) FallbackCell() (w, h int) {
	w, h = c.CellW, c.CellH
	if w <= 0 {
		w = 8
	}
	if h <= 0 {
		h = 17
	}
	return
}

// Probe detects capabilities. timeout bounds the whole operation; 250ms is a
// good default (a local terminal answers in single-digit milliseconds, and the
// user never notices 250ms at startup).
//
// Probe is safe to call when stdin/stdout are redirected, when there is no
// controlling terminal, and inside tmux.
func Probe(timeout time.Duration) Caps {
	var c Caps
	c.TrueColor = truecolorFromEnv()
	probeTmux(&c)

	// Environment variables first: they cost nothing and they are the only
	// thing that works when the tty is unavailable.
	envGuess(&c)

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		c.note("no /dev/tty (" + err.Error() + "): env-only detection")
		finish(&c)
		return c
	}
	defer tty.Close()

	fd := int(tty.Fd())

	// TIOCGWINSZ is free and non-interactive: ask before touching termios.
	if ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ); err == nil {
		if ws.Xpixel > 0 && ws.Ypixel > 0 && ws.Col > 0 && ws.Row > 0 {
			c.CellW = int(ws.Xpixel) / int(ws.Col)
			c.CellH = int(ws.Ypixel) / int(ws.Row)
			c.CellSource = "TIOCGWINSZ"
			c.note("TIOCGWINSZ gave " + itoa(int(ws.Xpixel)) + "x" + itoa(int(ws.Ypixel)) +
				" px over " + itoa(int(ws.Col)) + "x" + itoa(int(ws.Row)) + " cells")
		} else {
			c.note("TIOCGWINSZ pixel fields are zero (common: VTE without sixel, WSL, some WezTerm paths)")
		}
	}

	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		c.note("TCGETS failed (" + err.Error() + "): env-only detection")
		finish(&c)
		return c
	}
	// Restore unconditionally, including on panic.
	defer unix.IoctlSetTermios(fd, unix.TCSETS, old)

	raw := *old
	raw.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG | unix.IEXTEN
	raw.Iflag &^= unix.IXON | unix.ICRNL | unix.BRKINT | unix.INPCK | unix.ISTRIP
	// VMIN=0, VTIME=1 -> read() returns after at most 100ms, always.
	// This is what makes the probe structurally incapable of hanging.
	raw.Cc[unix.VMIN] = 0
	raw.Cc[unix.VTIME] = 1
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		c.note("TCSETS failed (" + err.Error() + "): env-only detection")
		finish(&c)
		return c
	}

	// Drain anything already pending so a stale reply cannot be misread as
	// an answer to our query.
	drain(fd)

	if _, err := tty.WriteString(queryBatch(c.InTmux)); err != nil {
		c.note("query write failed: " + err.Error())
		finish(&c)
		return c
	}

	reply := readUntilDA1(fd, timeout)
	c.Raw = strings.ReplaceAll(reply, "\x1b", `\e`)
	parseReply(&c, reply)
	finish(&c)
	return c
}

// queryBatch builds the query string. DA1 is always last: it is the sentinel.
//
// Inside tmux we deliberately do NOT send the kitty graphics query. tmux does
// not forward APC replies back to the pane, so the query would simply go
// unanswered -- and worse, an unwrapped APC is liable to be swallowed or
// mis-parsed by tmux. Inside tmux we rely on client_termname instead.
func queryBatch(inTmux bool) string {
	var b strings.Builder
	if !inTmux {
		// Kitty graphics query: a 1x1 RGB image, action=query. A terminal that
		// implements the protocol must answer immediately with
		// ESC _ G i=31;OK ESC \ ; one that does not, answers nothing.
		b.WriteString("\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\")
	}
	b.WriteString("\x1b[>0q") // XTVERSION  -> DCS > | name ESC \
	b.WriteString("\x1b[16t")  // cell size in px -> CSI 6 ; h ; w t
	b.WriteString("\x1b[14t")  // text area px   -> CSI 4 ; h ; w t
	b.WriteString("\x1b[c")    // DA1 sentinel   -> CSI ? ... c
	return b.String()
}

func drain(fd int) {
	buf := make([]byte, 4096)
	for {
		n, err := unix.Read(fd, buf)
		if n <= 0 || err != nil {
			return
		}
	}
}

// readUntilDA1 polls the tty until the DA1 reply arrives or the deadline
// passes. Each individual read is bounded to ~100ms by VTIME, so the worst
// case is `timeout` plus one 100ms tick -- never indefinite.
func readUntilDA1(fd int, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	var sb strings.Builder
	buf := make([]byte, 4096)
	for time.Now().Before(deadline) {
		n, err := unix.Read(fd, buf)
		if n > 0 {
			sb.Write(buf[:n])
			if da1Re.MatchString(sb.String()) {
				// Sentinel seen. Give stragglers one more short read, because a
				// few terminals emit DA1 before flushing an earlier reply.
				if n2, _ := unix.Read(fd, buf); n2 > 0 {
					sb.Write(buf[:n2])
				}
				return sb.String()
			}
			continue
		}
		if err != nil && err != unix.EINTR && err != unix.EAGAIN {
			break
		}
	}
	return sb.String()
}

var (
	da1Re     = regexp.MustCompile(`\x1b\[\?([0-9;]*)c`)
	kittyOKRe = regexp.MustCompile(`\x1b_G[^\x1b]*;OK\x1b\\`)
	xtverRe   = regexp.MustCompile(`\x1bP>\|([^\x1b]*)\x1b\\`)
	cell16Re  = regexp.MustCompile(`\x1b\[6;(\d+);(\d+)t`)
	area14Re  = regexp.MustCompile(`\x1b\[4;(\d+);(\d+)t`)
)

func parseReply(c *Caps, s string) {
	if kittyOKRe.MatchString(s) {
		c.Kitty = true
		c.note("kitty graphics query answered OK")
	}
	if m := xtverRe.FindStringSubmatch(s); m != nil {
		name := m[1]
		c.note("XTVERSION: " + name)
		lower := strings.ToLower(name)
		switch {
		case strings.HasPrefix(lower, "kitty"):
			c.Kitty = true
		case strings.HasPrefix(lower, "wezterm"):
			// WezTerm implements all three; its iTerm2 path is the one
			// reported to be least buggy.
			c.ITerm2 = true
		case strings.HasPrefix(lower, "iterm2"):
			c.ITerm2, c.Kitty = true, true
		case strings.HasPrefix(lower, "ghostty"):
			c.Kitty = true
		}
	}
	if m := da1Re.FindStringSubmatch(s); m != nil {
		attrs := strings.Split(m[1], ";")
		c.note("DA1 attributes: " + m[1])
		for _, a := range attrs {
			if a == "4" {
				c.Sixel = true
				c.note("DA1 reports attribute 4 = sixel")
			}
		}
	} else {
		c.note("no DA1 reply within timeout (terminal is unresponsive or not a terminal)")
	}
	// Cell size: CSI 16 t is authoritative when present.
	if m := cell16Re.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if w > 0 && h > 0 {
			c.CellW, c.CellH, c.CellSource = w, h, "CSI 16 t"
			c.note("CSI 16 t cell size " + itoa(w) + "x" + itoa(h) + " px")
		}
	} else if m := area14Re.FindStringSubmatch(s); m != nil && c.CellSource == "" {
		// Derive from the text-area size and the character grid.
		h, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if ws, err := unix.IoctlGetWinsize(0, unix.TIOCGWINSZ); err == nil &&
			ws.Col > 0 && ws.Row > 0 && w > 0 && h > 0 {
			c.CellW, c.CellH = w/int(ws.Col), h/int(ws.Row)
			c.CellSource = "CSI 14 t / grid"
			c.note("CSI 14 t area " + itoa(w) + "x" + itoa(h) + " px, derived cell " +
				itoa(c.CellW) + "x" + itoa(c.CellH))
		}
	}
}

// envGuess sets capabilities that environment variables alone can establish.
// These are hints: a query result always overrides them, except that
// KITTY_WINDOW_ID etc. are strong enough to trust when the tty is unavailable.
func envGuess(c *Caps) {
	term := os.Getenv("TERM")
	prog := os.Getenv("TERM_PROGRAM")
	switch {
	case os.Getenv("KITTY_WINDOW_ID") != "" || strings.Contains(term, "kitty"):
		c.Kitty = true
		c.note("env: KITTY_WINDOW_ID / TERM=" + term)
	case os.Getenv("GHOSTTY_RESOURCES_DIR") != "" || prog == "ghostty":
		c.Kitty = true
		c.note("env: ghostty")
	case os.Getenv("WEZTERM_PANE") != "" || prog == "WezTerm":
		c.ITerm2 = true
		c.note("env: WezTerm")
	case prog == "iTerm.app":
		c.ITerm2, c.Kitty = true, true
		c.note("env: TERM_PROGRAM=iTerm.app")
	case strings.Contains(term, "foot"):
		c.Sixel = true
		c.note("env: TERM=" + term + " (foot: sixel)")
	case prog == "vscode":
		c.note("env: TERM_PROGRAM=vscode (no inline images)")
	}
	if prog == "Apple_Terminal" {
		c.note("env: Apple Terminal.app -- no inline image protocol, halfblocks only")
	}
}

func truecolorFromEnv() bool {
	ct := os.Getenv("COLORTERM")
	return ct == "truecolor" || ct == "24bit"
}

// probeTmux asks the tmux binary about the session we are in. This is far more
// reliable than querying through the pane, because tmux answers DA1/XTVERSION
// itself with its OWN capabilities rather than forwarding to the real terminal.
//
// Every tmux invocation is bounded by exec with a timeout; a wedged tmux server
// cannot stall startup.
func probeTmux(c *Caps) {
	if os.Getenv("TMUX") == "" {
		return
	}
	c.InTmux = true
	c.note("TMUX is set: tmux answers DA1/XTVERSION itself, so those describe TMUX, not the real terminal")

	// client_termtype is tmux's cached XTVERSION reply from the REAL outer
	// terminal (e.g. "Konsole 26.08.1"). This is the single most useful fact
	// available inside tmux, because tmux already did the probing for us.
	// client_termname is just $TERM of the client ("xterm-256color") and is
	// nearly useless.
	if v := tmuxQ("#{client_termtype}"); v != "" {
		c.TmuxOuterTerm = v
		c.note("tmux client_termtype (outer terminal's XTVERSION) = " + v)
	} else if v := tmuxQ("#{client_termname}"); v != "" {
		c.TmuxOuterTerm = v
		c.note("tmux client_termname = " + v + " (weak: this is only $TERM)")
	}
	// client_termfeatures is tmux's own conclusion about the outer terminal.
	if v := tmuxQ("#{client_termfeatures}"); v != "" {
		c.TmuxFeatures = v
		c.note("tmux client_termfeatures = " + v)
	}
	if v := tmuxQ("#{sixel_support}"); v == "1" {
		c.TmuxSixel = true
		c.note("tmux server was built with sixel support")
	}
	if v := tmuxShow("allow-passthrough"); strings.HasSuffix(v, " on") || strings.HasSuffix(v, " all") {
		c.TmuxPassthrough = true
		c.note("tmux allow-passthrough is enabled")
	} else {
		c.note("tmux allow-passthrough is OFF -- kitty/iTerm2 escapes will be eaten")
	}
}

func tmuxQ(format string) string  { return runShort("tmux", "display", "-p", format) }
func tmuxShow(opt string) string  { return runShort("tmux", "show", "-Ap", opt) }

func runShort(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	done := make(chan []byte, 1)
	go func() { out, _ := cmd.Output(); done <- out }()
	select {
	case out := <-done:
		return strings.TrimSpace(string(out))
	case <-time.After(300 * time.Millisecond):
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		return ""
	}
}

// finish applies the policy layer: given raw capabilities, decide what to
// actually use. This is where tmux reality is enforced.
func finish(c *Caps) {
	if c.InTmux {
		// Inside tmux (<= 3.8) the only protocol tmux itself understands is
		// sixel, and only if the server was built with it AND the outer
		// terminal can show it. Kitty/iTerm2 escapes require passthrough, and
		// even then tmux will not redraw or scroll the image correctly.
		// Trust tmux's own feature detection of the outer terminal when it is
		// available; fall back to matching the terminal name. Note that tmux's
		// DA1 "4" (sixel) is NOT usable here: tmux reports its own build, not
		// the outer terminal (verified: tmux 3.8 answers ?1;2;4c even when the
		// outer terminal cannot do sixel at all).
		outer := strings.ToLower(c.TmuxOuterTerm)
		outerSixel := strings.Contains(c.TmuxFeatures, "sixel")
		if c.TmuxFeatures == "" {
			outerSixel = strings.Contains(outer, "foot") || strings.Contains(outer, "contour") ||
				strings.Contains(outer, "mlterm") || strings.Contains(outer, "wezterm") ||
				strings.Contains(outer, "konsole")
		}
		if c.TmuxSixel && outerSixel {
			c.Best = Sixel
			c.note("tmux: using sixel (tmux renders it natively and tracks scrolling)")
		} else {
			c.Best = Halfblocks
			c.note("tmux: falling back to halfblocks (safest; kitty/iTerm2 under tmux smear on redraw)")
		}
		return
	}
	switch {
	case c.Kitty:
		c.Best = Kitty
	case c.ITerm2:
		c.Best = ITerm2
	case c.Sixel:
		c.Best = Sixel
	default:
		c.Best = Halfblocks
	}
}

func itoa(i int) string { return strconv.Itoa(i) }
