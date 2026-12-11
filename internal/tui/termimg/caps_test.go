package termimg

import (
	"strings"
	"testing"
)

// The replies here are the shapes real terminals send. Getting them wrong
// means a preview drawn with a protocol the terminal does not have, which
// shows as garbage on screen rather than as an error anywhere.

func noGrid() (int, int, bool) { return 0, 0, false }

func gridOf(cols, rows int) func() (int, int, bool) {
	return func() (int, int, bool) { return cols, rows, true }
}

func TestParse_KittyAnswersItsOwnQuery(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1b_Gi=31;OK\x1b\\\x1b[?62;4c", noGrid)
	if !c.Kitty {
		t.Error("the kitty graphics reply was not recognised")
	}
	if !c.Sixel {
		t.Error("DA1 attribute 4 was not read as sixel")
	}
}

func TestParse_DA1WithoutFourIsNotSixel(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1b[?62;1;6;9;15;22c", noGrid)
	if c.Sixel {
		t.Error("a terminal with no attribute 4 was taken for a sixel terminal")
	}
	if c.Kitty || c.ITerm2 {
		t.Error("a bare DA1 was taken for an image protocol")
	}
}

func TestParse_XTVERSIONNamesTheTerminal(t *testing.T) {
	cases := []struct {
		name               string
		reply              string
		kitty, iterm, none bool
	}{
		{"kitty", "\x1bP>|kitty(0.42.1)\x1b\\\x1b[?62c", true, false, false},
		{"ghostty", "\x1bP>|ghostty 1.2.0\x1b\\\x1b[?62c", true, false, false},
		{"wezterm", "\x1bP>|WezTerm 20240203\x1b\\\x1b[?62c", false, true, false},
		{"iterm2", "\x1bP>|iTerm2 3.5.0\x1b\\\x1b[?62c", true, true, false},
		{"konsole", "\x1bP>|Konsole 26.08.1\x1b\\\x1b[?62;4c", false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c Caps
			parseReply(&c, tc.reply, noGrid)
			if c.Kitty != tc.kitty {
				t.Errorf("kitty = %v, want %v", c.Kitty, tc.kitty)
			}
			if c.ITerm2 != tc.iterm {
				t.Errorf("iterm2 = %v, want %v", c.ITerm2, tc.iterm)
			}
		})
	}
}

// Konsole is the terminal this was developed against: it answers the kitty
// query and reports sixel, and nothing in the name should change that.
func TestParse_KonsoleAnswersBothQueries(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1b_Gi=31;OK\x1b\\\x1bP>|Konsole 26.08.1\x1b\\\x1b[6;20;9t\x1b[?62;4c", noGrid)
	if !c.Kitty || !c.Sixel {
		t.Errorf("kitty=%v sixel=%v, want both", c.Kitty, c.Sixel)
	}
	if c.CellW != 9 || c.CellH != 20 {
		t.Errorf("cell = %dx%d, want 9x20", c.CellW, c.CellH)
	}
}

// The order of CSI 16 t's two numbers is height then width. Reading them the
// wrong way round makes every image the wrong shape, which is the kind of
// mistake that looks like a rendering bug.
func TestParse_CellSizeIsHeightThenWidth(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1b[6;20;9t\x1b[?62c", noGrid)
	if c.CellW != 9 || c.CellH != 20 {
		t.Errorf("cell = %dx%d, want 9 wide by 20 tall", c.CellW, c.CellH)
	}
	if c.CellSource != "CSI 16 t" {
		t.Errorf("cell source = %q", c.CellSource)
	}
}

// The terminals that will not report a cell size will report the text area.
// This is the path that gives VTE a usable number at all.
func TestParse_TextAreaDividedByTheGridSavesVTE(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1b[4;480;720t\x1b[?62c", gridOf(80, 24))
	if c.CellW != 9 || c.CellH != 20 {
		t.Errorf("cell = %dx%d, want 9x20 from 720x480 over 80x24", c.CellW, c.CellH)
	}
	if !strings.Contains(c.CellSource, "14 t") {
		t.Errorf("cell source = %q, want the CSI 14 t path", c.CellSource)
	}
}

func TestParse_NoGridMeansNoGuessRatherThanADivisionByZero(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1b[4;480;720t\x1b[?62c", noGrid)
	if c.CellW != 0 || c.CellH != 0 {
		t.Errorf("cell = %dx%d, want nothing claimed", c.CellW, c.CellH)
	}
	w, h := c.Cell()
	if w <= 0 || h <= 0 {
		t.Errorf("Cell() = %dx%d, which cannot be divided by", w, h)
	}
}

func TestParse_SilenceIsRecordedRatherThanAssumed(t *testing.T) {
	var c Caps
	parseReply(&c, "", noGrid)
	decide(&c)
	if c.Best != Cells {
		t.Errorf("a terminal that said nothing was given %v", c.Best)
	}
	if len(c.Why) == 0 {
		t.Error("nothing was recorded about why")
	}
}

// Inside tmux the pixel protocols do not survive a redraw, whatever the outer
// terminal can do. Sixel is the exception, and only when both tmux and the
// terminal have it.
func TestDecide_TmuxRules(t *testing.T) {
	cases := []struct {
		name string
		caps Caps
		want Protocol
	}{
		{"tmux with sixel on both sides",
			Caps{InTmux: true, TmuxSixel: true, TmuxFeatures: "RGB,sixel,title"}, Sixel},
		{"tmux built with sixel, terminal without",
			Caps{InTmux: true, TmuxSixel: true, TmuxFeatures: "RGB,title"}, Cells},
		{"tmux without sixel, terminal with",
			Caps{InTmux: true, TmuxFeatures: "RGB,sixel"}, Cells},
		{"kitty under tmux is still not used",
			Caps{InTmux: true, Kitty: true, TmuxPassthrough: true}, Cells},
		{"tmux with no feature list falls back to the terminal's name",
			Caps{InTmux: true, TmuxSixel: true, TmuxOuter: "Konsole 26.08.1"}, Sixel},
		{"tmux with an unknown outer terminal and no feature list",
			Caps{InTmux: true, TmuxSixel: true, TmuxOuter: "GNOME Terminal"}, Cells},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.caps
			decide(&c)
			if c.Best != tc.want {
				t.Errorf("chose %v, want %v\n%s", c.Best, tc.want, strings.Join(c.Why, "\n"))
			}
		})
	}
}

func TestDecide_OutsideTmuxTheBestOneWins(t *testing.T) {
	cases := []struct {
		caps Caps
		want Protocol
	}{
		{Caps{Kitty: true, ITerm2: true, Sixel: true}, Kitty},
		{Caps{ITerm2: true, Sixel: true}, ITerm2},
		{Caps{Sixel: true}, Sixel},
		{Caps{}, Cells},
	}
	for _, tc := range cases {
		c := tc.caps
		decide(&c)
		if c.Best != tc.want {
			t.Errorf("%+v chose %v, want %v", tc.caps, c.Best, tc.want)
		}
	}
}

// Cells is always offered, because switching by hand has to be able to get
// back to the one that always works.
func TestAvailable_AlwaysEndsWithCells(t *testing.T) {
	for _, c := range []Caps{
		{Kitty: true, ITerm2: true, Sixel: true},
		{InTmux: true, TmuxSixel: true, Sixel: true},
		{InTmux: true, Kitty: true},
		{},
	} {
		got := c.Available()
		if len(got) == 0 || got[len(got)-1] != Cells {
			t.Errorf("%+v offers %v", c, got)
		}
		for i := 1; i < len(got); i++ {
			if got[i] >= got[i-1] {
				t.Errorf("%+v offers %v, which is not best first", c, got)
			}
		}
	}
}

// Under tmux the protocols that tmux eats are not offered by hand either:
// a switch that produces garbage is not a choice.
func TestAvailable_TmuxHidesWhatTmuxEats(t *testing.T) {
	c := Caps{InTmux: true, Kitty: true, ITerm2: true, Sixel: true, TmuxSixel: true}
	got := c.Available()
	for _, p := range got {
		if p == Kitty || p == ITerm2 {
			t.Errorf("tmux offers %v, which it would eat", p)
		}
	}
	if len(got) != 2 || got[0] != Sixel {
		t.Errorf("offers %v, want sixel then cells", got)
	}
}

// The raw reply is put back on the screen by the diagnostics report, so every
// byte of it has to be safe to draw. A control character written back to the
// terminal is a report about the terminal that breaks the terminal.
func TestPrintable_NothingDangerousSurvives(t *testing.T) {
	in := "\x1b[?62;4c\x00\x07\x9b\x1b_G;OK\x1b\\\xc2"
	got := printable(in)
	for i := 0; i < len(got); i++ {
		if ch := got[i]; ch < 0x20 || ch >= 0x7f {
			t.Fatalf("byte %d of %q is %#x, which is not ordinary text", i, got, ch)
		}
	}
	if !strings.Contains(got, `\e[?62;4c`) {
		t.Errorf("the escape was not made readable: %q", got)
	}
	if !strings.Contains(got, `\x00`) || !strings.Contains(got, `\x9b`) {
		t.Errorf("a control byte was not made visible: %q", got)
	}
}

// XTVERSION is the best identification a terminal offers: TERM names the
// terminfo entry, not the program.
func TestParse_TheTerminalsOwnNameIsKept(t *testing.T) {
	var c Caps
	parseReply(&c, "\x1bP>|Konsole 26.08.1\x1b\\\x1b[?62;4c", noGrid)
	if c.Name != "Konsole 26.08.1" {
		t.Errorf("name = %q, want the XTVERSION reply", c.Name)
	}
}
