package core

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// defaultDPI is the resolution assumed for an image that declares none. It is
// the convention the original tool inherited from img2pdf, and the owner's
// reference PDFs were produced with it: a page box is a physical size, so
// changing the assumption changes the size of every page on a device that
// honours it.
const defaultDPI = 96.0

// pointsPerInch is the PDF user-space unit.
const pointsPerInch = 72.0

// partialSuffix marks a PDF that is still being written. The finished file
// only ever appears through a rename, so a reader never sees a partial one.
const partialSuffix = ".partial"

// encodedPage is one finished page on its way into the PDF: the bytes that
// will be embedded, plus what the *source* page said about itself. Geometry
// and colour management describe the page, not the encoding, so they survive
// a profile re-encoding the pixels.
type encodedPage struct {
	data []byte
	// icc is the colour profile the source page carried, if any.
	icc []byte
	// widthPt and heightPt are the physical page size in PDF points.
	widthPt, heightPt float64
}

// writePDF assembles the pages and moves the finished file into place. The
// rename is the last step, so a reader never sees a partial PDF and a crash
// cannot leave a zero-byte file that looks like a result.
//
// The document is built page by page rather than through api.ImportImages,
// for two reasons that both have to happen while the page is being created:
// an ICC profile has to be attached to the image object, and the page box has
// to come from the source resolution instead of pdfcpu's fixed assumption
// that one pixel is one point. Doing either afterwards would mean reading the
// whole PDF back and writing it again.
func writePDF(ctx context.Context, dst string, pages []encodedPage) error {
	tmp := dst + partialSuffix
	defer os.Remove(tmp)

	f, err := os.Create(tmp)
	if err != nil {
		return err
	}

	if err := buildPDF(ctx, f, pages); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func buildPDF(ctx context.Context, w io.Writer, pages []encodedPage) error {
	conf := model.NewDefaultConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	imp := pdfcpu.DefaultImportConfig()

	pctx, err := pdfcpu.CreateContextWithXRefTable(conf, imp.PageDim)
	if err != nil {
		return fmt.Errorf("create pdf context: %w", err)
	}
	parent, err := pctx.Pages()
	if err != nil || parent == nil {
		return fmt.Errorf("access page tree: %w", err)
	}
	pagesDict, err := pctx.DereferenceDict(*parent)
	if err != nil || pagesDict == nil {
		return fmt.Errorf("dereference page tree: %w", err)
	}

	// Every page of a scan tends to carry the same profile, and some profiles
	// run to hundreds of kilobytes. One object per distinct profile, shared by
	// every page that uses it.
	profiles := map[string]*types.IndirectRef{}

	for i := range pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := appendImagePage(pctx, parent, pagesDict, pages[i], profiles); err != nil {
			return fmt.Errorf("page %d: %w", i+1, err)
		}
		// The context holds the page's bytes now. Releasing the caller's
		// reference as we go keeps the overlap to one page rather than one
		// volume.
		pages[i].data = nil
	}
	if pctx.PageCount == 0 {
		return errors.New("no pages were added")
	}
	return api.Write(ctx, pctx, w, conf)
}

// appendImagePage embeds one image and gives it a page of its own. An image
// file that holds several frames yields several pages, which is what pdfcpu's
// own importer does and what keeps a multi-page TIFF intact.
func appendImagePage(pctx *model.Context, parent *types.IndirectRef, pagesDict types.Dict, pg encodedPage, profiles map[string]*types.IndirectRef) error {
	xt := pctx.XRefTable

	resources, err := model.CreateImageResources(xt, bytes.NewReader(pg.data), false, false)
	if err != nil {
		return fmt.Errorf("embed image: %w", err)
	}
	if len(resources) == 0 {
		return errors.New("embed image: no image found")
	}

	for _, res := range resources {
		if res.Res.IndRef == nil {
			return errors.New("embed image: missing object reference")
		}
		if len(pg.icc) > 0 {
			if err := attachICC(xt, *res.Res.IndRef, pg.icc, profiles); err != nil {
				return fmt.Errorf("attach colour profile: %w", err)
			}
		}

		// The page box is the physical size of the page. It falls back to the
		// embedded pixel count only when the source told us nothing, which
		// cannot happen through encodePage but can through a direct call.
		wPt, hPt := pg.widthPt, pg.heightPt
		if wPt <= 0 || hPt <= 0 {
			wPt, hPt = pageBox(res.Width, res.Height, defaultDPI, defaultDPI)
		}
		box := types.RectForDim(wPt, hPt)

		// The image fills the page exactly: no margins, no scaling decisions,
		// nothing between the scan and the reader.
		content := fmt.Sprintf("q %f 0 0 %f 0 0 cm /%s Do Q", box.Width(), box.Height(), res.Res.ID)
		sd, err := xt.NewStreamDictForBuf([]byte(content))
		if err != nil {
			return fmt.Errorf("create content stream: %w", err)
		}
		if err := sd.Encode(); err != nil {
			return fmt.Errorf("encode content stream: %w", err)
		}
		contents, err := xt.IndRefForNewObject(*sd)
		if err != nil {
			return fmt.Errorf("create content object: %w", err)
		}

		resDict, err := xt.IndRefForNewObject(types.Dict(map[string]types.Object{
			"ProcSet": types.NewNameArray("PDF", "Text", "ImageB", "ImageC", "ImageI"),
			"XObject": types.Dict(map[string]types.Object{res.Res.ID: *res.Res.IndRef}),
		}))
		if err != nil {
			return fmt.Errorf("create resource dictionary: %w", err)
		}

		pageRef, err := xt.IndRefForNewObject(types.Dict(map[string]types.Object{
			"Type":      types.Name("Page"),
			"Parent":    *parent,
			"MediaBox":  box.Array(),
			"Resources": *resDict,
			"Contents":  *contents,
		}))
		if err != nil {
			return fmt.Errorf("create page object: %w", err)
		}
		if err := pctx.SetValid(*pageRef); err != nil {
			return fmt.Errorf("mark page valid: %w", err)
		}
		if err := model.AppendPageTree(pageRef, 1, pagesDict); err != nil {
			return fmt.Errorf("append to page tree: %w", err)
		}
		pctx.PageCount++
	}
	return nil
}

