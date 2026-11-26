package auditcase

import (
	"archive/zip"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// Part is one file of an evidence package, written as it streams.
type Part struct {
	Name  string
	Write func(w io.Writer) error
}

// JSONPart writes value as indented JSON.
func JSONPart(name string, value any) Part {
	return Part{Name: name, Write: func(w io.Writer) error {
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	}}
}

// LinesPart writes each item as one JSON line.
func LinesPart[T any](name string, items []T) Part {
	return Part{Name: name, Write: func(w io.Writer) error {
		encoder := json.NewEncoder(w)
		for _, item := range items {
			if err := encoder.Encode(item); err != nil {
				return err
			}
		}
		return nil
	}}
}

// FilePart copies a file from disk.
func FilePart(name, path string) Part {
	return Part{Name: name, Write: func(w io.Writer) error {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(w, file)
		return err
	}}
}

// TextPart writes fixed text.
func TextPart(name, text string) Part {
	return Part{Name: name, Write: func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	}}
}

// Manifest lists every file of a package with its SHA-256.
type Manifest struct {
	Format    string            `json:"format"`
	Kind      string            `json:"kind"`
	Title     string            `json:"title"`
	CreatedAt time.Time         `json:"createdAt"`
	CreatedBy string            `json:"createdBy"`
	Files     map[string]string `json:"files"`
	Sizes     map[string]int64  `json:"sizes"`
}

const (
	manifestFormat = "server-panel-evidence/1"
	manifestName   = "manifest.json"
	signatureName  = "manifest.sig"
)

// Sign is the hex HMAC-SHA256 of the manifest bytes.
func Sign(key, manifest []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(manifest)
	return hex.EncodeToString(mac.Sum(nil))
}

type hashWriter struct {
	w    io.Writer
	hash io.Writer
	n    int64
}

func (h *hashWriter) Write(p []byte) (int, error) {
	n, err := h.w.Write(p)
	h.hash.Write(p[:n])
	h.n += int64(n)
	return n, err
}

// WritePackage streams a ZIP of the parts, then manifest.json (the SHA-256
// of every part) and manifest.sig (the manifest signed with key; left out
// when the panel has no key).
func WritePackage(w io.Writer, kind, title, by string, at time.Time, key []byte, parts []Part) error {
	archive := zip.NewWriter(w)
	manifest := Manifest{Format: manifestFormat, Kind: kind, Title: title, CreatedAt: at.UTC(), CreatedBy: by, Files: map[string]string{}, Sizes: map[string]int64{}}
	for _, part := range parts {
		if part.Name == manifestName || part.Name == signatureName || manifest.Files[part.Name] != "" {
			return fmt.Errorf("evidence part %q is reserved or repeated", part.Name)
		}
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: part.Name, Method: zip.Deflate, Modified: at})
		if err != nil {
			return err
		}
		hash := sha256.New()
		counter := &hashWriter{w: entry, hash: hash}
		if err := part.Write(counter); err != nil {
			return fmt.Errorf("evidence %s: %w", part.Name, err)
		}
		manifest.Files[part.Name] = hex.EncodeToString(hash.Sum(nil))
		manifest.Sizes[part.Name] = counter.n
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: manifestName, Method: zip.Deflate, Modified: at})
	if err != nil {
		return err
	}
	if _, err := entry.Write(raw); err != nil {
		return err
	}
	if len(key) > 0 {
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: signatureName, Method: zip.Store, Modified: at})
		if err != nil {
			return err
		}
		if _, err := io.WriteString(entry, Sign(key, raw)+"\n"); err != nil {
			return err
		}
	}
	return archive.Close()
}

