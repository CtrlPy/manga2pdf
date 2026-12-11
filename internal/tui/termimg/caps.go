// Package termimg draws images in a terminal.
//
// Four ways of doing it, in descending fidelity: the kitty graphics protocol,
// iTerm2's inline images, sixel, and Unicode block characters. The last one is
// the real renderer — it works in every terminal that exists, needs no probing
// and no permission — and the other three are upgrades taken when the terminal
// turns out to support them.
package termimg

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Protocol is a way of getting pixels onto the screen, ordered worst to best
// so that > means "higher fidelity".
type Protocol int

const (
	// Cells is Unicode block characters with truecolor. It needs nothing from
	// the terminal beyond UTF-8 and SGR, so it is where every failure lands.
	Cells Protocol = iota
	Sixel
	ITerm2
	Kitty
)

func (p Protocol) String() string {
	switch p {
	case Kitty:
		return "kitty"
	case ITerm2:
		return "iTerm2"
	case Sixel:
		return "sixel"
	default:
		return "cells"
	}
}

// Caps is what the terminal turned out to be able to do.
type Caps struct {
	Kitty  bool
	ITerm2 bool
	Sixel  bool
	// Best is the protocol to use, after the policy in decide has been applied
	// — which is not simply the best one the terminal supports, because inside
	// tmux most of them do not survive a redraw.
	Best      Protocol
	TrueColor bool

	// CellW and CellH are one character cell in pixels. Zero means the
	// terminal would not say, and the caller must assume rather than divide by
	// zero — see Cell.
	CellW, CellH int
	// CellSource records where those numbers came from, for the diagnostics
	// screen.
	CellSource string

	InTmux bool
	// TmuxOuter is the outer terminal as tmux reports it, which is the one
	// fact worth having inside tmux: tmux has already probed it.
	TmuxOuter string
	// TmuxPassthrough is whether tmux will forward an escape it does not
	// understand; without it kitty and iTerm2 sequences are simply eaten.
	TmuxPassthrough bool
	// TmuxSixel is whether the tmux server itself was built with sixel.
	TmuxSixel bool
	// TmuxFeatures is tmux's own conclusion about the outer terminal.
	TmuxFeatures string

	// Why is the evidence behind each decision, shown on the diagnostics
	// screen. A preview that silently picks the wrong tier is a bug report
	// nobody can write; this is how it gets written.
	Why []string
	// Name is what the terminal called itself, which is the best
	// identification available: TERM says what the terminfo entry is called,
	// not what is running.
	Name string
	// Raw is the reply bytes, made printable. It is shown on the diagnostics
	// screen, so every byte in it has to be safe to draw: a control character
	// written back to the terminal is how a report about the terminal breaks
	// the terminal.
	Raw string
}

func (c *Caps) note(s string) { c.Why = append(c.Why, s) }

// Cell is the pixel size of a character cell, substituting a typical 8x17
// monospace cell where the terminal would not say. An image sized against a
// guessed cell is a little wrong; one sized against zero is a division by
// zero.
func (c Caps) Cell() (w, h int) {
	w, h = c.CellW, c.CellH
	if w <= 0 {
		w = 8
	}
	if h <= 0 {
		h = 17
	}
	return
}

// ProbeTimeout bounds the whole probe. A local terminal answers in single
// figures of milliseconds; this is the budget for one that does not answer at
// all, and it is spent only once, before the interface starts.
const ProbeTimeout = 250 * time.Millisecond