// pageBox converts pixels at a known resolution into PDF points.
func pageBox(wPx, hPx int, dpiX, dpiY float64) (wPt, hPt float64) {
	if dpiX <= 0 {
		dpiX = defaultDPI
	}
	if dpiY <= 0 {
		dpiY = defaultDPI
	}
	return float64(wPx) * pointsPerInch / dpiX, float64(hPx) * pointsPerInch / dpiY
}

// ── colour profiles ──────────────────────────────────────────────────────────

// attachICC replaces an image's device colour space with the profile the
// source page carried, so a colour-managed scan is rendered the way it was
// scanned. pdfcpu's import drops the profile; nothing else does.
//
// The profile is attached only when it describes the same number of components
// the image actually has. A profile that disagrees is not a partial loss, it
// is a wrong instruction: three-component colour management applied to grey
// values renders the page wrong rather than merely unmanaged.
func attachICC(xt *model.XRefTable, imgRef types.IndirectRef, profile []byte, profiles map[string]*types.IndirectRef) error {
	sd, _, err := xt.DereferenceStreamDict(imgRef)
	if err != nil {
		return err
	}
	if sd == nil {
		return nil
	}
	name, ok := sd.Dict["ColorSpace"].(types.Name)
	if !ok {
		return nil // indexed, or already profiled — leave it alone
	}
	n := deviceComponents(name.Value())
	if n == 0 || n != iccComponents(profile) {
		return nil
	}

	// The component count is part of the key: the same bytes attached to a
	// greyscale and to a colour image would need different /N.
	key := strconv.Itoa(n) + ":" + string(sha256Sum(profile))
	ref, ok := profiles[key]
	if !ok {
		iccSD, err := xt.NewStreamDictForBuf(profile)
		if err != nil {
			return err
		}
		iccSD.InsertInt("N", n)
		if err := iccSD.Encode(); err != nil {
			return err
		}
		ref, err = xt.IndRefForNewObject(*iccSD)
		if err != nil {
			return err
		}
		profiles[key] = ref
	}
	sd.Dict["ColorSpace"] = types.Array{types.Name("ICCBased"), *ref}
	return nil
}

// sha256Sum identifies a profile by its content, so two pages carrying the
// same profile share one object without comparing kilobytes each time.
func sha256Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}

// deviceComponents maps a PDF device colour space to its component count.
func deviceComponents(cs string) int {
	switch cs {
	case "DeviceGray":
		return 1
	case "DeviceRGB":
		return 3
	case "DeviceCMYK":
		return 4
	}
	return 0
}

// iccComponents reads the data colour space out of an ICC profile header.
// Bytes 16..20 carry it, and the header is 128 bytes, so anything shorter is
// not a profile.
func iccComponents(profile []byte) int {
	if len(profile) < 128 {
		return 0
	}
	switch string(profile[16:20]) {
	case "GRAY":
		return 1
	case "RGB ", "YCbr", "Yxy ", "Lab ", "Luv ", "3CLR":
		return 3
	case "CMYK", "4CLR":
		return 4
	}
	return 0
}

// extractICC returns the colour profile the source image carries, or nil.
func extractICC(raw []byte) []byte {
	switch {
	case len(raw) > 3 && raw[0] == 0xFF && raw[1] == 0xD8:
		return jpegICC(raw)
	case len(raw) > 8 && string(raw[1:4]) == "PNG":
		return pngICC(raw)
	}
	return nil
}

