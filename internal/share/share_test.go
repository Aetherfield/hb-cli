package share

import (
	_ "embed"
	"encoding/json"
	"testing"
)

//go:embed testdata/share.json
var answers []byte

// Every form is what the site's own code writes (testdata/generate.ts).
func TestAsTheSiteWritesIt(t *testing.T) {
	var cases []struct {
		Packet                                      json.RawMessage
		URL, Link, LinkPost, Password, PasswordPost string
		URLPassword, ImagePost, Mini                string
		Images                                      []string
	}
	if err := json.Unmarshal(answers, &cases); err != nil || len(cases) < 10 {
		t.Fatal(len(cases), err)
	}
	const origin, pw = "https://hb.lafi.sh", "恭喜发财大吉"
	for i, c := range cases {
		p, err := Read(c.Packet)
		if err != nil {
			t.Fatal(err)
		}
		check := func(what, got, want string) {
			t.Helper()
			if got != want {
				t.Errorf("%d %s:\n got %s\nwant %s", i, what, got, want)
			}
		}
		check("url", p.URL(origin), c.URL)
		check("link", p.Link(origin, false), c.Link)
		check("link to the post", p.Link(origin, true), c.LinkPost)
		check("password", p.LinkPassword(pw, origin, false), c.Password)
		check("password to the post", p.LinkPassword(pw, origin, true), c.PasswordPost)
		check("url and password", p.URLPassword(pw, origin), c.URLPassword)
		for j, w := range Widths {
			check("image", p.Image(origin, p.URL(origin), w), c.Images[j])
		}
		check("image to the post", p.Image(origin, ForumPost, 300), c.ImagePost)
		check("mini", p.Mini(), c.Mini)
	}
	if _, err := Read([]byte(`{"id":"nope"}`)); err == nil {
		t.Error("took a packet with no ID")
	}
}
