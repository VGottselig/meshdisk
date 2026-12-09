package main

// Tray icon with a status dot: the 32×32 image of meshdisk.ico gets a coloured dot in the
// bottom-right corner (green: everything protected, blue: in progress, red: a problem).
// Pure Go, no image files per state – the ico has 32-bit BMP entries (BGRA, bottom-up).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
)

type level int

const (
	lvlNone    level = iota // no dot (e.g. nothing backed up yet)
	lvlOK                   // everything protected
	lvlBusy                 // starting or copies still being made
	lvlProblem              // warnings – open the web UI for details
)

var dotColor = map[level]color.NRGBA{
	lvlOK:      {0x2e, 0xa0, 0x43, 0xff},
	lvlBusy:    {0x1f, 0x6f, 0xeb, 0xff},
	lvlProblem: {0xd1, 0x24, 0x2f, 0xff},
}

// bmp32: the BGRA pixels (top-down) of the size×size 32-bit BMP entry of an ico.
func bmp32(ico []byte, size int) ([]byte, error) {
	if len(ico) < 6 {
		return nil, errors.New("ico too short")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	for i := 0; i < n; i++ {
		e := ico[6+16*i:]
		if len(e) < 16 {
			break
		}
		w, bits := int(e[0]), binary.LittleEndian.Uint16(e[6:])
		if w == 0 {
			w = 256
		}
		off := int(binary.LittleEndian.Uint32(e[12:]))
		if w != size || bits != 32 || off+40 > len(ico) || bytes.HasPrefix(ico[off:], []byte("\x89PNG")) {
			continue
		}
		hdr := int(binary.LittleEndian.Uint32(ico[off:]))
		px := ico[off+hdr:]
		if len(px) < size*size*4 {
			return nil, errors.New("ico entry too short")
		}
		out := make([]byte, size*size*4)
		for y := 0; y < size; y++ { // bottom-up -> top-down
			copy(out[y*size*4:(y+1)*size*4], px[(size-1-y)*size*4:(size-y)*size*4])
		}
		return out, nil
	}
	return nil, errors.New("no 32-bit entry of that size in the ico")
}

// withDot: the base pixels with a status dot (white ring) bottom right.
func withDot(base []byte, size int, c color.NRGBA) []byte {
	px := append([]byte(nil), base...)
	r := float64(size) * 0.22 // dot radius
	cx, cy := float64(size)-r-0.5, float64(size)-r-0.5
	ring := r + float64(size)/16 // white ring keeps the dot visible on any taskbar
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d2 := dx*dx + dy*dy
			var p color.NRGBA
			switch {
			case d2 <= r*r:
				p = c
			case d2 <= ring*ring:
				p = color.NRGBA{0xff, 0xff, 0xff, 0xff}
			default:
				continue
			}
			i := (y*size + x) * 4
			px[i], px[i+1], px[i+2], px[i+3] = p.B, p.G, p.R, p.A
		}
	}
	return px
}

// encodeICO: one 32-bit BMP entry (top-down BGRA in, ico bytes out).
func encodeICO(px []byte, size int) []byte {
	var b bytes.Buffer
	mask := ((size + 31) / 32) * 4 * size // AND mask, all 0: alpha decides
	data := 40 + len(px) + mask
	for _, v := range []any{
		uint16(0), uint16(1), uint16(1), // ICONDIR: reserved, type icon, 1 entry
		uint8(size), uint8(size), uint8(0), uint8(0), // ICONDIRENTRY: w, h, palette, reserved
		uint16(1), uint16(32), uint32(data), uint32(22), // planes, bits, size, offset
		uint32(40), int32(size), int32(2 * size), // BITMAPINFOHEADER: size, w, h (incl. mask)
		uint16(1), uint16(32), uint32(0), uint32(len(px) + mask), // planes, bits, BI_RGB, size
		int32(0), int32(0), uint32(0), uint32(0), // resolution, colours
	} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	for y := size - 1; y >= 0; y-- { // bottom-up
		b.Write(px[y*size*4 : (y+1)*size*4])
	}
	b.Write(make([]byte, mask))
	return b.Bytes()
}

// stateIcons: the icon for each level; falls back to the plain icon if the ico can't be read.
func stateIcons(ico []byte) map[level][]byte {
	const size = 32
	out := map[level][]byte{lvlNone: ico}
	base, err := bmp32(ico, size)
	for l, c := range dotColor {
		if err != nil {
			out[l] = ico
			continue
		}
		out[l] = encodeICO(withDot(base, size, c), size)
	}
	return out
}

// pngIcons: the same icons as PNG (the Linux tray takes PNG), from the 64×64 entry if the ico
// has a 32-bit one, else 32×32; falls back to the plain ico.
func pngIcons(ico []byte) map[level][]byte {
	size := 64
	base, err := bmp32(ico, size)
	if err != nil {
		size = 32
		base, err = bmp32(ico, size)
	}
	out := map[level][]byte{}
	if err != nil {
		for _, l := range []level{lvlNone, lvlOK, lvlBusy, lvlProblem} {
			out[l] = ico
		}
		return out
	}
	out[lvlNone] = encodePNG(base, size)
	for l, c := range dotColor {
		out[l] = encodePNG(withDot(base, size, c), size)
	}
	return out
}

// encodePNG: top-down BGRA pixels as PNG.
func encodePNG(bgra []byte, size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := 0; i+3 < len(bgra); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = bgra[i+2], bgra[i+1], bgra[i], bgra[i+3]
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
