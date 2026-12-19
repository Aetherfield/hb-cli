package notify

import (
	"context"
	"slices"
	"testing"
)

func TestTextsAreNotPartOfTheScript(t *testing.T) {
	m := Message{Title: `hb "; $(calc) '</text>`, Body: "b"}
	a, err := toast(context.Background(), appID, m)
	if err != nil {
		t.Fatal(err)
	}
	b, err := toast(context.Background(), appID, Message{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Args, b.Args) {
		t.Error("the command line changes with the text")
	}
	if !slices.Contains(a.Env, "HB_NOTIFY_TITLE="+m.Title) {
		t.Error("the title is not in the environment")
	}
}
