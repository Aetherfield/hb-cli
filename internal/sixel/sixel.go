// Package sixel draws a small picture in terminals that can show one.
package sixel

import (
	"fmt"
	"image"
	"image/color"
	"sort"
	"strings"
)

const colors = 128

type pixel struct {
	r, g, b uint8
	on      bool // false = transparent
}

// scale makes the picture w by h, each new pixel the mean of those it covers.
func scale(src image.Image, w, h int) []pixel {
	b := src.Bounds()
	out := make([]pixel, w*h)
	for y := range h {
		y0, y1 := span(b.Min.Y, b.Dy(), y, h)
		for x := range w {
			x0, x1 := span(b.Min.X, b.Dx(), x, w)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					pr, pg, pb, pa := src.At(sx, sy).RGBA() // premultiplied
					r, g, bl, a, n = r+uint64(pr), g+uint64(pg), bl+uint64(pb), a+uint64(pa), n+1
				}
			}
			if a >= n*0x8000 { // at least half there
				c := color.NRGBAModel.Convert(color.RGBA64{uint16(r / n), uint16(g / n), uint16(bl / n), uint16(a / n)}).(color.NRGBA)
				out[y*w+x] = pixel{c.R, c.G, c.B, true}
			}
		}
	}
	return out
}

func span(min, size, i, n int) (int, int) {
	lo, hi := min+i*size/n, min+(i+1)*size/n
	if hi <= lo {
		hi = lo + 1
	}
	return lo, hi
}

// palette picks up to n colours by median cut, and gives each pixel its one
// (-1 for a transparent pixel).
func palette(px []pixel, n int) ([]pixel, []int) {
	var all []int
	index := make([]int, len(px))
	for i, p := range px {
		index[i] = -1
		if p.on {
			all = append(all, i)
		}
	}
	if len(all) == 0 {
		return nil, index
	}
	channel := func(p pixel, c int) int { return int([3]uint8{p.r, p.g, p.b}[c]) }
	widest := func(box []int) (int, int) {
		bestC, bestW := 0, -1
		for c := range 3 {
			lo, hi := 255, 0
			for _, i := range box {
				lo, hi = min(lo, channel(px[i], c)), max(hi, channel(px[i], c))
			}
			if hi-lo > bestW {
				bestC, bestW = c, hi-lo
			}
		}
		return bestC, bestW
	}
	boxes := [][]int{all}
	for len(boxes) < n {
		at, ch, w := -1, 0, 0
		for i, box := range boxes {
			if c, bw := widest(box); bw > w {
				at, ch, w = i, c, bw
			}
		}
		if at < 0 {
			break // every box is one colour
		}
		box := boxes[at]
		sort.Slice(box, func(i, j int) bool { return channel(px[box[i]], ch) < channel(px[box[j]], ch) })
		// cut at the middle, moved to where the value changes: one colour must not
		// end up in two boxes
		mid, v := len(box)/2, func(i int) int { return channel(px[box[i]], ch) }
		for mid > 0 && v(mid-1) == v(mid) {
			mid--
		}
		for mid == 0 || v(mid-1) == v(mid) {
			mid++
		}
		boxes[at] = box[:mid]
		boxes = append(boxes, box[mid:])
	}
	pal := make([]pixel, len(boxes))
	for k, box := range boxes {
		var r, g, b int
		for _, i := range box {
			r, g, b = r+int(px[i].r), g+int(px[i].g), b+int(px[i].b)
			index[i] = k
		}
		pal[k] = pixel{uint8(r / len(box)), uint8(g / len(box)), uint8(b / len(box)), true}
	}
	return pal, index
}

// Encode gives the picture, scaled to w by h pixels, as a Sixel sequence.
func Encode(src image.Image, w, h int) string {
	if w <= 0 || h <= 0 || src.Bounds().Empty() {
		return ""
	}
	pal, index := palette(scale(src, w, h), colors)
	var s strings.Builder
	fmt.Fprintf(&s, "\x1bP0;1;0q\"1;1;%d;%d", w, h)
	for i, c := range pal {
		pct := func(v uint8) int { return (int(v)*100 + 127) / 255 }
		fmt.Fprintf(&s, "#%d;2;%d;%d;%d", i, pct(c.r), pct(c.g), pct(c.b))
	}
	for top := 0; top < h; top += 6 {
		rows := map[int][]byte{} // colour → its six-pixel columns in this band
		for y := top; y < min(top+6, h); y++ {
			for x := range w {
				c := index[y*w+x]
				if c < 0 {
					continue
				}
				if rows[c] == nil {
					rows[c] = make([]byte, w)
				}
				rows[c][x] |= 1 << (y - top)
			}
		}
		used := make([]int, 0, len(rows))
		for c := range rows {
			used = append(used, c)
		}
		sort.Ints(used)
		for _, c := range used {
			fmt.Fprintf(&s, "#%d", c)
			runs(&s, rows[c])
			s.WriteByte('$') // back to the start of the band
		}
		if top+6 < h {
			s.WriteByte('-') // the next band
		}
	}
	s.WriteString("\x1b\\")
	return s.String()
}

// runs writes columns with repeats shortened; blank ones at the end are left out.
func runs(s *strings.Builder, row []byte) {
	end := len(row)
	for end > 0 && row[end-1] == 0 {
		end--
	}
	for i := 0; i < end; {
		j := i
		for j < end && row[j] == row[i] {
			j++
		}
		ch := row[i] + 63
		if j-i > 3 {
			fmt.Fprintf(s, "!%d%c", j-i, ch)
		} else {
			s.WriteString(strings.Repeat(string(rune(ch)), j-i))
		}
		i = j
	}
}

// Beside lays a picture out with lines of text to its right. The room is made
// first, so the screen never scrolls while the picture is drawn; the cursor
// ends on the line after both.
func Beside(img image.Image, t Term, rows int, lines []string) string {
	side := rows * t.CellH / 6 * 6 // whole bands: a partial one may spill over
	cols := (side + t.CellW - 1) / t.CellW
	pic := Encode(img, side, side)
	if pic == "" {
		return strings.Join(lines, "\n") + "\n"
	}
	tall := max(rows, len(lines))
	var s strings.Builder
	fmt.Fprintf(&s, "%s\x1b[%dA\r\x1b7%s\x1b8", strings.Repeat("\n", tall), tall, pic)
	for i := range tall {
		if i < len(lines) {
			fmt.Fprintf(&s, "\x1b[%dC%s", cols+2, lines[i])
		}
		s.WriteString("\r\n")
	}
	return s.String()
}
