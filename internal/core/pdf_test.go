package core

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// ── fixtures ─────────────────────────────────────────────────────────────────

// jpegBytes encodes a plain greyscale page without writing it anywhere.
func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(255)
			if (x/8+y/8)%2 == 0 {
				v = 40
			}
			img.SetGray(x, y, color.Gray{Y: v})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withICC splices an APP2 ICC_PROFILE segment in after the SOI marker, which
// is where a colour-managed scanner puts it.
func withICC(t *testing.T, jpg, profile []byte) []byte {
	t.Helper()
	const tag = "ICC_PROFILE\x00"
	payload := make([]byte, 0, len(tag)+2+len(profile))
	payload = append(payload, tag...)
	payload = append(payload, 1, 1) // chunk 1 of 1
	payload = append(payload, profile...)

	seg := make([]byte, 0, 4+len(payload))
	seg = append(seg, 0xFF, 0xE2)
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	seg = append(seg, payload...)

	out := make([]byte, 0, len(jpg)+len(seg))
	out = append(out, jpg[:2]...)
	out = append(out, seg...)
	out = append(out, jpg[2:]...)
	return out
}

// withDensity gives the page a JFIF APP0 segment declaring a physical
// resolution, the way a scan from a real scanner carries one. Go's encoder
// writes no APP0 at all, so the segment is inserted rather than rewritten.
func withDensity(t *testing.T, jpg []byte, units int, x, y int) []byte {
	t.Helper()
	payload := make([]byte, 0, 14)
	payload = append(payload, 'J', 'F', 'I', 'F', 0)
	payload = append(payload, 1, 2) // version 1.02
	payload = append(payload, byte(units))
	payload = binary.BigEndian.AppendUint16(payload, uint16(x))
	payload = binary.BigEndian.AppendUint16(payload, uint16(y))
	payload = append(payload, 0, 0) // no thumbnail

	seg := make([]byte, 0, 4+len(payload))
	seg = append(seg, 0xFF, 0xE0)
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	seg = append(seg, payload...)

	out := make([]byte, 0, len(jpg)+len(seg))
	out = append(out, jpg[:2]...)
	out = append(out, seg...)
	out = append(out, jpg[2:]...)
	return out
}

// iccProfile builds a profile with a well-formed header, because the data
// colour space in that header is what decides whether the profile may be
// attached to a given image at all.
func iccProfile(space string, size int) []byte {
	p := make([]byte, size)
	binary.BigEndian.PutUint32(p[0:4], uint32(size))
	copy(p[4:8], "none")
	copy(p[12:16], "mntr")
	copy(p[16:20], space) // data colour space: "GRAY", "RGB ", "CMYK"
	copy(p[20:24], "XYZ ")
	copy(p[36:40], "acsp")
	for i := 128; i < size; i++ {
		p[i] = byte(i % 251)
	}
	return p
}

