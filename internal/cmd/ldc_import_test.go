package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hb/internal/ldc"
)

func importFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "apps.txt")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseImport(t *testing.T) {
	rows, err := parseImport([]byte("\xef\xbb\xbf# 我的\r\n\r\na, id1, s1\r\nb id2 s2 @neo 7\nc\tid3\ts3\tneo\nd,id4,s4,,\n"))
	if err != nil || len(rows) != 4 {
		t.Fatalf("%v %+v", err, rows)
	}
	if rows[0] != (importRow{line: 3, alias: "a", clientID: "id1", secret: "s1"}) {
		t.Errorf("%+v", rows[0])
	}
	if rows[1] != (importRow{line: 4, alias: "b", clientID: "id2", secret: "s2", owner: "neo", ownerID: "7"}) {
		t.Errorf("%+v", rows[1])
	}
	if rows[2].owner != "neo" || rows[3].owner != "" {
		t.Errorf("%+v", rows)
	}
	for text, want := range map[string]string{
		"":                                "没有应用",
		"# nothing":                       "没有应用",
		"a id":                            "第 1 行",
		"a,id,SECRET,neo,1,x":             "第 1 行",
		"a b,id,SECRET":                   "别名",
		"a,SECRET/+,id":                   "Client ID",
		"a,id,":                           "Secret 是空的",
		"a,id,SECRET,,7":                  "没有用户名",
		"a,id,SECRET,neo,x7":              "数字 ID",
		"a,id,SECRET,SECRET/+":            "用户名",
		"a,id,SECRET\na,id2,SECRET":       "第 2 行：别名和第 1 行一样",
		"a,id,SECRET\nb,id,SECRET":        "第 2 行：Client ID 和第 1 行一样",
		"a\x00,\x00i\x00d\x00":            "UTF-8",
		"\xff\xfea":                       "UTF-8",
		"a,id,SECRET\nbad\nc,id3,\n":      "第 3 行",
		strings.Repeat("x", 40) + " id S": "别名",
	} {
		_, err := parseImport([]byte(text))
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: %v", text, err)
		}
	}
	var many strings.Builder
	for i := range importMax + 1 {
		many.WriteString("a" + strings.Repeat("a", i%30) + string(rune('a'+i/30)) + "X id" + strings.Repeat("b", i) + " s\n")
	}
	if _, err := parseImport([]byte(many.String())); err == nil || !strings.Contains(err.Error(), "最多") {
		t.Error(err)
	}
}

func TestLDCImport(t *testing.T) {
	ldcSite(t) // has "shop", Client ID "app"

	// anything wrong in the file or against what is saved: nothing is kept
	for text, want := range map[string]string{
		"one,id1,good\ntwo,id2":         "第 2 行",
		"one,id1,good\nshop,other,good": "已经是另一个应用",
		"one,id1,good\nshop2,app,good":  "已经存成「shop」",
	} {
		if _, err := runCmd(t, "ldc", "import", importFile(t, text)); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "没有保存任何应用") {
			t.Errorf("%q: %v", text, err)
		}
	}
	b, _ := ldc.Open()
	if apps, _ := b.Apps(); len(apps) != 1 {
		t.Fatalf("%+v", apps)
	}

	// one that Credit refuses does not stop the rest
	out, err := runCmd(t, "ldc", "import", importFile(t, "one,id1,good,neo\ntwo,id2,SECRET\nthree,id3,good,nobody\nfour,id4,good,nobody,9\nshop,app,good"))
	if err == nil || !strings.Contains(err.Error(), "保存了 3 个，2 个没有保存") {
		t.Fatalf("%v %s", err, out)
	}
	if strings.Contains(out, "SECRET") || strings.Contains(out, "good") || !strings.Contains(out, "第 2 行") || !strings.Contains(out, "请删掉") {
		t.Errorf("%s", out)
	}
	apps, _ := b.Apps()
	if len(apps) != 3 || apps[0].Alias != "four" || apps[0].Owner.UserID != "9" || apps[1].Alias != "one" || apps[1].Owner.Username != "Neo" || apps[2].Alias != "shop" {
		t.Fatalf("%+v", apps)
	}
	if c, err := b.Client(apps[1]); err != nil || c.Secret != "good" {
		t.Errorf("the secret is kept: %v", err)
	}

	// from standard input, as JSON
	root := NewRoot()
	var js, errs strings.Builder
	root.SetIn(strings.NewReader("five id5 good\nsix id6 SECRET\n"))
	root.SetOut(&js)
	root.SetErr(&errs)
	root.SetArgs([]string{"ldc", "import", "-", "--json"})
	if err := root.Execute(); err == nil {
		t.Error("one failed")
	}
	var got struct {
		Saved  []ldc.App
		Failed []struct {
			Line  int
			Alias string
		}
	}
	if err := json.Unmarshal([]byte(js.String()), &got); err != nil || len(got.Saved) != 1 || got.Saved[0].Alias != "five" || len(got.Failed) != 1 || got.Failed[0].Line != 2 || strings.Contains(js.String(), "SECRET") {
		t.Errorf("%v %s", err, js.String())
	}
	if strings.Contains(errs.String(), "请删掉") {
		t.Error("there is no file to delete")
	}
}
