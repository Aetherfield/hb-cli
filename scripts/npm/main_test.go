package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// archive writes a release archive in which every file holds the archive's name.
func archive(t *testing.T, dir, file string, extra ...string) {
	t.Helper()
	exe := "hb"
	if strings.HasSuffix(file, ".zip") {
		exe = "hb.exe"
	}
	names := append([]string{exe, "LICENSE", "README.md", "docs/THIRD_PARTY.md"}, extra...)
	var b bytes.Buffer
	if exe == "hb.exe" {
		z := zip.NewWriter(&b)
		for _, n := range names {
			w, err := z.Create(n)
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(file))
		}
		z.Close()
	} else {
		g := gzip.NewWriter(&b)
		w := tar.NewWriter(g)
		for _, n := range names {
			if err := w.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(file))}); err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(file))
		}
		w.Close()
		g.Close()
	}
	if err := os.WriteFile(filepath.Join(dir, file), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func archives(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, x := range targets {
		archive(t, dir, "hb_1.2.3_"+x.archive)
	}
	return dir
}

func readManifest(t *testing.T, dir string) (m manifest) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEachSystemGetsItsProgram(t *testing.T) {
	out := t.TempDir()
	if err := run([]string{"v1.2.3", archives(t), out}); err != nil {
		t.Fatal(err)
	}
	main := readManifest(t, filepath.Join(out, "hb"))
	if main.Name != "@aetherfield/hb" || main.Version != "1.2.3" || len(main.Optional) != len(targets) {
		t.Errorf("%+v", main)
	}
	if _, err := os.Stat(filepath.Join(out, "hb", filepath.FromSlash(main.Bin["hb"]))); err != nil {
		t.Error(err)
	}
	for _, x := range targets {
		dir := filepath.Join(out, "hb-"+x.os+"-"+x.cpu)
		m := readManifest(t, dir)
		if m.Name != "@aetherfield/hb-"+x.os+"-"+x.cpu || main.Optional[m.Name] != m.Version || m.OS[0] != x.os || m.CPU[0] != x.cpu || m.Bin != nil {
			t.Errorf("%+v", m)
		}
		exe := "bin/hb"
		if x.os == "win32" {
			exe = "bin/hb.exe"
		}
		if b, err := os.ReadFile(filepath.Join(dir, exe)); err != nil || string(b) != "hb_1.2.3_"+x.archive {
			t.Errorf("%s %s: %q, %v", x.os, x.cpu, b, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "docs", "THIRD_PARTY.md")); err != nil {
			t.Error(err)
		}
	}
}

func TestRefuses(t *testing.T) {
	if run([]string{"1.2.3-rc1", archives(t), t.TempDir()}) == nil {
		t.Error("took a version that is no release")
	}
	if run([]string{"1.2.4", archives(t), t.TempDir()}) == nil {
		t.Error("wrote packages for archives that are not there")
	}
	dir := archives(t)
	archive(t, dir, "hb_1.2.3_linux_amd64.tar.gz", "../evil")
	if run([]string{"1.2.3", dir, t.TempDir()}) == nil {
		t.Error("wrote a file outside the package")
	}
}
