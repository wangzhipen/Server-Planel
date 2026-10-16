package fileaccess

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveRoundTrip(t *testing.T) {
	root := t.TempDir()
	site := filepath.Join(root, "site")
	_ = os.MkdirAll(filepath.Join(site, "css", "empty"), 0o755)
	_ = os.WriteFile(filepath.Join(site, "index.html"), []byte("<h1>hi</h1>"), 0o644)
	_ = os.WriteFile(filepath.Join(site, "css", "a.css"), bytes.Repeat([]byte("x"), 5000), 0o644)
	_ = os.WriteFile(filepath.Join(root, "notes.txt"), []byte("n"), 0o644)
	for _, name := range []string{"pack.zip", "pack.tar.gz", "pack.tar"} {
		archive := filepath.Join(root, name)
		result, err := CreateArchive(OSArchiveFS{}, []string{site, filepath.Join(root, "notes.txt")}, archive)
		if err != nil || result.Files != 3 || result.Dirs != 3 {
			t.Fatalf("%s create %+v %v", name, result, err)
		}
		if _, err := CreateArchive(OSArchiveFS{}, []string{site}, archive); !errors.Is(err, ErrArchiveExists) {
			t.Fatalf("%s must not overwrite: %v", name, err)
		}
		out := filepath.Join(root, "out-"+name)
		result, err = ExtractArchive(OSArchiveFS{}, archive, out)
		if err != nil || result.Files != 3 {
			t.Fatalf("%s extract %+v %v", name, result, err)
		}
		data, _ := os.ReadFile(filepath.Join(out, "site", "css", "a.css"))
		if len(data) != 5000 {
			t.Fatalf("%s content", name)
		}
		if info, err := os.Stat(filepath.Join(out, "site", "css", "empty")); err != nil || !info.IsDir() {
			t.Fatalf("%s empty dir kept", name)
		}
		if _, err := ExtractArchive(OSArchiveFS{}, archive, out); !errors.Is(err, ErrArchiveExists) {
			t.Fatalf("%s extract must not merge into an existing folder", name)
		}
	}
	if _, err := CreateArchive(OSArchiveFS{}, []string{site}, filepath.Join(root, "x.rar")); !errors.Is(err, ErrArchiveFormat) {
		t.Fatal("format")
	}
}

func TestExtractRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("ok.txt")
	_, _ = f.Write([]byte("ok"))
	f, _ = w.Create("../evil.txt")
	_, _ = f.Write([]byte("evil"))
	_ = w.Close()
	_ = os.WriteFile(filepath.Join(root, "bad.zip"), buf.Bytes(), 0o644)
	if _, err := ExtractArchive(OSArchiveFS{}, filepath.Join(root, "bad.zip"), filepath.Join(root, "out")); !errors.Is(err, ErrArchiveUnsafe) {
		t.Fatalf("zip slip must be refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "evil.txt")); err == nil {
		t.Fatal("evil file written")
	}
	if _, err := os.Stat(filepath.Join(root, "out")); err == nil {
		t.Fatal("partial output must be removed")
	}

	buf.Reset()
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: "link", Linkname: "/etc/passwd"})
	_ = tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "/abs.txt", Size: 1, Mode: 0o644})
	_, _ = tw.Write([]byte("a"))
	_ = tw.Close()
	_ = os.WriteFile(filepath.Join(root, "bad.tar"), buf.Bytes(), 0o644)
	if _, err := ExtractArchive(OSArchiveFS{}, filepath.Join(root, "bad.tar"), filepath.Join(root, "out2")); !errors.Is(err, ErrArchiveUnsafe) {
		t.Fatalf("absolute names must be refused: %v", err)
	}
	for _, name := range []string{"a/../../b", "C:/x", "..", `a\..\..\b`} {
		if _, err := safeEntry(name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
}
