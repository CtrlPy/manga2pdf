package core

// Profile selects how much the images may be re-encoded on the way into the
// PDF. The settings below are starting points, validated against real manga
// pages rather than derived from theory — see docs/HANDOFF.md.
type Profile int

const (
	// ProfileOriginal embeds every page exactly as it arrived. A JPEG comes
	// back out of the PDF byte for byte. This reproduces what the original
	// tool produced.
	ProfileOriginal Profile = iota
	// ProfileBalanced trades a little quality for size, staying well above
	// the point where lettering starts to soften.
	ProfileBalanced
	// ProfileCompact leans harder on size for reading on a tablet, while
	// still keeping small text legible.
	ProfileCompact
)

func (p Profile) String() string {
	switch p {
	case ProfileBalanced:
		return "balanced"
	case ProfileCompact:
		return "compact"
	default:
		return "original"
	}
}

// ParseProfile maps a user-supplied name to a profile.
func ParseProfile(s string) (Profile, bool) {
	switch s {
	case "", "original", "lossless":
		return ProfileOriginal, true
	case "balanced":
		return ProfileBalanced, true
	case "compact", "small":
		return ProfileCompact, true
	}
	return ProfileOriginal, false
}

// params describes what a lossy profile is allowed to do to a page.
type params struct {
	// quality is the JPEG quality for re-encoded pages.
	quality int
	// resampleAbove is the long-edge pixel count beyond which a page is
	// considered oversized for tablet reading. Pages at or below it keep
	// their resolution.
	resampleAbove int
	// resampleTo is the long edge a resampled page is reduced to.
	resampleTo int
}

// minLongEdge is the floor no profile may cross. Measured on real manga: at
// roughly this width small lettering is still sharp, and below it the strokes
// start to merge. Size is never worth an unreadable page.
const minLongEdge = 1000

func (p Profile) params() params {
	switch p {
	case ProfileBalanced:
		return params{quality: 88, resampleAbove: 2000, resampleTo: 1600}
	case ProfileCompact:
		return params{quality: 80, resampleAbove: 1600, resampleTo: 1200}
	default:
		return params{}
	}
}

// lossy reports whether the profile may re-encode pages at all.
func (p Profile) lossy() bool { return p != ProfileOriginal }
