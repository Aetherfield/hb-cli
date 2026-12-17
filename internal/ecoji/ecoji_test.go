package ecoji

import (
	"crypto/rand"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// The link a real user was given (percent-encoded, as pasted from a browser).
const realLink = "https://hb.lafi.sh/%F0%9F%A7%A7/%F0%9F%A7%B4%F0%9F%A5%BB%F0%9F%8C%80%F0%9F%A4%B4%F0%9F%94%A8%F0%9F%8D%B1%F0%9F%92%BD%F0%9F%A7%93%F0%9F%92%83%F0%9F%A5%AD%F0%9F%92%B3%F0%9F%91%86%F0%9F%8C%9A%E2%98%95"

const realCode = "🧴🥻🌀🤴🔨🍱💽🧓💃🥭💳👆🌚☕"

func TestAlphabetShape(t *testing.T) {
	if len(alphabet) != 1024 || len(ordinals) != 1024 {
		t.Fatalf("alphabet has %d symbols, %d distinct", len(alphabet), len(ordinals))
	}
}

func TestRealLinkDecodesAndRoundTrips(t *testing.T) {
	id, ok := ParseRef(realLink)
	if !ok {
		t.Fatal("the real link must decode")
	}
	if NormalizeUUID(id) != id {
		t.Fatalf("not a canonical uuid: %q", id)
	}
	back, err := Encode(id)
	if err != nil || back != realCode {
		t.Fatalf("re-encoding gave %q (%v), want %q", back, err, realCode)
	}
	// every way a person may hold the same packet gives the same id
	for _, in := range []string{
		realCode,
		"🧧/" + realCode,
		"https://hb.lafi.sh/🧧/" + realCode,
		"快来领红包 https://hb.lafi.sh/🧧/" + realCode + "，口令见帖",
		strings.ToUpper(id),
		id,
		"  " + id + "\n",
	} {
		got, ok := ParseRef(in)
		if !ok || got != id {
			t.Errorf("ParseRef(%q) = %q, %v; want %q", in, got, ok, id)
		}
	}
}

func TestRoundTripRandomUUIDs(t *testing.T) {
	for i := 0; i < 500; i++ {
		var b [16]byte
		_, _ = rand.Read(b[:])
		id := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
		code, err := Encode(id)
		if err != nil {
			t.Fatal(err)
		}
		if n := len([]rune(code)); n != 14 {
			t.Fatalf("%q has %d symbols", code, n)
		}
		got, ok := Decode(code)
		if !ok || got != id {
			t.Fatalf("%s -> %s -> %s (%v)", id, code, got, ok)
		}
	}
}

func TestRejectsNonCanonicalAndGarbage(t *testing.T) {
	bad := []string{
		"",
		"hello",
		realCode[:len(realCode)-len("☕")], // no padding symbol
		realCode + "🌚",                    // too long
	}
	for _, in := range bad {
		if id, ok := Decode(in); ok {
			t.Errorf("Decode(%q) = %q, should fail", in, id)
		}
	}
	// A code whose spare two bits are not zero is not what Encode produces.
	id, _ := ParseRef(realCode)
	code, _ := Encode(id)
	rs := []rune(code)
	last := rs[12]
	rs[12] = alphabet[(ordinals[last] ^ 1)] // flip the lowest of the two spare bits
	if _, ok := Decode(string(rs)); ok {
		t.Error("non-canonical spare bits must be refused")
	}
	if _, ok := ParseRef("https://hb.lafi.sh/"); ok {
		t.Error("a link without a code is not a packet")
	}
}

func TestVariationSelectorsAreTolerated(t *testing.T) {
	id, _ := ParseRef(realCode)
	withVS := strings.Replace(realCode, "🌀", "🌀️", 1)
	got, ok := Decode(withVS)
	if !ok || got != id {
		t.Fatalf("variation selector after a symbol must be ignored: %q %v", got, ok)
	}
	if _, ok := Decode("️" + realCode); ok {
		t.Error("a selector with nothing before it is invalid")
	}
}

// nameOf is the first Discourse name of each address symbol.
func nameOf(t *testing.T) map[rune]string {
	t.Helper()
	out := map[rune]string{}
	for name, r := range discourseNames {
		if prev, ok := out[r]; !ok || name < prev {
			out[r] = name
		}
	}
	return out
}

func TestEverySymbolHasADiscourseName(t *testing.T) {
	names := nameOf(t)
	for _, r := range append([]rune(alphabetString), padding, '🧧') {
		if names[r] == "" {
			t.Errorf("%c has no Discourse name", r)
		}
	}
	for _, want := range []struct {
		name string
		r    rune
	}{{"red_envelope", '🧧'}, {"chart_decreasing", '📉'}, {"window", '🪟'}, {"hot_beverage", '☕'}, {"xray", '🩻'}, {"x_ray", '🩻'}} {
		if discourseNames[want.name] != want.r {
			t.Errorf(":%s: should be %c", want.name, want.r)
		}
	}
}

func TestParseRefReadsDiscourseNames(t *testing.T) {
	const id = "0f9a1c2e-3b4d-4e5f-8a6b-7c8d9e0f1a2b"
	code, err := Encode(id)
	if err != nil {
		t.Fatal(err)
	}
	names := nameOf(t)
	var named strings.Builder
	for _, r := range code {
		named.WriteString(":" + names[r] + ":")
	}
	mixed := []rune(code)
	half := string(mixed[:7])
	for _, r := range mixed[7:] {
		half += ":" + names[r] + ":"
	}
	for _, in := range []string{
		named.String(),
		"/:red_envelope:/" + named.String(),
		":red_envelope:/" + named.String(),
		"https://hb.lafi.sh/:red_envelope:/" + named.String(),
		"https://hb.lafi.sh/" + url.PathEscape(":red_envelope:/"+named.String()),
		"快来领 /:red_envelope:/" + named.String() + " 谢谢",
		"/🧧/" + half,
		"/:red_envelope:/" + code,
	} {
		if got, ok := ParseRef(in); !ok || got != id {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
}

func TestUnknownNamesSaysWhichOne(t *testing.T) {
	bad := UnknownNames("/:red_envelope:/:chart_decreasing::not_an_emoji::window:")
	if len(bad) != 1 || bad[0] != ":not_an_emoji:" {
		t.Fatalf("bad=%v", bad)
	}
	if _, ok := ParseRef("/:red_envelope:/:chart_decreasing::not_an_emoji:"); ok {
		t.Fatal("an unknown name must not decode")
	}
	if got := ReplaceNames("https://hb.lafi.sh/a:b"); got != "https://hb.lafi.sh/a:b" {
		t.Fatalf("plain colons stay: %q", got)
	}
}
