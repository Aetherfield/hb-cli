// Command licenses writes the licence texts of Go and of every module linked
// into hb, on all release targets, to one file that ships in the archives.
// It fails when a module has no licence file, so a release cannot miss one.
//
//	go run ./scripts/licenses docs/licenses/GO-MODULES.txt
package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	targets     = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}
	licenceName = regexp.MustCompile(`(?i)^(licen[sc]e|copying|unlicense)`)
	noticeName  = regexp.MustCompile(`(?i)^(notice|patents|copyright)`)
	sourceName  = regexp.MustCompile(`(?i)\.(go|s|c|h)$`)
)

// go-localereader says MIT in its README, but its LICENSE file was added after
// v0.0.1 (mattn/go-localereader#2). This is that file, from the repository.
//
//go:embed missing/go-localereader-LICENSE
var localereader []byte

// missing holds the licences of module versions published without the file.
var missing = map[string][]byte{"github.com/mattn/go-localereader v0.0.1": localereader}

type module struct {
	Path, Version, Dir string
	Main               bool
	Replace            *module
}

type pkg struct {
	Dir    string
	Module *module
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/licenses <output file>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	// directories to look in, by module
	dirs := map[string]map[string]bool{}
	roots := map[string]string{}
	for _, t := range targets {
		if err := linked(t, dirs, roots); err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
	}
	if len(dirs) == 0 {
		return errors.New("no modules found")
	}

	var b bytes.Buffer
	b.WriteString("hb is linked with Go and the modules below. Their licences follow.\n")
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	if err := section(&b, "Go standard library and runtime", strings.TrimSpace(string(goroot)), nil); err != nil {
		return err
	}
	names := make([]string, 0, len(dirs))
	for n := range dirs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := section(&b, n, roots[n], dirs[n]); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, b.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: Go and %d modules\n", out, len(names))
	return nil
}

// linked adds the modules hb links on one target, and for each the directories
// from its linked packages up to its root.
func linked(target string, dirs map[string]map[string]bool, roots map[string]string) error {
	goos, goarch, _ := strings.Cut(target, "/")
	cmd := exec.Command("go", "list", "-deps", "-json=Dir,Module", "./cmd/hb")
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	list, err := cmd.Output()
	if err != nil {
		return err
	}
	for dec := json.NewDecoder(bytes.NewReader(list)); ; {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		m := p.Module
		if m == nil || m.Main {
			continue
		}
		name := m.Path + " " + m.Version
		if m.Replace != nil {
			m = m.Replace
			name += " => " + strings.TrimSpace(m.Path+" "+m.Version)
		}
		if dirs[name] == nil {
			dirs[name], roots[name] = map[string]bool{}, m.Dir
		}
		for d := p.Dir; len(d) > len(m.Dir); d = filepath.Dir(d) {
			dirs[name][d] = true
		}
	}
}

func section(b *bytes.Buffer, name, root string, dirs map[string]bool) error {
	all := []string{root}
	for d := range dirs {
		all = append(all, d)
	}
	sort.Strings(all)
	fmt.Fprintf(b, "\n%s\n%s\n", strings.Repeat("=", 80), name)
	found := false
	for _, d := range all {
		entries, err := os.ReadDir(d)
		if err != nil {
			return err
		}
		for _, e := range entries {
			n := e.Name()
			licence := licenceName.MatchString(n)
			if e.IsDir() || sourceName.MatchString(n) || !licence && !noticeName.MatchString(n) {
				continue
			}
			text, err := os.ReadFile(filepath.Join(d, n))
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, filepath.Join(d, n))
			if err != nil {
				return err
			}
			found = found || licence && d == root
			fmt.Fprintf(b, "\n--- %s\n\n%s\n", filepath.ToSlash(rel), bytes.TrimSpace(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))))
		}
	}
	if text := missing[name]; !found && text != nil {
		fmt.Fprintf(b, "\n--- LICENSE (from the module's repository)\n\n%s\n", bytes.TrimSpace(text))
		found = true
	}
	if !found {
		return fmt.Errorf("%s has no licence file in %s", name, root)
	}
	return nil
}
