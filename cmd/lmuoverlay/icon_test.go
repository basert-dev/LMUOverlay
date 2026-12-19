package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestIconPNG(t *testing.T) {
	for _, size := range []int{16, 20, 24, 32, 64, 256} {
		b := iconPNG(size)
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%d px: %v", size, err)
		}
		if img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Errorf("%d px: got %v", size, img.Bounds())
		}
		// Corners are see-through, the hub is white, the bottom middle red.
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Errorf("%d px: corner alpha %d", size, a)
		}
		if r, g, _, _ := img.At(size/2, size*38/64).RGBA(); r>>8 != 0xFF || g>>8 != 0xFF {
			t.Errorf("%d px: hub not white", size)
		}
		if r, g, _, _ := img.At(size/2, size*56/64).RGBA(); r>>8 != 0xD7 || g>>8 != 0x19 {
			t.Errorf("%d px: bottom not red: %d %d", size, r>>8, g>>8)
		}
		if dir := os.Getenv("ICON_OUT"); dir != "" {
			os.WriteFile(filepath.Join(dir, "icon"+strconv.Itoa(size)+".png"), b, 0o644)
		}
	}
}