// writeBytes drops a prepared page into a volume folder.
func writeBytes(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// ── inspection ───────────────────────────────────────────────────────────────

type pageImage struct {
	colorSpace string // "DeviceGray", "DeviceRGB", … or "ICCBased"
	icc        []byte // the embedded profile, when the colour space is ICCBased
	iccObject  int    // which object holds it, so sharing can be told from copying
	components int    // /N on the ICCBased stream
	filter     string
	box        types.Rectangle
}

func readPageImages(t *testing.T, path string) []pageImage {
	t.Helper()
	pctx, err := api.ReadContextFile(context.Background(), path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	xt := pctx.XRefTable

	var out []pageImage
	for p := 1; p <= pctx.PageCount; p++ {
		d, _, _, err := xt.PageDict(context.Background(), p, false)
		if err != nil {
			t.Fatalf("page %d: %v", p, err)
		}
		pi := pageImage{}

		mb, err := xt.DereferenceArray(d["MediaBox"])
		if err != nil || len(mb) != 4 {
			t.Fatalf("page %d: no MediaBox (%v)", p, err)
		}
		var v [4]float64
		for i := range v {
			f, ok := mb[i].(types.Float)
			if ok {
				v[i] = f.Value()
				continue
			}
			n, ok := mb[i].(types.Integer)
			if !ok {
				t.Fatalf("page %d: MediaBox[%d] is %T", p, i, mb[i])
			}
			v[i] = float64(n.Value())
		}
		pi.box = *types.NewRectangle(v[0], v[1], v[2], v[3])

		res, err := xt.DereferenceDict(d["Resources"])
		if err != nil {
			t.Fatalf("page %d resources: %v", p, err)
		}
		xo, err := xt.DereferenceDict(res["XObject"])
		if err != nil {
			t.Fatalf("page %d xobjects: %v", p, err)
		}
		for _, o := range xo {
			sd, _, err := xt.DereferenceStreamDict(o)
			if err != nil || sd == nil {
				continue
			}
			if name, ok := sd.Dict["Filter"].(types.Name); ok {
				pi.filter = name.Value()
			}
			switch cs := sd.Dict["ColorSpace"].(type) {
			case types.Name:
				pi.colorSpace = cs.Value()
			case types.Array:
				if len(cs) == 2 {
					if n, ok := cs[0].(types.Name); ok {
						pi.colorSpace = n.Value()
					}
					if ref, ok := cs[1].(types.IndirectRef); ok {
						pi.iccObject = ref.ObjectNumber.Value()
					}
					iccSD, _, err := xt.DereferenceStreamDict(cs[1])
					if err == nil && iccSD != nil {
						if err := iccSD.Decode(); err == nil {
							pi.icc = iccSD.Content
						}
						if n := iccSD.IntEntry("N"); n != nil {
							pi.components = *n
						}
					}
				}
			}
			break
		}
		out = append(out, pi)
	}
	return out
}

func convertOnePage(t *testing.T, page []byte, name string, prof Profile) []pageImage {
	t.Helper()
	dir := t.TempDir()
	writeBytes(t, filepath.Join(dir, "src", "Vol01", name), page)

	plan, err := Scan(context.Background(), filepath.Join(dir, "src"))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	plan.Output = filepath.Join(dir, "out")
	plan.SelectAll()
	res, err := Convert(context.Background(), plan, Options{Profile: prof})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(res.Volumes) != 1 {
		t.Fatalf("expected one volume, got %d", len(res.Volumes))
	}
	return readPageImages(t, res.Volumes[0].Path)
}

// ── ICC ──────────────────────────────────────────────────────────────────────

// A colour-managed scan carries an ICC profile. Dropping it changes how every
// page is rendered, so the profile has to reach the PDF intact.
func TestICCProfileReachesThePDF(t *testing.T) {
	profile := iccProfile("GRAY", 588)
	page := withICC(t, jpegBytes(t, 120, 160), profile)

	imgs := convertOnePage(t, page, "001.jpg", ProfileOriginal)
	if len(imgs) != 1 {
		t.Fatalf("expected one page, got %d", len(imgs))
	}
	got := imgs[0]

	if got.colorSpace != "ICCBased" {
		t.Errorf("colour space is %q, want ICCBased — the profile was dropped", got.colorSpace)
	}
	if !bytes.Equal(got.icc, profile) {
		t.Errorf("embedded profile is %d bytes, source profile is %d — not byte-identical",
			len(got.icc), len(profile))
	}
	if got.components != 1 {
		t.Errorf("/N is %d, want 1 for a greyscale page", got.components)
	}
	if got.filter != "DCTDecode" {
		t.Errorf("filter is %q, want DCTDecode — the page stopped being a passthrough", got.filter)
	}
}

// A page with no profile must not grow one. An invented profile is worse than
// none: it tells a reader to colour-manage pixels that were never managed.
func TestPageWithoutAProfileStaysDeviceColour(t *testing.T) {
	imgs := convertOnePage(t, jpegBytes(t, 120, 160), "001.jpg", ProfileOriginal)
	if imgs[0].colorSpace != "DeviceGray" {
		t.Errorf("colour space is %q, want DeviceGray", imgs[0].colorSpace)
	}
}

// A three-component profile on a one-component image would be read as an
// instruction to interpret grey values as colour. Dropping the profile loses
// information; attaching the wrong one corrupts the page.
func TestProfileWithTheWrongComponentCountIsNotAttached(t *testing.T) {
	page := withICC(t, jpegBytes(t, 120, 160), iccProfile("RGB ", 300))
	imgs := convertOnePage(t, page, "001.jpg", ProfileOriginal)
	if imgs[0].colorSpace != "DeviceGray" {
		t.Errorf("colour space is %q, want DeviceGray — an RGB profile was attached to a grey page",
			imgs[0].colorSpace)
	}
}

// ── page geometry ────────────────────────────────────────────────────────────

func approx(a, b float64) bool { return math.Abs(a-b) < 0.01 }

// The original tool assumed 96 DPI for an image that declares no resolution,
// and the owner's reference PDFs were produced that way. A page box is a
// physical size, so changing the convention changes every page's size on a
// device that honours it.
func TestPageBoxUsesNinetySixDPIWhenTheImageDeclaresNone(t *testing.T) {
	imgs := convertOnePage(t, jpegBytes(t, 800, 1000), "001.jpg", ProfileOriginal)
	box := imgs[0].box
	if !approx(box.Width(), 600) || !approx(box.Height(), 750) {
		t.Errorf("page box is %.2f x %.2f pt, want 600.00 x 750.00 (800x1000 px at 96 DPI)",
			box.Width(), box.Height())
	}
}

// When the page says what resolution it was scanned at, that is better
// information than any default.
func TestPageBoxHonoursADeclaredResolution(t *testing.T) {
	page := withDensity(t, jpegBytes(t, 600, 900), 1 /* dots per inch */, 300, 300)
	imgs := convertOnePage(t, page, "001.jpg", ProfileOriginal)
	box := imgs[0].box
	if !approx(box.Width(), 144) || !approx(box.Height(), 216) {
		t.Errorf("page box is %.2f x %.2f pt, want 144.00 x 216.00 (600x900 px at 300 DPI)",
			box.Width(), box.Height())
	}
}

// Dots per centimetre is the other JFIF unit, and ignoring it would make a
// page roughly two and a half times too large.
func TestPageBoxHonoursDotsPerCentimetre(t *testing.T) {
	page := withDensity(t, jpegBytes(t, 400, 400), 2 /* dots per cm */, 100, 100)
	imgs := convertOnePage(t, page, "001.jpg", ProfileOriginal)
	box := imgs[0].box
	// 100 dots/cm = 254 DPI.
	want := 400 * 72 / 254.0
	if !approx(box.Width(), want) {
		t.Errorf("page box width is %.2f pt, want %.2f (400 px at 100 dots/cm)", box.Width(), want)
	}
}

// Aspect ratio is what a reader actually sees once it fits the page to the
// screen. It must survive whatever the resolution convention is.
func TestPageBoxKeepsTheSourceAspectRatio(t *testing.T) {
	imgs := convertOnePage(t, jpegBytes(t, 800, 1200), "001.jpg", ProfileOriginal)
	box := imgs[0].box
	if !approx(box.Height()/box.Width(), 1.5) {
		t.Errorf("aspect ratio is %.4f, want 1.5000", box.Height()/box.Width())
	}
}

// ── colour profile scenarios ─────────────────────────────────────────────────

// jpegRGBBytes encodes a colour page, so the three-component path is exercised
// by something other than a greyscale image with an RGB profile bolted on.
func jpegRGBBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pngWithICC builds a PNG carrying its profile in an iCCP chunk, which is
// where a colour-managed PNG keeps it.
func pngWithICC(t *testing.T, w, h int, profile []byte) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 160, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()

	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, err := zw.Write(profile); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	body := append([]byte("icc\x00\x00"), z.Bytes()...)
	chunk := make([]byte, 0, len(body)+12)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(body)))
	chunk = append(chunk, []byte("iCCP")...)
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:4+4+len(body)]))

	// Straight after the header chunk, which is where iCCP has to live.
	const afterIHDR = 8 + 25
	out := make([]byte, 0, len(raw)+len(chunk))
	out = append(out, raw[:afterIHDR]...)
	out = append(out, chunk...)
	out = append(out, raw[afterIHDR:]...)
	return out
}

