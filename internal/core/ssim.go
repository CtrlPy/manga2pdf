package core

import (
	"image"
	"math"
)

// ssim scores how close two greyscale images are, 1.0 being identical.
//
// It is used as a gate, not a report: a re-encoded page is only accepted if it
// still scores at or above its profile's target. That makes a profile's quality
// promise something the code enforces per page rather than something inferred
// from the quality number handed to the encoder — which proves nothing, since
// jpegli's scale is not libjpeg's and palette thinning has no quality number
// at all.
//
// Non-overlapping 8x8 windows keep the cost to a few milliseconds a page while
// still catching local ringing around lettering, which is what a global average
// would hide. They line up with the JPEG block grid, which is where the
// artefacts we care about actually appear.
func ssim(a, b *image.Gray) float64 {
	if a.Bounds() != b.Bounds() {
		return -1
	}
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	const (
		c1 = (0.01 * 255) * (0.01 * 255)
		c2 = (0.03 * 255) * (0.03 * 255)
	)
	const win, step = 8, 8
	if w < win || h < win {
		return 1 // too small to say anything useful about
	}

	var total float64
	var n int
	for y := 0; y+win <= h; y += step {
		for x := 0; x+win <= w; x += step {
			var sa, sb, saa, sbb, sab float64
			for j := 0; j < win; j++ {
				ra := a.Pix[(y+j)*a.Stride+x:]
				rb := b.Pix[(y+j)*b.Stride+x:]
				for i := 0; i < win; i++ {
					va, vb := float64(ra[i]), float64(rb[i])
					sa += va
					sb += vb
					saa += va * va
					sbb += vb * vb
					sab += va * vb
				}
			}
			const m = float64(win * win)
			ma, mb := sa/m, sb/m
			va := saa/m - ma*ma
			vb := sbb/m - mb*mb
			cov := sab/m - ma*mb
			s := ((2*ma*mb + c1) * (2*cov + c2)) / ((ma*ma + mb*mb + c1) * (va + vb + c2))
			if !math.IsNaN(s) {
				total += s
				n++
			}
		}
	}
	if n == 0 {
		return 1
	}
	return total / float64(n)
}

// grayOf produces a greyscale view for comparison. Rec. 601 luma matches the
// weighting a JPEG encoder uses, so the score reflects what the encoder was
// actually optimising.
func grayOf(img image.Image) *image.Gray {
	if g, ok := img.(*image.Gray); ok {
		return g
	}
	b := img.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			out.Pix[y*out.Stride+x] = uint8((19595*r + 38470*g + 7471*bl + 1<<15) >> 24)
		}
	}
	return out
}
