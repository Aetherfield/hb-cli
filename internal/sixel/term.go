package sixel

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/muesli/cancelreader"
	"golang.org/x/term"
)

// Term is a terminal that shows Sixel, and the size of a character in pixels.
type Term struct{ CellW, CellH int }

// VT340 cells, which Windows Terminal scales pictures by whatever its font.
const defaultW, defaultH = 10, 20

var (
	attrsRe = regexp.MustCompile(`\x1b\[\?([0-9;]*)c`)
	cellRe  = regexp.MustCompile(`\x1b\[6;([0-9]{1,3});([0-9]{1,3})t`)
)

// parse reads a terminal's answers; done once its attributes are in.
func parse(answer string) (t Term, ok, done bool) {
	m := attrsRe.FindStringSubmatch(answer)
	if m == nil {
		return Term{}, false, false
	}
	if attrs := strings.Split(m[1], ";"); !slices.Contains(attrs[1:], "4") {
		return Term{}, false, true
	}
	t = Term{defaultW, defaultH}
	if c := cellRe.FindStringSubmatch(answer); c != nil {
		h, _ := strconv.Atoi(c[1])
		w, _ := strconv.Atoi(c[2])
		if w >= 4 && h >= 8 && w <= 100 && h <= 200 {
			t = Term{w, h}
		}
	}
	return t, true, true
}

// Detect asks the terminal whether it shows Sixel. One that does not answer
// in time is taken not to.
func Detect(wait time.Duration) (Term, bool) {
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	if !term.IsTerminal(in) || !term.IsTerminal(out) || os.Getenv("TERM") == "dumb" {
		return Term{}, false
	}
	old, err := term.MakeRaw(in)
	if err != nil {
		return Term{}, false
	}
	defer term.Restore(in, old)
	r, err := cancelreader.NewReader(os.Stdin)
	if err != nil {
		return Term{}, false
	}
	defer r.Close()
	// The cell size first: the attributes, which every terminal answers, end it.
	if _, err := os.Stdout.WriteString("\x1b[16t\x1b[c"); err != nil {
		return Term{}, false
	}
	type found struct {
		t  Term
		ok bool
	}
	ch := make(chan found, 1)
	go func() {
		var got strings.Builder
		buf := make([]byte, 256)
		for got.Len() < 4096 {
			n, err := r.Read(buf)
			got.Write(buf[:n])
			if t, ok, done := parse(got.String()); done {
				ch <- found{t, ok}
				return
			}
			if err != nil {
				break
			}
		}
		ch <- found{}
	}()
	select {
	case f := <-ch:
		return f.t, f.ok
	case <-time.After(wait):
		r.Cancel()
		return Term{}, false
	}
}
