// Command icon draws the tque server icon and writes it as an ICO file and
// as Windows resource objects (.syso) that the Go linker embeds in
// tque-server.exe, so that Explorer, the installer and Installed apps show
// it. Run from the repository root:
//
//	go run ./scripts/icon
//
// It writes cmd/tque-server/tque.ico and
// cmd/tque-server/rsrc_windows_{amd64,arm64}.syso. With -preview FILE it
// also writes a 256x256 PNG for viewing.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

// Sizes stored in the ICO. 256 is stored as PNG, the others as 32-bit DIBs.
var sizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

func main() {
	out := flag.String("dir", filepath.Join("cmd", "tque-server"), "output folder")
	preview := flag.String("preview", "", "also write a 256x256 PNG here")
	flag.Parse()
	if err := run(*out, *preview); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir, preview string) error {
	var imgs []*image.NRGBA
	for _, n := range sizes {
		imgs = append(imgs, draw(n))
	}
	ico, entries, err := encodeICO(imgs)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "tque.ico"), ico, 0o644); err != nil {
		return err
	}
	for _, m := range []struct {
		arch    string
		machine uint16
		reloc   uint16
	}{
		// IMAGE_FILE_MACHINE_* and the ADDR32NB (image-relative) relocation.
		{"amd64", 0x8664, 0x0003},
		{"arm64", 0xaa64, 0x0002},
	} {
		obj := coff(m.machine, m.reloc, entries)
		if err := os.WriteFile(filepath.Join(dir, "rsrc_windows_"+m.arch+".syso"), obj, 0o644); err != nil {
			return err
		}
	}
	if preview != "" {
		var b bytes.Buffer
		if err := png.Encode(&b, imgs[len(imgs)-1]); err != nil {
			return err
		}
		return os.WriteFile(preview, b.Bytes(), 0o644)
	}
	return nil
}

// draw renders the icon at n x n pixels: a teal rounded square with the
// white letters Tq. Each pixel samples 8x8 points for smooth edges.
func draw(n int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	const ss = 8
	bg := [3]float64{0x0f, 0x76, 0x6e}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var bgCov, fgCov float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(x) + (float64(sx)+0.5)/ss) / float64(n)
					v := (float64(y) + (float64(sy)+0.5)/ss) / float64(n)
					if roundRect(u, v, 0.02, 0.02, 0.98, 0.98, 0.2) <= 0 {
						bgCov++
						if mark(u, v) {
							fgCov++
						}
					}
				}
			}
			bgCov /= ss * ss
			fgCov /= ss * ss
			if bgCov == 0 {
				continue
			}
			// White over teal, weighted by coverage inside the square.
			t := fgCov / bgCov
			c := func(i int) uint8 { return uint8(math.Round(bg[i]*(1-t) + 255*t)) }
			img.SetNRGBA(x, y, color.NRGBA{c(0), c(1), c(2), uint8(math.Round(255 * bgCov))})
		}
	}
	return img
}

// mark reports whether (u, v) in the unit square is on the white letters
// "Tq": a capital T and a lowercase q with its descender.
func mark(u, v float64) bool {
	const w = 0.06 // half stroke width
	// T: a top bar and a stem down to the baseline (0.66).
	if segment(u, v, 0.12, 0.22, 0.46, 0.22) <= w || segment(u, v, 0.29, 0.22, 0.29, 0.66) <= w {
		return true
	}
	// q: a round bowl between the x-height and the baseline, and a stem
	// on its right down to the descender.
	const cx, cy, r = 0.63, 0.52, 0.14
	if math.Abs(math.Hypot(u-cx, v-cy)-r) <= w {
		return true
	}
	return segment(u, v, 0.77, 0.38, 0.77, 0.84) <= w
}

