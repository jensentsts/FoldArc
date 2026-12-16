package main

import (
	"bytes"
	"image"
	"testing"
)

func TestDecodedFrameOwnership(t *testing.T) {
	// All 65536 channel/alpha pairs, including fully transparent pixels.
	for _, straight := range []bool{false, true} {
		b := image.Rect(2, 3, 258, 259)
		buf := image.NewRGBA(b)
		for k := 0; k < 65536; k++ {
			p := buf.Pix[4*k : 4*k+4]
			p[0], p[1], p[2], p[3] = byte(k), byte(k/2), 255-byte(k), byte(k>>8)
		}
		var src image.Image = buf
		if straight {
			src = &image.NRGBA{Pix: buf.Pix, Stride: buf.Stride, Rect: b}
		}
		want := previewImage(src)
		got := takeDecodedPreview(src)
		if &got.pixels[0] != &buf.Pix[0] || !bytes.Equal(got.pixels, want.pixels) || got.w != 256 || got.h != 256 {
			t.Fatalf("straight=%v: unnecessary copy or channel/alpha mismatch", straight)
		}
	}
	// Never expose neighboring pixels of a strided image.
	wide := image.NewNRGBA(image.Rect(0, 0, 80, 100))
	crop := wide.SubImage(image.Rect(9, 9, 20, 30))
	got := takeDecodedFrame(crop)
	if len(got.pixels) != 11*21*4 || got.w != 11 || got.h != 21 {
		t.Fatal("invalid crop")
	}
	large := image.NewRGBA(image.Rect(0, 0, 4096, 200))
	if f := takeDecodedPreview(large); f.w != previewEdge || f.h != 100 {
		t.Fatal("preview dimensions")
	}
	if f := takeDecodedFrame(large); f.w != 4096 || f.h != 200 {
		t.Fatal("gallery resolution")
	}
}

func BenchmarkDecodedPreview(b *testing.B) {
	rect := image.Rect(0, 0, 1920, 1080)
	for _, straight := range []bool{false, true} {
		name := "RGBA"
		var src image.Image = image.NewRGBA(rect)
		if straight {
			src = image.NewNRGBA(rect)
			name = "NRGBA"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if f := takeDecodedPreview(src); f.w != 1920 || f.h != 1080 {
					b.Fatal("preview dimensions")
				}
			}
		})
	}
}
