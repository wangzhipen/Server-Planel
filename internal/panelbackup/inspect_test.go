package panelbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type entry struct {
	name string
	body []byte
	kind byte
}

func certPair(t *testing.T) ([]byte, []byte) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "panel"}, NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func goodFiles(t *testing.T) map[string][]byte {
	cert, key := certPair(t)
	return map[string][]byte{
		"database.dump":                 []byte("PGDMP"),
		"etc/server-panel.env":          []byte("export PANEL_CREDENTIAL_ENCRYPTION_KEY='abc123'\n"),
		"etc/server-panel/tls-cert.pem": cert,
		"etc/server-panel/tls-key.pem":  key,
	}
}

// archive builds a bundle; sums lists the files SHA256SUMS should cover
// (nil: all of them, correctly).
func archive(t *testing.T, files map[string][]byte, extra []entry, sums *string) string {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var listing strings.Builder
	for _, name := range names {
		sum := sha256.Sum256(files[name])
		fmt.Fprintf(&listing, "%s  ./%s\n", hex.EncodeToString(sum[:]), name)
	}
	if sums != nil {
		listing.Reset()
		listing.WriteString(*sums)
	}
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	tw := tar.NewWriter(gz)
	write := func(e entry) {
		header := &tar.Header{Name: e.name, Mode: 0o600, Typeflag: e.kind, Size: int64(len(e.body))}
		if e.kind == tar.TypeSymlink {
			header.Linkname, header.Size = "/etc/passwd", 0
		}
		if e.kind == tar.TypeDir {
			header.Size = 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			_, _ = tw.Write(e.body)
		}
	}
	write(entry{name: "./", kind: tar.TypeDir})
	for _, name := range names {
		write(entry{name: "./" + name, body: files[name], kind: tar.TypeReg})
	}
	write(entry{name: "./SHA256SUMS", body: []byte(listing.String()), kind: tar.TypeReg})
	for _, e := range extra {
		write(e)
	}
	_ = tw.Close()
	_ = gz.Close()
	path := filepath.Join(t.TempDir(), "panel-backup.tar.gz")
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUnpackChecksABundleLikePanelRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	contents, err := Unpack(ctx, archive(t, goodFiles(t), []entry{{name: "./data/tls/link", kind: tar.TypeSymlink}}, nil), dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if contents.Checksummed != 4 || !contents.CredentialKey || contents.DumpBytes != 5 || len(contents.Certificates) != 1 || contents.Dump != filepath.Join(dir, "database.dump") {
		t.Fatalf("contents %+v", contents)
	}
	if _, err := os.Lstat(filepath.Join(dir, "data/tls/link")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a symlink was extracted")
	}

	bad := map[string]func() (Contents, error){
		"traversal": func() (Contents, error) {
			return Unpack(ctx, archive(t, goodFiles(t), []entry{{name: "../escape", body: []byte("x"), kind: tar.TypeReg}}, nil), t.TempDir(), 1<<20)
		},
		"absolute": func() (Contents, error) {
			return Unpack(ctx, archive(t, goodFiles(t), []entry{{name: "/etc/evil", body: []byte("x"), kind: tar.TypeReg}}, nil), t.TempDir(), 1<<20)
		},
		"checksum": func() (Contents, error) {
			wrong := strings.Repeat("0", 64) + "  ./database.dump\n"
			return Unpack(ctx, archive(t, goodFiles(t), nil, &wrong), t.TempDir(), 1<<20)
		},
		"listed but missing": func() (Contents, error) {
			files := goodFiles(t)
			sum := sha256.Sum256([]byte("gone"))
			listing := hex.EncodeToString(sum[:]) + "  ./etc/missing\n"
			return Unpack(ctx, archive(t, files, nil, &listing), t.TempDir(), 1<<20)
		},
		"duplicate": func() (Contents, error) {
			return Unpack(ctx, archive(t, goodFiles(t), []entry{{name: "./database.dump", body: []byte("other"), kind: tar.TypeReg}}, nil), t.TempDir(), 1<<20)
		},
		"too large": func() (Contents, error) {
			return Unpack(ctx, archive(t, goodFiles(t), nil, nil), t.TempDir(), 64)
		},
		"key not set": func() (Contents, error) {
			files := goodFiles(t)
			files["etc/server-panel.env"] = []byte("PANEL_CREDENTIAL_ENCRYPTION_KEY=abc\nPANEL_CREDENTIAL_ENCRYPTION_KEY=\"\"\n")
			return Unpack(ctx, archive(t, files, nil, nil), t.TempDir(), 1<<20)
		},
		"key without certificate": func() (Contents, error) {
			files := goodFiles(t)
			delete(files, "etc/server-panel/tls-cert.pem")
			return Unpack(ctx, archive(t, files, nil, nil), t.TempDir(), 1<<20)
		},
		"not a certificate": func() (Contents, error) {
			files := goodFiles(t)
			files["etc/server-panel/tls-cert.pem"] = []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")
			return Unpack(ctx, archive(t, files, nil, nil), t.TempDir(), 1<<20)
		},
		"not gzip": func() (Contents, error) {
			path := filepath.Join(t.TempDir(), "x.tar.gz")
			_ = os.WriteFile(path, []byte("plain text"), 0o600)
			return Unpack(ctx, path, t.TempDir(), 1<<20)
		},
	}
	for name, run := range bad {
		if _, err := run(); !errors.Is(err, ErrBundle) {
			t.Errorf("%s: %v", name, err)
		} else if strings.Contains(err.Error(), "abc123") {
			t.Errorf("%s: the error shows the key", name)
		}
	}
}

func TestRestoreToolsOrderLikeSortV(t *testing.T) {
	dirs := []string{"/usr/lib/postgresql/9/bin", "/usr/lib/postgresql/16/bin", "/opt/server-panel/deps/postgresql/16.4/bin", "/usr/pgsql-13/bin"}
	sort.SliceStable(dirs, func(i, j int) bool { return versionAfter(dirs[i], dirs[j]) })
	if dirs[0] != "/opt/server-panel/deps/postgresql/16.4/bin" || dirs[len(dirs)-1] != "/usr/lib/postgresql/9/bin" {
		t.Fatalf("order %v", dirs)
	}
}
