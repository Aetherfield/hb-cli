package sixel

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]struct {
		t        Term
		ok, done bool
	}{
		"\x1b[?61;4;6;7;14;21c":      {Term{10, 20}, true, true},
		"\x1b[6;18;9t\x1b[?62;4;22c": {Term{9, 18}, true, true},
		"\x1b[6;0;0t\x1b[?62;4c":     {Term{10, 20}, true, true},
		"\x1b[?1;2c":                 {Term{}, false, true},
		"\x1b[?4;2c":                 {Term{}, false, true}, // 4 as the class, not an attribute
		"\x1b[?61;14;24c":            {Term{}, false, true},
		"\x1b[6;18;9t\x1b[?62;":      {},
		"":                           {},
	} {
		if got, ok, done := parse(in); got != want.t || ok != want.ok || done != want.done {
			t.Errorf("%q: %v %v %v", in, got, ok, done)
		}
	}
}

func TestEncode(t *testing.T) {
	img := image.NewNRGBA(image.Rect(5, 5, 25, 25))
	for y := 5; y < 25; y++ {
		for x := 5; x < 25; x++ {
			if x < 15 {
				img.Set(x, y, color.NRGBA{255, 0, 0, 255})
			} else if y < 15 {
				img.Set(x, y, color.NRGBA{0, 0, 255, 255})
			}
		}
	}
	got := Encode(img, 12, 12)
	want := "\x1bP0;1;0q\"1;1;12;12#0;2;0;0;100#1;2;100;0;0#0!6?!6~$#1!6~$-#1!6~$\x1b\\"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if Encode(image.NewNRGBA(image.Rect(0, 0, 0, 0)), 12, 12) != "" {
		t.Error("an empty picture is none")
	}
}

func TestBesideMakesRoomFirstAndKeepsEveryLine(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 8, 8))
	s := Beside(img, Term{10, 20}, 5, []string{"a", "b", "c"})
	if !strings.HasPrefix(s, "\n\n\n\n\n\x1b[5A\r\x1b7\x1bP") || strings.Count(s, "\r\n") != 5 {
		t.Errorf("%q", s)
	}
	for _, l := range []string{"a", "b", "c"} {
		if !strings.Contains(s, "\x1b[12C"+l+"\r\n") {
			t.Errorf("line %s is not beside the picture: %q", l, s)
		}
	}
}
