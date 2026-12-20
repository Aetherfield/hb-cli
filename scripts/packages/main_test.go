package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func checksums() string {
	var b strings.Builder
	for i, t := range []string{"darwin_amd64.tar.gz", "darwin_arm64.tar.gz", "linux_amd64.tar.gz", "linux_arm64.tar.gz", "windows_amd64.zip", "windows_arm64.zip"} {
		b.WriteString(strings.Repeat(string(rune('a'+i)), 64) + "  hb_1.2.3_" + t + "\n")
	}
	return b.String()
}

func TestEveryFileNamesItsArchivesWithTheirSums(t *testing.T) {
	r, err := parse("v1.2.3", strings.NewReader(checksums()))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := r.write(dir); err != nil {
		t.Fatal(err)
	}
	// the sums (a to f, as above) in the order each file lists its archives
	for to, want := range map[string]string{
		"scoop/bucket/hb.json": "ef", "homebrew/Formula/hb.rb": "badc", "aur/PKGBUILD": "cd", "aur/.SRCINFO": "cd",
		"winget/Aetherfield.hb.yaml": "", "winget/Aetherfield.hb.installer.yaml": "ef", "winget/Aetherfield.hb.locale.en-US.yaml": "",
	} {
		b, err := os.ReadFile(filepath.Join(dir, to))
		if err != nil {
			t.Fatal(err)
		}
		s, at := string(b), 0
		for _, c := range want {
			i := strings.Index(s[at:], strings.Repeat(string(c), 64))
			if i < 0 {
				t.Fatalf("%s: the sum of archive %c is missing or out of order", to, c)
			}
			at += i
		}
		if !strings.Contains(s, "1.2.3") || strings.Contains(s, "{{") || strings.Contains(s, "\r") {
			t.Errorf("%s:\n%s", to, s)
		}
		if strings.HasSuffix(to, ".json") && !json.Valid(b) {
			t.Errorf("%s is not JSON", to)
		}
	}
}

func TestRefusesWhatIsNotARelease(t *testing.T) {
	for _, c := range []struct{ version, sums string }{
		{"1.2.3-rc1", checksums()}, {"1.2.3'; evil", checksums()}, {"1.2.3", "not a checksum\n"},
	} {
		if _, err := parse(c.version, strings.NewReader(c.sums)); err == nil {
			t.Errorf("%q accepted", c.version)
		}
	}
	r, err := parse("1.2.4", strings.NewReader(checksums()))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.write(t.TempDir()); err == nil {
		t.Error("wrote files for archives that are not there")
	}
}
