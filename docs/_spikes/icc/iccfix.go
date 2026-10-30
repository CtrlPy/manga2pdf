// Proves that an ICC profile dropped by pdfcpu's image import can be restored
// afterwards, using only pdfcpu's own public object model.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// extractICC pulls the ICC profile out of a JPEG's APP2 segments.
// The profile may be split across several markers; they carry chunk indices.
func extractICC(jpeg []byte) []byte {
	const tag = "ICC_PROFILE\x00"
	var chunks = map[byte][]byte{}
	var total byte
	i := 2
	for i+4 <= len(jpeg) {
		if jpeg[i] != 0xFF {
			break
		}
		marker := jpeg[i+1]
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD9) {
			i += 2
			continue
		}
		if i+4 > len(jpeg) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(jpeg[i+2 : i+4]))
		seg := jpeg[i+4 : i+2+segLen]
		if marker == 0xE2 && len(seg) > len(tag)+2 && string(seg[:len(tag)]) == tag {
			idx, cnt := seg[len(tag)], seg[len(tag)+1]
			chunks[idx] = seg[len(tag)+2:]
			total = cnt
		}
		if marker == 0xDA { // start of scan: no more metadata
			break
		}
		i += 2 + segLen
	}
	if total == 0 {
		return nil
	}
	var out bytes.Buffer
	for n := byte(1); n <= total; n++ {
		out.Write(chunks[n])
	}
	return out.Bytes()
}

// componentsFor maps a PDF device colorspace name to ICC component count.
func componentsFor(cs string) int {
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

func main() {
	pdfPath, srcJPEG := os.Args[1], os.Args[2]
	icc := extractICC(mustRead(srcJPEG))
	if icc == nil {
		fmt.Println("source JPEG carries no ICC profile — nothing to restore")
		return
	}
	fmt.Printf("extracted ICC profile from source: %d bytes\n", len(icc))

	ctx, err := api.ReadContextFile(context.Background(), pdfPath)
	check(err)
	xt := ctx.XRefTable

	patched := 0
	for p := 1; p <= ctx.PageCount; p++ {
		d, _, _, err := xt.PageDict(context.Background(), p, false)
		check(err)
		res, err := xt.DereferenceDict(d["Resources"])
		check(err)
		xo, err := xt.DereferenceDict(res["XObject"])
		check(err)
		for name, o := range xo {
			sd, _, err := xt.DereferenceStreamDict(o)
			if err != nil || sd == nil {
				continue
			}
			csName, found := sd.Dict["ColorSpace"].(types.Name)
			if !found {
				continue
			}
			n := componentsFor(csName.Value())
			if n == 0 {
				continue
			}
			// build the ICCBased stream
			iccSD, err := xt.NewStreamDictForBuf(icc)
			check(err)
			iccSD.InsertInt("N", n)
			check(iccSD.Encode())
			ref, err := xt.IndRefForNewObject(*iccSD)
			check(err)
			sd.Dict["ColorSpace"] = types.Array{types.Name("ICCBased"), *ref}
			patched++
			_ = name
		}
	}
	out := pdfPath[:len(pdfPath)-4] + "_icc.pdf"
	check(api.WriteContextFile(context.Background(), ctx, out))
	fmt.Printf("patched %d image XObject(s); wrote %s\n", patched, out)
}

func mustRead(p string) []byte { b, err := os.ReadFile(p); check(err); return b }
func check(err error) {
	if err != nil {
		fmt.Println("ERROR:", err)
		os.Exit(1)
	}
}

var _ = model.NewDefaultConfiguration
