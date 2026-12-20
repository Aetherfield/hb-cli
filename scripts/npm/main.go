// Command npm writes the npm packages for a published release, from its version
// and the directory its archives were downloaded to.
//
//	go run ./scripts/npm 0.2.4 archives out
//
// out gets a directory for @aetherfield/hb, which only starts the program, and
// one for each system, which holds the program. npm installs the one whose os
// and cpu match. No package has an install script.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed hb.js
var launcher string

//go:embed README.md
var readme string

const name = "@aetherfield/hb"

var versionRe = regexp.MustCompile(`^\d{1,5}\.\d{1,5}\.\d{1,5}$`)

// targets are the systems, as npm and as the archives call them.
var targets = []struct{ os, cpu, archive string }{
	{"darwin", "arm64", "darwin_arm64.tar.gz"},
	{"darwin", "x64", "darwin_amd64.tar.gz"},
	{"linux", "arm64", "linux_arm64.tar.gz"},
	{"linux", "x64", "linux_amd64.tar.gz"},
	{"win32", "arm64", "windows_arm64.zip"},
	{"win32", "x64", "windows_amd64.zip"},
}

type manifest struct {
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	Description     string            `json:"description"`
	Homepage        string            `json:"homepage"`
	Bugs            string            `json:"bugs"`
	Repository      map[string]string `json:"repository"`
	License         string            `json:"license"`
	OS              []string          `json:"os,omitempty"`
	CPU             []string          `json:"cpu,omitempty"`
	Bin             map[string]string `json:"bin,omitempty"`
	Engines         map[string]string `json:"engines,omitempty"`
	Optional        map[string]string `json:"optionalDependencies,omitempty"`
	PreferUnplugged bool              `json:"preferUnplugged,omitempty"`
}

func newManifest(name, version, description string) manifest {
	const repo = "https://github.com/Aetherfield/hb-cli"
	return manifest{
		Name: name, Version: version, Description: description,
		Homepage: repo, Bugs: repo + "/issues", License: "MIT",
		// provenance is refused when this is not the repository that publishes
		Repository: map[string]string{"type": "git", "url": "git+" + repo + ".git"},
	}
}

// unpack gives the regular files of a .tar.gz or .zip by name.
func unpack(file string) (map[string][]byte, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	if strings.HasSuffix(file, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if !f.Mode().IsRegular() {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			files[f.Name], err = io.ReadAll(r)
			r.Close()
			if err != nil {
				return nil, err
			}
		}
		return files, nil
	}
	g, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	for t := tar.NewReader(g); ; {
		h, err := t.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if files[h.Name], err = io.ReadAll(t); err != nil {
			return nil, err
		}
	}
}

func write(dir string, m manifest, files map[string][]byte) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	files["package.json"] = append(b, '\n')
	for to, b := range files {
		if !filepath.IsLocal(filepath.FromSlash(to)) {
			return fmt.Errorf("%q leaves the package", to)
		}
		p := filepath.Join(dir, filepath.FromSlash(to))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if path.Dir(to) == "bin" {
			mode = 0o755
		}
		if err := os.WriteFile(p, b, mode); err != nil {
			return err
		}
	}
	return nil
}

func run(args []string) error {
	if len(args) != 3 {
		return errors.New("usage: npm <version> <archives dir> <out dir>")
	}
	version, archives, out := strings.TrimPrefix(args[0], "v"), args[1], args[2]
	if !versionRe.MatchString(version) {
		return fmt.Errorf("%q is not a release version", args[0])
	}
	main := newManifest(name, version, "LINUX DO 红包命令行工具：看红包、领红包、玩矿洞夺宝")
	main.Bin = map[string]string{"hb": "bin/hb.js"}
	main.Engines = map[string]string{"node": ">=18"}
	main.Optional = map[string]string{}
	var license []byte
	for _, t := range targets {
		archive := "hb_" + version + "_" + t.archive
		files, err := unpack(filepath.Join(archives, archive))
		if err != nil {
			return err
		}
		exe := "hb"
		if t.os == "win32" {
			exe = "hb.exe"
		}
		if len(files[exe]) == 0 || len(files["LICENSE"]) == 0 {
			return fmt.Errorf("%s has no %s or no LICENSE", archive, exe)
		}
		license = files["LICENSE"]
		files["bin/"+exe] = files[exe]
		delete(files, exe)
		system := t.os + "-" + t.cpu
		pkg := name + "-" + system
		files["README.md"] = []byte("# " + pkg + "\n\nThe " + system + " program of [" + name + "](https://www.npmjs.com/package/" + name + "). Install that package instead.\n")
		m := newManifest(pkg, version, "The "+system+" program of "+name)
		m.OS, m.CPU, m.PreferUnplugged = []string{t.os}, []string{t.cpu}, true
		if err := write(filepath.Join(out, "hb-"+system), m, files); err != nil {
			return err
		}
		main.Optional[pkg] = version
	}
	lf := func(s string) []byte { return []byte(strings.ReplaceAll(s, "\r\n", "\n")) } // a Windows checkout
	return write(filepath.Join(out, "hb"), main, map[string][]byte{
		"bin/hb.js": lf(launcher), "README.md": lf(readme), "LICENSE": license,
	})
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "npm:", err)
		os.Exit(1)
	}
}