// pngICC reads the iCCP chunk: a profile name, a compression-method byte that
// is always zero, and the zlib-compressed profile.
func pngICC(png []byte) []byte {
	const sig = 8
	i := sig
	for i+8 <= len(png) {
		length := int(binary.BigEndian.Uint32(png[i : i+4]))
		if length < 0 || i+12+length > len(png) {
			return nil
		}
		typ := string(png[i+4 : i+8])
		body := png[i+8 : i+8+length]
		if typ == "iCCP" {
			j := bytes.IndexByte(body, 0)
			if j < 0 || j+2 > len(body) || body[j+1] != 0 {
				return nil
			}
			zr, err := zlib.NewReader(bytes.NewReader(body[j+2:]))
			if err != nil {
				return nil
			}
			defer zr.Close()
			// A profile is tens of kilobytes; the cap is there so a crafted
			// file cannot ask us to decompress without limit.
			out, err := io.ReadAll(io.LimitReader(zr, 16<<20))
			if err != nil {
				return nil
			}
			return out
		}
		if typ == "IDAT" || typ == "IEND" {
			return nil
		}
		i += 12 + length
	}
	return nil
}

// jpegICC pulls the ICC profile out of a JPEG's APP2 segments. A profile
// larger than a segment is split across several markers, each carrying its
// chunk index, and has to be reassembled in order.
func jpegICC(jpg []byte) []byte {
	const tag = "ICC_PROFILE\x00"
	chunks := map[byte][]byte{}
	var total byte

	forEachJPEGSegment(jpg, func(marker byte, seg []byte) bool {
		if marker != 0xE2 || len(seg) <= len(tag)+2 || string(seg[:len(tag)]) != tag {
			return true
		}
		idx, count := seg[len(tag)], seg[len(tag)+1]
		chunks[idx] = seg[len(tag)+2:]
		total = count
		return true
	})

	if total == 0 {
		return nil
	}
	var out bytes.Buffer
	for n := byte(1); n <= total; n++ {
		c, ok := chunks[n]
		if !ok {
			return nil // a gap means we would be assembling a corrupt profile
		}
		out.Write(c)
	}
	return out.Bytes()
}

// ── source resolution ────────────────────────────────────────────────────────

// sourceDPI reports what the image says about its own resolution, in dots per
// inch. It returns zeroes when the image says nothing, which is the common
// case for manga scans and is what the default is for.
func sourceDPI(raw []byte) (x, y float64) {
	switch {
	case len(raw) > 3 && raw[0] == 0xFF && raw[1] == 0xD8:
		return jpegDPI(raw)
	case len(raw) > 8 && string(raw[1:4]) == "PNG":
		return pngDPI(raw)
	}
	return 0, 0
}

// jpegDPI reads the JFIF APP0 density fields. Units 0 means the numbers are a
// pixel aspect ratio and carry no resolution at all — the case for every page
// in the owner's corpus.
func jpegDPI(jpg []byte) (x, y float64) {
	forEachJPEGSegment(jpg, func(marker byte, seg []byte) bool {
		if marker != 0xE0 || len(seg) < 12 || string(seg[:5]) != "JFIF\x00" {
			return true
		}
		units := seg[7]
		dx := float64(binary.BigEndian.Uint16(seg[8:10]))
		dy := float64(binary.BigEndian.Uint16(seg[10:12]))
		if dx <= 0 || dy <= 0 {
			return false
		}
		switch units {
		case 1: // dots per inch
			x, y = dx, dy
		case 2: // dots per centimetre
			x, y = dx*2.54, dy*2.54
		}
		return false
	})
	return x, y
}

// pngDPI reads the pHYs chunk, which states pixels per metre when its unit
// byte is 1 and an aspect ratio otherwise.
func pngDPI(png []byte) (x, y float64) {
	const sig = 8
	i := sig
	for i+8 <= len(png) {
		length := int(binary.BigEndian.Uint32(png[i : i+4]))
		if length < 0 || i+12+length > len(png) {
			return 0, 0
		}
		typ := string(png[i+4 : i+8])
		body := png[i+8 : i+8+length]
		if typ == "pHYs" && length == 9 {
			if body[8] != 1 {
				return 0, 0
			}
			ppmX := float64(binary.BigEndian.Uint32(body[0:4]))
			ppmY := float64(binary.BigEndian.Uint32(body[4:8]))
			return ppmX * 0.0254, ppmY * 0.0254
		}
		if typ == "IDAT" || typ == "IEND" {
			return 0, 0
		}
		i += 12 + length
	}
	return 0, 0
}

// forEachJPEGSegment walks the marker segments before the scan data, calling
// fn with each segment's payload. Returning false stops the walk.
func forEachJPEGSegment(jpg []byte, fn func(marker byte, seg []byte) bool) {
	i := 2
	for i+4 <= len(jpg) {
		if jpg[i] != 0xFF {
			return
		}
		marker := jpg[i+1]
		// Standalone markers carry no length field.
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i += 2
			continue
		}
		if marker == 0xDA || marker == 0xD9 {
			return // start of scan: no more metadata
		}
		segLen := int(binary.BigEndian.Uint16(jpg[i+2 : i+4]))
		if segLen < 2 || i+2+segLen > len(jpg) {
			return
		}
		if !fn(marker, jpg[i+4:i+2+segLen]) {
			return
		}
		i += 2 + segLen
	}
}