// Probe works out what the terminal can do.
//
// Three rules, and they are the whole design:
//
//   - It cannot hang. The tty is put into VMIN=0, VTIME=1, so read(2) is
//     structurally unable to block for more than 100 ms. There is no goroutine
//     that can be left wedged in a syscall.
//   - The batch ends with a primary device-attributes request. Every terminal
//     ever made answers DA1, so its reply is a sentinel: once it arrives,
//     anything earlier that was going to be answered already has been, and the
//     probe stops instead of spending the whole budget.
//   - It degrades rather than failing. No tty, a refused ioctl, a timeout,
//     a garbled reply — every path returns something usable, which is Cells.
//
// It must be called while the program still owns the terminal, before a
// full-screen interface starts reading from it: two readers on one tty means
// the replies go to whichever one wins.
func Probe(timeout time.Duration) Caps {
	var c Caps
	c.TrueColor = truecolorFromEnv()
	probeTmux(&c)
	envGuess(&c)

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		c.note("no /dev/tty (" + err.Error() + "): going on what the environment says")
		decide(&c)
		return c
	}
	defer tty.Close()
	fd := int(tty.Fd())

	// TIOCGWINSZ costs nothing and asks the terminal nothing, so it goes
	// before the termios is touched.
	if ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ); err == nil {
		if ws.Xpixel > 0 && ws.Ypixel > 0 && ws.Col > 0 && ws.Row > 0 {
			c.CellW = int(ws.Xpixel) / int(ws.Col)
			c.CellH = int(ws.Ypixel) / int(ws.Row)
			c.CellSource = "TIOCGWINSZ"
			c.note("TIOCGWINSZ: " + strconv.Itoa(int(ws.Xpixel)) + "x" +
				strconv.Itoa(int(ws.Ypixel)) + " px over " + strconv.Itoa(int(ws.Col)) +
				"x" + strconv.Itoa(int(ws.Row)) + " cells")
		} else {
			c.note("TIOCGWINSZ reports no pixel size (usual for VTE)")
		}
	}

	restore, err := rawNonBlocking(fd)
	if err != nil {
		c.note("cannot put the terminal into raw mode (" + err.Error() +
			"): going on what the environment says")
		decide(&c)
		return c
	}
	defer restore()

	// Anything already waiting is from before we asked, and reading it as an
	// answer would be reading someone else's post.
	drain(fd)

	if _, err := tty.WriteString(queries(c.InTmux)); err != nil {
		c.note("could not send the queries: " + err.Error())
		decide(&c)
		return c
	}

	reply := readUntilDA1(fd, timeout)
	c.Raw = printable(reply)
	parseReply(&c, reply, func() (int, int, bool) {
		ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
		if err != nil || ws.Col <= 0 || ws.Row <= 0 {
			return 0, 0, false
		}
		return int(ws.Col), int(ws.Row), true
	})
	decide(&c)
	return c
}

