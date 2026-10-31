package tui

import "github.com/gdamore/tcell/v2"

// The Ink & Paper palette: black ink, warm paper white, one vermilion seal.
// It reads as manga without decoration, and every colour is paired with a
// glyph or a position so the interface still works where colour does not.
var (
	colInk       = tcell.NewRGBColor(0x14, 0x14, 0x1b)
	colPanel     = tcell.NewRGBColor(0x1a, 0x1a, 0x24)
	colLine      = tcell.NewRGBColor(0x2e, 0x2e, 0x3d)
	colPaper     = tcell.NewRGBColor(0xd8, 0xd6, 0xc8)
	colDim       = tcell.NewRGBColor(0x8a, 0x88, 0x98)
	colFaint     = tcell.NewRGBColor(0x4a, 0x4a, 0x5c)
	colVermilion = tcell.NewRGBColor(0xe8, 0x59, 0x3c)
	colAmber     = tcell.NewRGBColor(0xe2, 0xa3, 0x3f)
	colJade      = tcell.NewRGBColor(0x58, 0xbf, 0x9a)
	colViolet    = tcell.NewRGBColor(0x9b, 0x8c, 0xe0)
)

var (
	stBase     = tcell.StyleDefault.Background(colInk).Foreground(colPaper)
	stDim      = stBase.Foreground(colDim)
	stFaint    = stBase.Foreground(colFaint)
	stLine     = stBase.Foreground(colLine)
	stPanel    = tcell.StyleDefault.Background(colPanel).Foreground(colPaper)
	stHeading  = stBase.Foreground(colViolet).Bold(true)
	stSelected = tcell.StyleDefault.Background(colVermilion).Foreground(colInk).Bold(true)
	stAccent   = stBase.Foreground(colVermilion)
	stWarn     = stBase.Foreground(colAmber)
	stOK       = stBase.Foreground(colJade)
)

// tag renders the small inverted label that starts each footer row.
func tagStyle(c tcell.Color) tcell.Style {
	return tcell.StyleDefault.Background(c).Foreground(colInk).Bold(true)
}

// The pixel seal. Three rows, drawn with block characters so it needs no font
// support beyond what any terminal already has.
var sealRows = []string{
	"██▀▀██",
	"█▌▄▄▐█",
	"██▄▄██",
}

// The mascot: one 12x5 sprite, four poses, reacting to what the app is doing.
// It lives in the status area and never covers content.
type mood int

const (
	moodIdle mood = iota
	moodWorking
	moodDone
	moodWarning
)

func (m mood) sprite(frame int) []string {
	eyes, mouth := "-    -", "  ·   "
	switch m {
	case moodWorking:
		// A slow blink, so the animation reads as alive rather than busy.
		if frame%8 == 7 {
			eyes = "-    -"
		} else {
			eyes = "◉    ◉"
		}
		mouth = "  ᴗ   "
	case moodDone:
		eyes, mouth = "^    ^", "  ᴗ   "
	case moodWarning:
		eyes, mouth = "◉    ◉", "  ‿   "
	}
	return []string{
		" ▟▙      ▟▙ ",
		"▟██████████▙",
		"█  " + eyes + "  █",
		"█  " + mouth + "  █",
		"▜██▛▀▀▀▀▜██▛",
	}
}

func (m mood) color() tcell.Color {
	switch m {
	case moodWorking:
		return colAmber
	case moodDone:
		return colJade
	case moodWarning:
		return colVermilion
	default:
		return colDim
	}
}
