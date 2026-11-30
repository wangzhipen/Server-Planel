package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"golang.org/x/crypto/scrypt"
)

// Reading the panel's encrypted backup bundles. The format is the panel's
// (internal/panelbackup/crypt.go): magic | salt(16) | nonce prefix(8) |
// chunks of length(4) | AES-256-GCM, the last one marked in its nonce.

var (
	copyMagic      = []byte("SPBK1\n")
	errCopyDamaged = errors.New("the file is damaged or the recovery code does not open it")
)

const (
	copyChunk    = 1 << 20
	copyLastFlag = uint32(1) << 31
)

// decryptCopy writes the bundle inside encrypted to out. What was written
// before an error must be discarded.
func decryptCopy(out io.Writer, encrypted io.Reader, code string) error {
	reader := bufio.NewReaderSize(encrypted, copyChunk)
	header := make([]byte, len(copyMagic)+24)
	if _, err := io.ReadFull(reader, header); err != nil || !bytes.HasPrefix(header, copyMagic) {
		return errCopyDamaged
	}
	header = header[len(copyMagic):]
	key, err := scrypt.Key([]byte(code), header[:16], 1<<15, 8, 1, 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, 12)
	copy(nonce, header[16:])
	length := make([]byte, 4)
	sealed := make([]byte, copyChunk+aead.Overhead())
	plain := make([]byte, 0, copyChunk)
	for counter := uint32(0); counter < copyLastFlag; counter++ {
		if _, err := io.ReadFull(reader, length); err != nil {
			return errCopyDamaged
		}
		size := binary.BigEndian.Uint32(length)
		if int(size) > len(sealed) {
			return errCopyDamaged
		}
		if _, err := io.ReadFull(reader, sealed[:size]); err != nil {
			return errCopyDamaged
		}
		last := false
		binary.BigEndian.PutUint32(nonce[8:], counter)
		opened, err := aead.Open(plain[:0], nonce, sealed[:size], nil)
		if err != nil {
			last = true
			binary.BigEndian.PutUint32(nonce[8:], counter|copyLastFlag)
			if opened, err = aead.Open(plain[:0], nonce, sealed[:size], nil); err != nil {
				return errCopyDamaged
			}
		}
		if _, err := out.Write(opened); err != nil {
			return err
		}
		if last {
			if _, err := reader.Peek(1); err != io.EOF {
				return errCopyDamaged
			}
			return nil
		}
	}
	return errCopyDamaged
}

// checkBundle reads a plaintext bundle to its end and checks that every file
// in it has the digest SHA256SUMS gives and that a restore has what it needs.
func checkBundle(plain io.Reader) error {
	compressed, err := gzip.NewReader(plain)
	if err != nil {
		return fmt.Errorf("the bundle is not a gzip archive: %w", err)
	}
	reader := tar.NewReader(compressed)
	found, sums := map[string]string{}, map[string]string{}
	hasKey := false
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("the bundle's archive cannot be read: %w", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		hash := sha256.New()
		switch name {
		case "SHA256SUMS", "etc/server-panel.env":
			if header.Size > 4<<20 {
				return errors.New("the bundle's " + name + " is too large")
			}
			data, err := io.ReadAll(reader)
			if err != nil {
				return err
			}
			hash.Write(data)
			for _, line := range strings.Split(string(data), "\n") {
				if name == "etc/server-panel.env" {
					if value, ok := strings.CutPrefix(line, "PANEL_CREDENTIAL_ENCRYPTION_KEY="); ok && strings.TrimSpace(value) != "" {
						hasKey = true
					}
				} else if sum, file, ok := strings.Cut(line, "  "); ok {
					sums[path.Clean(strings.TrimPrefix(strings.TrimSpace(file), "./"))] = sum
				}
			}
		default:
			if _, err := io.Copy(hash, reader); err != nil {
				return fmt.Errorf("the bundle's %s cannot be read: %w", name, err)
			}
		}
		found[name] = hex.EncodeToString(hash.Sum(nil))
	}
	// The gzip checksum comes after the archive's end.
	if _, err := io.Copy(io.Discard, compressed); err != nil {
		return fmt.Errorf("the bundle's end is damaged: %w", err)
	}
	// Recordings and stored backups come in a bundle of their own.
	main := "database.dump"
	if found["panel-files.json"] != "" {
		main = "panel-files.json"
	} else if found[main] == "" || !hasKey {
		return errors.New("the bundle has no database dump or no credential key")
	}
	if sums[main] == "" {
		return errors.New("the bundle has no checksums")
	}
	for name, sum := range sums {
		if found[name] != sum {
			return fmt.Errorf("the bundle's %s does not match its checksum", name)
		}
	}
	return nil
}

// verifyCopy opens a stored copy with the code and checks everything in it;
// it returns the bundle's own digest, which the panel lists.
func verifyCopy(file, code string) (string, error) {
	in, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer in.Close()
	hash := sha256.New()
	reader, writer := io.Pipe()
	checked := make(chan error, 1)
	go func() {
		err := checkBundle(reader)
		// Read what is left, so decryption (and the digest) reach the end.
		_, _ = io.Copy(io.Discard, reader)
		checked <- err
	}()
	err = decryptCopy(io.MultiWriter(hash, writer), in, code)
	writer.CloseWithError(err)
	if bundleErr := <-checked; err == nil {
		err = bundleErr
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// newRecoveryCode makes the code copies are encrypted with: 125 random bits
// in letters and digits that are hard to mistake for each other.
func newRecoveryCode() string {
	const alphabet = "ABCDEFGHJKMNPQRSTVWXYZ0123456789"
	raw := make([]byte, 25)
	_, _ = rand.Read(raw)
	var code strings.Builder
	for index, value := range raw {
		if index > 0 && index%5 == 0 {
			code.WriteByte('-')
		}
		code.WriteByte(alphabet[value&31])
	}
	return code.String()
}