// queries builds the batch. DA1 is always last, because it is the sentinel.
//
// Inside tmux the kitty query is left out deliberately: tmux does not forward
// the reply back to the pane, so it would go unanswered, and an unwrapped APC
// is liable to be swallowed or mis-parsed on the way. Inside tmux the outer
// terminal is identified by asking tmux instead.
func queries(inTmux bool) string {
	var b strings.Builder
	if !inTmux {
		// A 1x1 image with action=query. A terminal that implements the
		// protocol must answer; one that does not says nothing.
		b.WriteString("\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\")
	}
	b.WriteString("\x1b[>0q") // XTVERSION: who are you
	b.WriteString("\x1b[16t") // cell size in pixels
	b.WriteString("\x1b[14t") // text area in pixels, to divide by the grid
	b.WriteString("\x1b[c")   // DA1, the sentinel
	return b.String()
}

func drain(fd int) {
	buf := make([]byte, 4096)
	for {
		if n, err := unix.Read(fd, buf); n <= 0 || err != nil {
			return
		}
	}
}

// readUntilDA1 polls until the sentinel arrives or the budget runs out. Each
// read is bounded to about 100 ms by VTIME, so the worst case is the timeout
// plus one tick — never indefinite.
func readUntilDA1(fd int, timeout time.Duration) string {
	deadline := time.Now().Add(timeout)
	var sb strings.Builder
	buf := make([]byte, 4096)
	for time.Now().Before(deadline) {
		n, err := unix.Read(fd, buf)
		if n > 0 {
			sb.Write(buf[:n])
			if da1Re.MatchString(sb.String()) {
				// A few terminals emit DA1 before flushing an earlier reply,
				// so give the stragglers one more short read.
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

// parseReply reads the terminal's answers. grid reports the character grid,
// which the CSI 14 t path divides by. Both are parameters rather than reads so
// that the replies real terminals give can be tested without one.
func parseReply(c *Caps, s string, grid func() (cols, rows int, ok bool)) {
	if kittyOKRe.MatchString(s) {
		c.Kitty = true
		c.note("the kitty graphics query was answered OK")
	}
	if m := xtverRe.FindStringSubmatch(s); m != nil {
		name := m[1]
		c.Name = name
		c.note("XTVERSION: " + name)
		switch lower := strings.ToLower(name); {
		case strings.HasPrefix(lower, "kitty"):
			c.Kitty = true
		case strings.HasPrefix(lower, "wezterm"):
			// WezTerm implements all three; its iTerm2 path is the one
			// reported to be least troublesome.
			c.ITerm2 = true
		case strings.HasPrefix(lower, "iterm2"):
			c.ITerm2, c.Kitty = true, true
		case strings.HasPrefix(lower, "ghostty"):
			c.Kitty = true
		}
	}
	if m := da1Re.FindStringSubmatch(s); m != nil {
		c.note("DA1 attributes: " + m[1])
		for _, a := range strings.Split(m[1], ";") {
			if a == "4" {
				c.Sixel = true
				c.note("DA1 attribute 4 means sixel")
			}
		}
	} else {
		c.note("no DA1 reply inside the timeout — unresponsive, or not a terminal")
	}

	// Cell size. CSI 16 t is the direct answer; CSI 14 t divided by the grid
	// is what saves the terminals that have no pixel size in TIOCGWINSZ.
	if m := cell16Re.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if w > 0 && h > 0 {
			c.CellW, c.CellH, c.CellSource = w, h, "CSI 16 t"
			c.note("CSI 16 t: cell is " + strconv.Itoa(w) + "x" + strconv.Itoa(h) + " px")
		}
	} else if m := area14Re.FindStringSubmatch(s); m != nil && c.CellSource == "" {
		// The terminals with no pixel size in TIOCGWINSZ are saved here: they
		// will not say how big a cell is, but they will say how big the text
		// area is, and the grid is known.
		h, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if cols, rows, ok := grid(); ok && w > 0 && h > 0 {
			c.CellW, c.CellH = w/cols, h/rows
			c.CellSource = "CSI 14 t over the grid"
			c.note("CSI 14 t: area " + strconv.Itoa(w) + "x" + strconv.Itoa(h) +
				" px, so the cell is " + strconv.Itoa(c.CellW) + "x" + strconv.Itoa(c.CellH))
		}
	}
}

// envGuess is what the environment alone can settle. These are hints that a
// reply overrides — except where there is no tty to ask, when they are all
// there is.
func envGuess(c *Caps) {
	term := os.Getenv("TERM")
	prog := os.Getenv("TERM_PROGRAM")
	switch {
	case os.Getenv("KITTY_WINDOW_ID") != "" || strings.Contains(term, "kitty"):
		c.Kitty = true
		c.note("environment says kitty")
	case os.Getenv("GHOSTTY_RESOURCES_DIR") != "" || prog == "ghostty":
		c.Kitty = true
		c.note("environment says ghostty")
	case os.Getenv("WEZTERM_PANE") != "" || prog == "WezTerm":
		c.ITerm2 = true
		c.note("environment says WezTerm")
	case prog == "iTerm.app":
		c.ITerm2, c.Kitty = true, true
		c.note("environment says iTerm2")
	case strings.Contains(term, "foot"):
		c.Sixel = true
		c.note("environment says foot, which does sixel")
	case prog == "vscode":
		c.note("environment says the VS Code terminal, which shows no images")
	case prog == "Apple_Terminal":
		c.note("environment says Terminal.app, which has no image protocol at all")
	}
}

// printable makes a terminal's reply safe to put back on the screen. ESC
// becomes \e and anything else that is not ordinary text becomes its own
// hexadecimal, because a report about the terminal that writes control
// characters to the terminal is a report that breaks what it is describing.
func printable(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == 0x1b:
			b.WriteString(`\e`)
		case ch >= 0x20 && ch < 0x7f:
			b.WriteByte(ch)
		default:
			fmt.Fprintf(&b, `\x%02x`, ch)
		}
	}
	return b.String()
}

func truecolorFromEnv() bool {
	ct := os.Getenv("COLORTERM")
	return ct == "truecolor" || ct == "24bit"
}

// probeTmux asks the tmux binary about the session. This is far better than
// querying through the pane: tmux answers DA1 and XTVERSION itself, with its
// own capabilities rather than the real terminal's.
func probeTmux(c *Caps) {
	if os.Getenv("TMUX") == "" {
		return
	}
	c.InTmux = true
	c.note("running inside tmux, so DA1 and XTVERSION would describe tmux rather than the terminal")

	// client_termtype is tmux's cached XTVERSION reply from the real outer
	// terminal. It is the single most useful fact available in here, because
	// tmux has already done the probing.
	if v := tmuxQuery("#{client_termtype}"); v != "" {
		c.TmuxOuter, c.Name = v, v
		c.note("tmux says the outer terminal is " + v)
	} else if v := tmuxQuery("#{client_termname}"); v != "" {
		c.TmuxOuter = v
		c.note("tmux says TERM is " + v + ", which says little")
	}
	if v := tmuxQuery("#{client_termfeatures}"); v != "" {
		c.TmuxFeatures = v
		c.note("tmux's own conclusions about it: " + v)
	}
	if tmuxQuery("#{sixel_support}") == "1" {
		c.TmuxSixel = true
		c.note("this tmux was built with sixel support")
	}
	if v := tmuxOption("allow-passthrough"); strings.HasSuffix(v, " on") || strings.HasSuffix(v, " all") {
		c.TmuxPassthrough = true
		c.note("tmux allow-passthrough is on")
	} else {
		c.note("tmux allow-passthrough is off, so kitty and iTerm2 escapes would be eaten")
	}
}

func tmuxQuery(format string) string { return runShort("tmux", "display", "-p", format) }
func tmuxOption(opt string) string   { return runShort("tmux", "show", "-Ap", opt) }

// runShort runs a command with a deadline, so a wedged tmux server cannot
// stall the start of the program.
func runShort(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	done := make(chan []byte, 1)
	go func() { out, _ := cmd.Output(); done <- out }()
	select {
	case out := <-done:
		return strings.TrimSpace(string(out))
	case <-time.After(300 * time.Millisecond):
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return ""
	}
}

// decide turns what the terminal can do into what we will actually use. It is
// separate from the probing because it is policy, and because tmux makes the
// two different things.
func decide(c *Caps) {
	if c.InTmux {
		// Inside tmux up to 3.8 the only protocol tmux itself understands is
		// sixel, and only if the server was built with it and the outer
		// terminal can show it. kitty and iTerm2 need passthrough, and even
		// with it tmux does not redraw or scroll the image correctly.
		//
		// tmux's own DA1 is no help: it answers for its build, not for the
		// terminal, and says sixel even when the outer terminal cannot.
		outer := strings.ToLower(c.TmuxOuter)
		outerSixel := strings.Contains(c.TmuxFeatures, "sixel")
		if c.TmuxFeatures == "" {
			outerSixel = strings.Contains(outer, "foot") || strings.Contains(outer, "contour") ||
				strings.Contains(outer, "mlterm") || strings.Contains(outer, "wezterm") ||
				strings.Contains(outer, "konsole")
		}
		if c.TmuxSixel && outerSixel {
			c.Best = Sixel
			c.note("choosing sixel: tmux draws it itself and keeps it in the right place")
		} else {
			c.Best = Cells
			c.note("choosing cells: under tmux the pixel protocols smear on redraw")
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
		c.Best = Cells
	}
}

// Available lists the protocols that can be chosen on this terminal, best
// first. The preview screen cycles through it.
func (c Caps) Available() []Protocol {
	out := []Protocol{}
	if c.Kitty && !c.InTmux {
		out = append(out, Kitty)
	}
	if c.ITerm2 && !c.InTmux {
		out = append(out, ITerm2)
	}
	if c.Sixel && (!c.InTmux || c.TmuxSixel) {
		out = append(out, Sixel)
	}
	return append(out, Cells)
}
