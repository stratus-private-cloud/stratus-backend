package thumb

import (
	"image"
	"image/color"
	"os"
	"testing"
	"time"
)

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: uint8((x ^ y) & 0xff), A: 255})
		}
	}
	return img
}

// #668: a pass asks for 300 for the thumbnail and again for the semantic
// reader, and each used to walk the whole source.
func TestASizeIsReducedOncePerDecode(t *testing.T) {
	pic := newDecoded(gradient(1600, 1200), "a.jpg", 0)

	first, ok := pic.picture(thumbMedium).(*image.RGBA)
	if !ok {
		t.Fatal("the medium picture is not the RGBA reduce makes")
	}
	second, _ := pic.picture(thumbMedium).(*image.RGBA)
	if first != second {
		t.Error("the same size was reduced twice out of one decode")
	}
	if want := reduce(pic.src, int(thumbMedium)).(*image.RGBA); string(first.Pix) != string(want.Pix) {
		t.Error("a remembered picture is not the one a reduction from the source makes")
	}
}

func TestTheSmallPictureIsTheMediumOneReducedWhicheverIsAskedFirst(t *testing.T) {
	src := gradient(1600, 1200)
	want := reduce(reduce(src, int(thumbMedium)), int(thumbSmall)).(*image.RGBA)

	alone := newDecoded(src, "a.jpg", 0)
	after := newDecoded(src, "a.jpg", 0)
	after.picture(thumbMedium)
	for name, pic := range map[string]decoded{"asked first": alone, "asked after the medium": after} {
		got := pic.picture(thumbSmall).(*image.RGBA)
		if got.Bounds() != image.Rect(0, 0, 96, 72) {
			t.Errorf("%s: the small picture is %v", name, got.Bounds())
		}
		if string(got.Pix) != string(want.Pix) {
			t.Errorf("%s: the small picture depends on what else was asked for", name)
		}
	}

	// A source already under the medium box is the medium picture, so the
	// small one still comes straight from it.
	little := newDecoded(gradient(200, 100), "b.jpg", 0)
	if got := little.picture(thumbSmall).Bounds(); got != image.Rect(0, 0, 96, 48) {
		t.Errorf("a small source came out as %v", got)
	}
}

// MEASURE=1 prints what each reduction of a twelve-megapixel photograph costs.
func TestMeasureReductions(t *testing.T) {
	if os.Getenv("MEASURE") == "" {
		t.Skip("set MEASURE=1")
	}
	src := image.NewYCbCr(image.Rect(0, 0, 4032, 3024), image.YCbCrSubsampleRatio420)
	for i := range src.Y {
		src.Y[i] = uint8(i * 7)
	}
	best := func(fn func()) time.Duration {
		var b time.Duration
		for range 3 {
			start := time.Now()
			fn()
			if d := time.Since(start); b == 0 || d < b {
				b = d
			}
		}
		return b
	}
	for _, px := range []int{96, 300, 1600} {
		t.Logf("%d from the source: %v", px, best(func() { reduce(src, px) }))
	}
	medium := reduce(src, 300)
	t.Logf("96 from the 300: %v", best(func() { reduce(medium, 96) }))
	t.Logf("pass before (96, 300, 300, 1600): %v", best(func() { reduce(src, 96); reduce(src, 300); reduce(src, 300); reduce(src, 1600) }))
	t.Logf("pass after: %v", best(func() {
		pic := newDecoded(src, "a.jpg", 0)
		pic.picture(thumbSmall)
		pic.picture(thumbMedium)
		pic.picture(thumbMedium)
		pic.picture(1600)
	}))
	t.Logf("thumbnails only, before (96, 300): %v", best(func() { reduce(src, 96); reduce(src, 300) }))
	t.Logf("thumbnails only, after: %v", best(func() {
		pic := newDecoded(src, "a.jpg", 0)
		pic.picture(thumbSmall)
		pic.picture(thumbMedium)
	}))
}
