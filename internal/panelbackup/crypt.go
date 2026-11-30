// Package panelbackup handles the panel's own disaster-recovery bundles: the
// passphrase encryption used when a bundle leaves the server, and the listing
// the settings page shows. The bundles themselves are written by the root
// script deploy/panel-backup.sh, which can reach pg_dump and /etc.
package panelbackup

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/scrypt"
)

// Magic starts every encrypted bundle. The format is
//
//	magic | salt(16) | nonce prefix(8) | chunks
//
// and each chunk is length(4) | AES-256-GCM(sealed). The 12-byte nonce is the
// prefix plus a 4-byte counter whose top bit marks the last chunk, so a cut
// or reordered file fails to decrypt instead of yielding a short bundle.
var Magic = []byte("SPBK1\n")

const (
	chunkSize = 1 << 20
	lastFlag  = uint32(1) << 31
)

var (
	ErrPassphrase = errors.New("口令错误或文件已损坏")
	ErrFormat     = errors.New("不是面板加密备份文件")
	ErrWeak       = errors.New("口令至少需要 8 个字符")
)

func deriveKey(passphrase string, salt []byte) ([]byte, error) {
	return scrypt.Key([]byte(passphrase), salt, 1<<15, 8, 1, 32)
}

func newAEAD(passphrase string, salt []byte) (cipher.AEAD, error) {
	key, err := deriveKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonce(prefix []byte, counter uint32, last bool) []byte {
	value := make([]byte, 12)
	copy(value, prefix)
	if last {
		counter |= lastFlag
	}
	binary.BigEndian.PutUint32(value[8:], counter)
	return value
}

// Encrypt copies plain to out, encrypted with the passphrase.
func Encrypt(out io.Writer, plain io.Reader, passphrase string) error {
	header := make([]byte, 24)
	if _, err := rand.Read(header); err != nil {
		return err
	}
	return encrypt(out, plain, passphrase, header, 0)
}

// Resume is how much of an encrypted bundle a computer already has.
type Resume struct {
	Header []byte // the file's first bytes: magic, salt and nonce prefix
	Chunks uint32 // whole chunks after it
}

// Valid reports whether the rest of a bundle of this size can be sent: at
// least its last chunk must be missing.
func (r Resume) Valid(size int64) bool {
	return len(r.Header) == len(Magic)+24 && IsEncrypted(r.Header) && r.Chunks > 0 && int64(r.Chunks)*chunkSize < size
}

// EncryptRest writes what follows the chunks a computer already has, so the
// two parts together are one file. The caller makes sure the bundle is the
// one the first part came from: a nonce is never used for other contents.
func EncryptRest(out io.Writer, plain io.ReadSeeker, passphrase string, resume Resume) error {
	if _, err := plain.Seek(int64(resume.Chunks)*chunkSize, io.SeekStart); err != nil {
		return err
	}
	return encrypt(out, plain, passphrase, resume.Header[len(Magic):], resume.Chunks)
}

func encrypt(out io.Writer, plain io.Reader, passphrase string, header []byte, first uint32) error {
	if len([]rune(passphrase)) < 8 {
		return ErrWeak
	}
	aead, err := newAEAD(passphrase, header[:16])
	if err != nil {
		return err
	}
	if first == 0 {
		if _, err := out.Write(append(append([]byte{}, Magic...), header...)); err != nil {
			return err
		}
	}
	reader := bufio.NewReaderSize(plain, chunkSize)
	buffer := make([]byte, chunkSize)
	for counter := first; ; counter++ {
		if counter >= lastFlag {
			return errors.New("backup is too large to encrypt")
		}
		n, readErr := io.ReadFull(reader, buffer)
		if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
			return readErr
		}
		last := readErr != nil
		if !last {
			if _, peekErr := reader.Peek(1); peekErr == io.EOF {
				last = true
			}
		}
		sealed := aead.Seal(nil, nonce(header[16:], counter, last), buffer[:n], nil)
		length := make([]byte, 4)
		binary.BigEndian.PutUint32(length, uint32(len(sealed)))
		if _, err := out.Write(append(length, sealed...)); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// IsEncrypted reports whether the start of a file is an encrypted bundle.
func IsEncrypted(start []byte) bool { return bytes.HasPrefix(start, Magic) }

// Decrypt reverses Encrypt. It fails on a wrong passphrase, a damaged or a
// truncated file; what was written to out before a failure must be discarded.
func Decrypt(out io.Writer, encrypted io.Reader, passphrase string) error {
	reader := bufio.NewReader(encrypted)
	header := make([]byte, len(Magic)+24)
	if _, err := io.ReadFull(reader, header); err != nil || !IsEncrypted(header) {
		return ErrFormat
	}
	header = header[len(Magic):]
	aead, err := newAEAD(passphrase, header[:16])
	if err != nil {
		return err
	}
	for counter := uint32(0); counter < lastFlag; counter++ {
		length := make([]byte, 4)
		if _, err := io.ReadFull(reader, length); err != nil {
			return ErrPassphrase
		}
		size := binary.BigEndian.Uint32(length)
		if size > chunkSize+uint32(aead.Overhead()) {
			return ErrPassphrase
		}
		sealed := make([]byte, size)
		if _, err := io.ReadFull(reader, sealed); err != nil {
			return ErrPassphrase
		}
		if plain, err := aead.Open(nil, nonce(header[16:], counter, false), sealed, nil); err == nil {
			if _, err := out.Write(plain); err != nil {
				return err
			}
			continue
		}
		plain, err := aead.Open(nil, nonce(header[16:], counter, true), sealed, nil)
		if err != nil {
			return ErrPassphrase
		}
		if _, err := out.Write(plain); err != nil {
			return err
		}
		if _, err := reader.Peek(1); err != io.EOF {
			return ErrPassphrase
		}
		return nil
	}
	return ErrPassphrase
}
