// Command packages writes the Scoop, Homebrew, AUR and winget files for a published
// release, from its version and its checksums.txt.
//
//	go run ./scripts/packages 0.2.3 checksums.txt out
//
// out gets scoop/bucket/hb.json, homebrew/Formula/hb.rb, aur/PKGBUILD,
// aur/.SRCINFO and winget/, the files for a pull request to
// microsoft/winget-pkgs, which is made by hand. The files hold no date, so the same release writes the same bytes.
package main

import (
	"bufio"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

//go:embed templates
var templates embed.FS

var files = map[string]string{
	"hb.json":  "scoop/bucket/hb.json",
	"hb.rb":    "homebrew/Formula/hb.rb",
	"PKGBUILD": "aur/PKGBUILD",
	"SRCINFO":  "aur/.SRCINFO",

	"winget.yaml":              "winget/Aetherfield.hb.yaml",
	"winget.installer.yaml":    "winget/Aetherfield.hb.installer.yaml",
	"winget.locale.en-US.yaml": "winget/Aetherfield.hb.locale.en-US.yaml",
}

var (
	versionRe = regexp.MustCompile(`^\d{1,5}\.\d{1,5}\.\d{1,5}$`)
	sumRe     = regexp.MustCompile(`^([0-9a-f]{64}) [ *](\S+)$`)
)

type release struct {
	Version string
	sums    map[string]string
}

// Sum is the checksum of the archive for a target such as linux_amd64.tar.gz.
func (r release) Sum(target string) (string, error) {
	name := "hb_" + r.Version + "_" + target
	if s := r.sums[name]; s != "" {
		return s, nil
	}
	return "", fmt.Errorf("checksums.txt has no %s", name)
}

// URL is where that archive is.
func (r release) URL(target string) string {
	return "https://github.com/Aetherfield/hb-cli/releases/download/v" + r.Version + "/hb_" + r.Version + "_" + target
}

func parse(version string, checksums io.Reader) (release, error) {
	r := release{strings.TrimPrefix(version, "v"), map[string]string{}}
	if !versionRe.MatchString(r.Version) {
		return r, fmt.Errorf("%q is not a release version", version)
	}
	sc := bufio.NewScanner(checksums)
	for sc.Scan() {
		if sc.Text() == "" {
			continue
		}
		m := sumRe.FindStringSubmatch(sc.Text())
		if m == nil {
			return r, fmt.Errorf("unexpected line in the checksums: %q", sc.Text())
		}
		r.sums[m[2]] = m[1]
	}
	return r, sc.Err()
}

func (r release) write(dir string) error {
	for name, to := range files {
		t, err := template.ParseFS(templates, "templates/"+name)
		if err != nil {
			return err
		}
		var b strings.Builder
		if err := t.Execute(&b, r); err != nil {
			return err
		}
		path := filepath.Join(dir, filepath.FromSlash(to))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		text := strings.ReplaceAll(b.String(), "\r\n", "\n") // a Windows checkout
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func run(args []string) error {
	if len(args) != 3 {
		return errors.New("usage: packages <version> <checksums.txt> <out dir>")
	}
	f, err := os.Open(args[1])
	if err != nil {
		return err
	}
	defer f.Close()
	r, err := parse(args[0], f)
	if err != nil {
		return err
	}
	return r.write(args[2])
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "packages:", err)
		os.Exit(1)
	}
}