// A colour scan carries a three-component profile, and it has to arrive the
// same way a greyscale one does.
func TestRGBProfileReachesThePDF(t *testing.T) {
	profile := iccProfile("RGB ", 1024)
	imgs := convertOnePage(t, withICC(t, jpegRGBBytes(t, 160, 200), profile), "001.jpg", ProfileOriginal)

	if imgs[0].colorSpace != "ICCBased" {
		t.Fatalf("colour space is %q, want ICCBased", imgs[0].colorSpace)
	}
	if !bytes.Equal(imgs[0].icc, profile) {
		t.Errorf("profile is %d bytes, source profile is %d", len(imgs[0].icc), len(profile))
	}
	if imgs[0].components != 3 {
		t.Errorf("/N is %d, want 3 for a colour page", imgs[0].components)
	}
}

// A PNG keeps its profile in a compressed chunk rather than a marker segment.
func TestProfileInAPNGReachesThePDF(t *testing.T) {
	profile := iccProfile("RGB ", 700)
	imgs := convertOnePage(t, pngWithICC(t, 120, 150, profile), "001.png", ProfileOriginal)

	if imgs[0].colorSpace != "ICCBased" {
		t.Fatalf("colour space is %q, want ICCBased — the iCCP chunk was not read", imgs[0].colorSpace)
	}
	if !bytes.Equal(imgs[0].icc, profile) {
		t.Errorf("profile is %d bytes, source profile is %d", len(imgs[0].icc), len(profile))
	}
}

