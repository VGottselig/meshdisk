package main

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

func TestStateIcons(t *testing.T) {
	ico, err := os.ReadFile("meshdisk.ico")
	if err != nil {
		t.Fatal(err)
	}
	base, err := bmp32(ico, 32)
	if err != nil {
		t.Fatal(err)
	}
	icons := stateIcons(ico)
	if !bytes.Equal(icons[lvlNone], ico) {
		t.Fatal("no dot: plain icon expected")
	}
	for l, c := range dotColor {
		px, err := bmp32(icons[l], 32) // the result reads back as a valid ico
		if err != nil {
			t.Fatal(l, err)
		}
		i := (25*32 + 25) * 4 // centre of the dot
		if px[i] != c.B || px[i+1] != c.G || px[i+2] != c.R || px[i+3] != 0xff {
			t.Fatal(l, "dot colour", px[i:i+4])
		}
		if !bytes.Equal(px[:4*32], base[:4*32]) { // top row unchanged
			t.Fatal(l, "image outside the dot changed")
		}
	}
	if bytes.Equal(icons[lvlOK], icons[lvlProblem]) {
		t.Fatal("states look the same")
	}
}

func TestStateIconsFallback(t *testing.T) {
	bad := []byte("not an ico")
	for l, b := range stateIcons(bad) {
		if !bytes.Equal(b, bad) {
			t.Fatal(l, "fallback to the plain icon expected")
		}
	}
}

func TestPNGIcons(t *testing.T) {
	ico, err := os.ReadFile("meshdisk.ico")
	if err != nil {
		t.Fatal(err)
	}
	icons := pngIcons(ico)
	for _, l := range []level{lvlNone, lvlOK, lvlBusy, lvlProblem} {
		img, err := png.Decode(bytes.NewReader(icons[l]))
		if err != nil {
			t.Fatal(l, err)
		}
		size := img.Bounds().Dx()
		r, g, b, _ := img.At(size*25/32, size*25/32).RGBA() // centre of the dot
		if c, ok := dotColor[l]; ok && (uint8(r>>8) != c.R || uint8(g>>8) != c.G || uint8(b>>8) != c.B) {
			t.Fatal(l, "dot colour", r>>8, g>>8, b>>8)
		}
	}
}