// Check is the result of verifying a package.
type Check struct {
	// Intact: every listed file is present with its hash and nothing else
	// was added.
	Intact bool `json:"intact"`
	// Signature is "valid", "invalid", "missing" or "unchecked" (the panel
	// has no key).
	Signature string    `json:"signature"`
	Kind      string    `json:"kind,omitempty"`
	Title     string    `json:"title,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	CreatedBy string    `json:"createdBy,omitempty"`
	Files     int       `json:"files"`
	Changed   []string  `json:"changed"`
	Missing   []string  `json:"missing"`
	Extra     []string  `json:"extra"`
	Problem   string    `json:"problem,omitempty"`
}

// ErrNotPackage means the upload is not an evidence package.
var ErrNotPackage = errors.New("not an evidence package")

// maxEntry bounds what verification reads per file; maxTotalVerify bounds
// cumulative decompressed bytes across the entire archive to block ZIP bombs.
const (
	maxEntry       = 2 << 30
	maxTotalVerify = 1 << 30
)

// Verify checks a package: every file against the manifest and the
// manifest against its signature.
func Verify(reader io.ReaderAt, size int64, key []byte) (Check, error) {
	check := Check{Changed: []string{}, Missing: []string{}, Extra: []string{}}
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return check, ErrNotPackage
	}
	files := map[string]*zip.File{}
	for _, file := range archive.File {
		if _, dup := files[file.Name]; dup {
			return check, ErrNotPackage
		}
		files[file.Name] = file
	}
	manifestFile := files[manifestName]
	if manifestFile == nil {
		return check, ErrNotPackage
	}
	raw, err := readEntry(manifestFile, 16<<20)
	if err != nil {
		return check, ErrNotPackage
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest.Format != manifestFormat {
		return check, ErrNotPackage
	}
	check.Kind, check.Title, check.CreatedAt, check.CreatedBy = manifest.Kind, manifest.Title, manifest.CreatedAt, manifest.CreatedBy
	check.Files = len(manifest.Files)
	switch sigFile := files[signatureName]; {
	case sigFile == nil:
		check.Signature = "missing"
	case len(key) == 0:
		check.Signature = "unchecked"
	default:
		sig, err := readEntry(sigFile, 1024)
		if err == nil && hmac.Equal([]byte(strings.TrimSpace(string(sig))), []byte(Sign(key, raw))) {
			check.Signature = "valid"
		} else {
			check.Signature = "invalid"
		}
	}
	names := make([]string, 0, len(manifest.Files))
	for name := range manifest.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	remaining := int64(maxTotalVerify)
	for _, name := range names {
		file := files[name]
		if file == nil {
			check.Missing = append(check.Missing, name)
			continue
		}
		if remaining <= 0 {
			check.Changed = append(check.Changed, name)
			continue
		}
		body, err := file.Open()
		if err != nil {
			check.Changed = append(check.Changed, name)
			continue
		}
		limit := min(int64(maxEntry), remaining)
		hash := sha256.New()
		written, err := io.Copy(hash, io.LimitReader(body, limit+1))
		body.Close()
		remaining -= written
		if err != nil || written > limit || hex.EncodeToString(hash.Sum(nil)) != manifest.Files[name] {
			check.Changed = append(check.Changed, name)
		}
	}
	for name := range files {
		if name != manifestName && name != signatureName && manifest.Files[name] == "" {
			check.Extra = append(check.Extra, name)
		}
	}
	sort.Strings(check.Extra)
	check.Intact = len(check.Changed) == 0 && len(check.Missing) == 0 && len(check.Extra) == 0
	switch {
	case !check.Intact:
		check.Problem = "files differ from the manifest"
	case check.Signature == "invalid":
		check.Problem = "the manifest signature does not match"
	}
	return check, nil
}

func readEntry(file *zip.File, limit int64) ([]byte, error) {
	body, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var buffer bytes.Buffer
	if _, err := io.Copy(&buffer, io.LimitReader(body, limit+1)); err != nil {
		return nil, err
	}
	if int64(buffer.Len()) > limit {
		return nil, errors.New("entry too large")
	}
	return buffer.Bytes(), nil
}