// segment is the distance from (u, v) to the segment (x1, y1)-(x2, y2).
func segment(u, v, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	t := ((u-x1)*dx + (v-y1)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(u-(x1+t*dx), v-(y1+t*dy))
}

// roundRect is the signed distance to a rounded rectangle (negative inside).
func roundRect(u, v, x0, y0, x1, y1, r float64) float64 {
	cx, cy := (x0+x1)/2, (y0+y1)/2
	hx, hy := (x1-x0)/2-r, (y1-y0)/2-r
	qx, qy := math.Abs(u-cx)-hx, math.Abs(v-cy)-hy
	out := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	return out + math.Min(math.Max(qx, qy), 0) - r
}

// entry is one image of the icon, as stored in RT_ICON.
type entry struct {
	n    int
	data []byte
}

// encodeICO returns the ICO file and its images.
func encodeICO(imgs []*image.NRGBA) ([]byte, []entry, error) {
	var entries []entry
	for _, img := range imgs {
		n := img.Rect.Dx()
		var data []byte
		if n >= 256 {
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				return nil, nil, err
			}
			data = b.Bytes()
		} else {
			data = dib(img)
		}
		entries = append(entries, entry{n, data})
	}
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	w(uint16(0))
	w(uint16(1)) // icon
	w(uint16(len(entries)))
	off := 6 + 16*len(entries)
	for _, e := range entries {
		w(dirEntry(e))
		w(uint32(off))
		off += len(e.data)
	}
	for _, e := range entries {
		b.Write(e.data)
	}
	return b.Bytes(), entries, nil
}

// iconDir is the part of an ICONDIRENTRY shared with GRPICONDIRENTRY.
type iconDir struct {
	W, H, Colors, Reserved byte
	Planes, BitCount       uint16
	Size                   uint32
}

func dirEntry(e entry) iconDir {
	s := byte(e.n)
	if e.n >= 256 {
		s = 0
	}
	return iconDir{W: s, H: s, Planes: 1, BitCount: 32, Size: uint32(len(e.data))}
}

