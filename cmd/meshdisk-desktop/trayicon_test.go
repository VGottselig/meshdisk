package main

import (
	"bytes"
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
