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
//
// Resampling thresholds are expressed in terms of the page's *short* edge —
// its width, for the portrait pages manga is drawn on. Width is what carries
// legibility: lettering runs across the page, so losing horizontal resolution
// is what makes small text merge. Measuring the long edge instead silently
// shrinks an ordinary 1280x1830 page to 840 wide, which is well past the point
// where Cyrillic and CJK lettering stops being comfortable.
type params struct {
	// qualities are JPEG quality settings to try, most aggressive first.
	// The first one that still clears minSSIM wins, so a page is compressed
	// as hard as it individually tolerates rather than as hard as a single
	// constant guesses the whole volume tolerates.
	qualities []int
	// resampleAbove is the short-edge pixel count beyond which a page counts
	// as oversized for tablet reading. Pages at or below it keep their
	// resolution and are only re-encoded.
	resampleAbove int
	// resampleTo is the short edge a resampled page is reduced to.
	resampleTo int
	// paletteColors caps the palette of an indexed page. Scanlation releases
	// are often already quantised to a few dozen grey levels, and for those
	// JPEG is simply the wrong tool — it produces a *larger* file at every
	// quality. Thinning the palette is the only thing that actually shrinks
	// them, and it does so without touching resolution or sharpness.
	// Empty leaves the palette alone.
	paletteColors []int
	// minSSIM is the structural-similarity score a re-encoded page must
	// still reach against its source. A candidate that scores below it is
	// discarded however small it is: size is never worth a page the reader
	// struggles with.
	minSSIM float64
}

// minShortEdge is the floor no profile may cross. Measured on real manga with
// small lettering: around this width strokes are still separate, and below it
// they start to merge. Size is never worth an unreadable page.
const minShortEdge = 1000

func (p Profile) params() params {
	switch p {
	case ProfileBalanced:
		// Only genuinely oversized scans are resampled, so a typical
		// release at 1200-1600 px wide keeps every pixel.
		return params{
			qualities:     []int{90, 94, 96},
			paletteColors: []int{16, 24},
			resampleAbove: 2000, resampleTo: 1600,
			minSSIM: 0.995,
		}
	case ProfileCompact:
		return params{
			qualities:     []int{84, 88, 92},
			paletteColors: []int{8, 12, 16},
			resampleAbove: 1600, resampleTo: 1280,
			minSSIM: 0.990,
		}
	default:
		return params{}
	}
}

// lossy reports whether the profile may re-encode pages at all.
func (p Profile) lossy() bool { return p != ProfileOriginal }
