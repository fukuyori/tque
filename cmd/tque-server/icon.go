package main

import (
	"bytes"
	"encoding/binary"
)

// icon returns a 32x32 32-bit ICO: a rounded blue square with a white check.
func icon() []byte {
	const n = 32
	px := make([]byte, n*n*4) // BGRA, bottom-up
	set := func(x, y int, b, g, r, a byte) {
		i := ((n-1-y)*n + x) * 4
		px[i], px[i+1], px[i+2], px[i+3] = b, g, r, a
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := min(x, n-1-x), min(y, n-1-y)
			if dx+dy >= 3 {
				set(x, y, 0xd0, 0x70, 0x20, 0xff)
			}
		}
	}
	for i := 0; i < 6; i++ { // short stroke of the check
		for w := 0; w < 3; w++ {
			set(8+i, 15+i+w, 0xff, 0xff, 0xff, 0xff)
		}
	}
	for i := 0; i < 12; i++ { // long stroke
		for w := 0; w < 3; w++ {
			set(13+i, 20-i+w, 0xff, 0xff, 0xff, 0xff)
		}
	}
	var buf bytes.Buffer
	w := func(v any) { binary.Write(&buf, binary.LittleEndian, v) }
	mask := make([]byte, n*n/8) // AND mask, all opaque (alpha is used)
	size := uint32(40 + len(px) + len(mask))
	w(uint16(0))
	w(uint16(1))
	w(uint16(1))
	w([4]byte{n, n, 0, 0})
	w(uint16(1))
	w(uint16(32))
	w(size)
	w(uint32(6 + 16))
	// BITMAPINFOHEADER; height counts XOR and AND bitmaps.
	w(uint32(40))
	w(int32(n))
	w(int32(2 * n))
	w(uint16(1))
	w(uint16(32))
	w(uint32(0))
	w(uint32(len(px) + len(mask)))
	w(int32(0))
	w(int32(0))
	w(uint32(0))
	w(uint32(0))
	buf.Write(px)
	buf.Write(mask)
	return buf.Bytes()
}