// dib encodes a 32-bit bottom-up BITMAPINFOHEADER image with an AND mask.
func dib(img *image.NRGBA) []byte {
	n := img.Rect.Dx()
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	maskRow := (n + 31) / 32 * 4
	w(uint32(40))
	w(int32(n))
	w(int32(2 * n)) // XOR and AND bitmaps
	w(uint16(1))
	w(uint16(32))
	w(uint32(0))
	w(uint32(n*n*4 + maskRow*n))
	w([4]uint32{})
	for y := n - 1; y >= 0; y-- {
		for x := 0; x < n; x++ {
			c := img.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	for y := n - 1; y >= 0; y-- {
		row := make([]byte, maskRow)
		for x := 0; x < n; x++ {
			if img.NRGBAAt(x, y).A == 0 {
				row[x/8] |= 0x80 >> (x % 8)
			}
		}
		b.Write(row)
	}
	return b.Bytes()
}

// coff builds an object file with one .rsrc section holding RT_ICON
// entries (IDs 1..n) and RT_GROUP_ICON 1, which the linker copies into
// the executable's resources. Data entries point into the section through
// image-relative relocations.
func coff(machine, reloc uint16, entries []entry) []byte {
	const (
		rtIcon      = 3
		rtGroupIcon = 14
		langEnUS    = 0x0409
	)
	// Group icon data (GRPICONDIR): like the ICO header, with resource IDs.
	var grp bytes.Buffer
	gw := func(v any) { binary.Write(&grp, binary.LittleEndian, v) }
	gw(uint16(0))
	gw(uint16(1))
	gw(uint16(len(entries)))
	for i, e := range entries {
		gw(dirEntry(e))
		gw(uint16(i + 1))
	}
	type leaf struct {
		typ, id int
		data    []byte
	}
	var leaves []leaf
	for i, e := range entries {
		leaves = append(leaves, leaf{rtIcon, i + 1, e.data})
	}
	leaves = append(leaves, leaf{rtGroupIcon, 1, grp.Bytes()})

	// Layout: root dir (2 types) -> per type dir (ids) -> per id dir (1
	// language) -> data entries -> data.
	type typeGroup struct {
		typ    int
		leaves []int
	}
	groups := []typeGroup{{rtIcon, nil}, {rtGroupIcon, nil}}
	for i, l := range leaves {
		for g := range groups {
			if groups[g].typ == l.typ {
				groups[g].leaves = append(groups[g].leaves, i)
			}
		}
	}
	dirSize := func(k int) int { return 16 + 8*k }
	off := dirSize(len(groups))
	typeOff := make([]int, len(groups))
	for g := range groups {
		typeOff[g] = off
		off += dirSize(len(groups[g].leaves))
	}
	langOff := make([]int, len(leaves))
	for i := range leaves {
		langOff[i] = off
		off += dirSize(1)
	}
	dataEntryOff := make([]int, len(leaves))
	for i := range leaves {
		dataEntryOff[i] = off
		off += 16
	}
	dataOff := make([]int, len(leaves))
	for i, l := range leaves {
		off = (off + 7) &^ 7
		dataOff[i] = off
		off += len(l.data)
	}
	sec := make([]byte, (off+7)&^7)
	le := binary.LittleEndian
	putDir := func(at, count int) {
		// Characteristics, TimeDateStamp, Major/Minor version: zero.
		le.PutUint16(sec[at+12:], 0)             // named entries
		le.PutUint16(sec[at+14:], uint16(count)) // ID entries
	}
	putEntry := func(at, i int, id uint32, target int, isDir bool) {
		p := at + 16 + 8*i
		le.PutUint32(sec[p:], id)
		t := uint32(target)
		if isDir {
			t |= 0x80000000
		}
		le.PutUint32(sec[p+4:], t)
	}
	putDir(0, len(groups))
	for g, tg := range groups {
		putEntry(0, g, uint32(tg.typ), typeOff[g], true)
		putDir(typeOff[g], len(tg.leaves))
		for k, li := range tg.leaves {
			putEntry(typeOff[g], k, uint32(leaves[li].id), langOff[li], true)
		}
	}
	var relocs []int
	for i, l := range leaves {
		putDir(langOff[i], 1)
		putEntry(langOff[i], 0, langEnUS, dataEntryOff[i], false)
		// IMAGE_RESOURCE_DATA_ENTRY: OffsetToData is an RVA, so it gets a
		// relocation against the section symbol; the addend is stored here.
		le.PutUint32(sec[dataEntryOff[i]:], uint32(dataOff[i]))
		le.PutUint32(sec[dataEntryOff[i]+4:], uint32(len(l.data)))
		relocs = append(relocs, dataEntryOff[i])
		copy(sec[dataOff[i]:], l.data)
	}

	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	const fileHeader, sectionHeader = 20, 40
	secOff := fileHeader + sectionHeader
	relocOff := secOff + len(sec)
	symOff := relocOff + 10*len(relocs)
	// IMAGE_FILE_HEADER
	w(machine)
	w(uint16(1))
	w(uint32(0))
	w(uint32(symOff))
	w(uint32(1)) // one symbol: the section
	w(uint16(0))
	w(uint16(0))
	// IMAGE_SECTION_HEADER
	w([8]byte{'.', 'r', 's', 'r', 'c'})
	w(uint32(0))
	w(uint32(0))
	w(uint32(len(sec)))
	w(uint32(secOff))
	w(uint32(relocOff))
	w(uint32(0))
	w(uint16(len(relocs)))
	w(uint16(0))
	w(uint32(0x40000040)) // initialized data, readable
	b.Write(sec)
	for _, r := range relocs {
		w(uint32(r))
		w(uint32(0)) // symbol 0
		w(reloc)
	}
	// Symbol 0: .rsrc, static, section 1.
	w([8]byte{'.', 'r', 's', 'r', 'c'})
	w(uint32(0))
	w(int16(1))
	w(uint16(0))
	w(uint8(3)) // IMAGE_SYM_CLASS_STATIC
	w(uint8(0))
	w(uint32(4)) // empty string table
	return b.Bytes()
}