// Every page of a scan carries the same profile. Embedding it once per page
// would add its size seventy-odd times to a volume for nothing — some profiles
// run to hundreds of kilobytes.
func TestOneProfileIsEmbeddedOnceForTheWholeVolume(t *testing.T) {
	profile := iccProfile("GRAY", 4096)
	dir := t.TempDir()
	for i := 1; i <= 5; i++ {
		writeBytes(t, filepath.Join(dir, "src", "Vol01", pad3(i)+".jpg"),
			withICC(t, jpegBytes(t, 100+i, 140), profile))
	}

	plan, err := Scan(context.Background(), filepath.Join(dir, "src"))
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = filepath.Join(dir, "out")
	plan.SelectAll()
	res, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err != nil {
		t.Fatal(err)
	}

	imgs := readPageImages(t, res.Volumes[0].Path)
	if len(imgs) != 5 {
		t.Fatalf("expected 5 pages, got %d", len(imgs))
	}
	first := imgs[0].iccObject
	if first == 0 {
		t.Fatal("no profile object on the first page")
	}
	for i, im := range imgs {
		if im.iccObject != first {
			t.Errorf("page %d points at profile object %d, page 1 at %d — the profile was copied per page",
				i+1, im.iccObject, first)
		}
		if !bytes.Equal(im.icc, profile) {
			t.Errorf("page %d: profile is %d bytes, want %d", i+1, len(im.icc), len(profile))
		}
	}

	// The profile bytes do still appear once per page in the file, inside
	// each embedded JPEG's own APP2 segment. That is the source data, passed
	// through untouched, and removing it would break the guarantee that an
	// untouched page is byte-identical. What this test is about is the PDF
	// object we add: one, shared, rather than one per page.
}

// Two different profiles in one volume must stay apart: sharing by accident
// would give half the pages the wrong colour management.
func TestDifferentProfilesAreNotMerged(t *testing.T) {
	grey := iccProfile("GRAY", 600)
	other := iccProfile("GRAY", 900)
	dir := t.TempDir()
	writeBytes(t, filepath.Join(dir, "src", "Vol01", "001.jpg"), withICC(t, jpegBytes(t, 100, 140), grey))
	writeBytes(t, filepath.Join(dir, "src", "Vol01", "002.jpg"), withICC(t, jpegBytes(t, 100, 140), other))
	writeBytes(t, filepath.Join(dir, "src", "Vol01", "003.jpg"), withICC(t, jpegBytes(t, 100, 140), grey))

	plan, err := Scan(context.Background(), filepath.Join(dir, "src"))
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = filepath.Join(dir, "out")
	plan.SelectAll()
	res, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err != nil {
		t.Fatal(err)
	}

	imgs := readPageImages(t, res.Volumes[0].Path)
	if len(imgs) != 3 {
		t.Fatalf("expected 3 pages, got %d", len(imgs))
	}
	if !bytes.Equal(imgs[0].icc, grey) || !bytes.Equal(imgs[2].icc, grey) {
		t.Error("pages 1 and 3 should carry the first profile")
	}
	if !bytes.Equal(imgs[1].icc, other) {
		t.Error("page 2 should carry its own profile")
	}
	if imgs[0].iccObject != imgs[2].iccObject {
		t.Error("pages sharing a profile should share its object")
	}
	if imgs[0].iccObject == imgs[1].iccObject {
		t.Error("pages with different profiles share an object — one of them is wrong")
	}
}

// A profile is per volume, not per run: two volumes are separate documents.
func TestProfilesDoNotLeakBetweenVolumes(t *testing.T) {
	a := iccProfile("GRAY", 500)
	b := iccProfile("GRAY", 800)
	dir := t.TempDir()
	writeBytes(t, filepath.Join(dir, "src", "Vol01", "001.jpg"), withICC(t, jpegBytes(t, 100, 140), a))
	writeBytes(t, filepath.Join(dir, "src", "Vol02", "001.jpg"), withICC(t, jpegBytes(t, 100, 140), b))

	plan, err := Scan(context.Background(), filepath.Join(dir, "src"))
	if err != nil {
		t.Fatal(err)
	}
	plan.Output = filepath.Join(dir, "out")
	plan.SelectAll()
	res, err := Convert(context.Background(), plan, Options{Profile: ProfileOriginal})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Volumes) != 2 {
		t.Fatalf("expected 2 volumes, got %d", len(res.Volumes))
	}
	for i, want := range [][]byte{a, b} {
		imgs := readPageImages(t, res.Volumes[i].Path)
		if !bytes.Equal(imgs[0].icc, want) {
			t.Errorf("volume %d carries a %d-byte profile, want %d bytes",
				i+1, len(imgs[0].icc), len(want))
		}
	}
}

// Re-encoding to greyscale drops a three-component profile rather than
// carrying a wrong one, and says nothing about colour it no longer has.
func TestLossyGreyConversionDropsAColourProfile(t *testing.T) {
	profile := iccProfile("RGB ", 900)
	page := withICC(t, jpegBytes(t, 400, 560), profile) // greyscale pixels, colour profile
	imgs := convertOnePage(t, page, "001.jpg", ProfileCompact)
	if imgs[0].colorSpace == "ICCBased" {
		t.Error("a three-component profile survived onto a one-component page")
	}
}
