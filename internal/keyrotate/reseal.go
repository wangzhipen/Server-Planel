// Package keyrotate moves every secret the panel sealed with its master key
// (PANEL_CREDENTIAL_ENCRYPTION_KEY) to a new key. It needs no list of where
// secrets live: it opens each text value with the old key, and AES-GCM's
// authentication tag means only real ciphertext opens, so nothing else is
// touched. Values are AES-256-GCM over base64(nonce||ciphertext), alone, after
// "sealed:", as a JSON envelope, or as string leaves inside JSON.
package keyrotate

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Resealer re-encrypts values from the old key to the new one.
type Resealer struct {
	old, next cipher.AEAD
}

// NewResealer takes both keys as the base64 text of 32 bytes.
func NewResealer(oldKey, newKey string) (*Resealer, error) {
	old, err := aead(oldKey)
	if err != nil {
		return nil, errors.New("the current key is not a base64 32-byte key")
	}
	next, err := aead(newKey)
	if err != nil {
		return nil, errors.New("the new key is not a base64 32-byte key")
	}
	if strings.TrimSpace(oldKey) == strings.TrimSpace(newKey) {
		return nil, errors.New("the new key is the same as the current key")
	}
	return &Resealer{old: old, next: next}, nil
}

func aead(encoded string) (cipher.AEAD, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(raw) != 32 {
		return nil, errors.New("invalid key")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// NewKey returns a fresh base64 32-byte key.
func NewKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

// Value returns value re-sealed with the new key and whether it held any
// secret. Values that hold none come back unchanged.
func (r *Resealer) Value(value string) (string, bool, error) {
	trimmed := strings.TrimSpace(value)
	switch {
	case trimmed == "":
		return value, false, nil
	case strings.HasPrefix(value, "sealed:"):
		inner, changed, err := r.Value(strings.TrimPrefix(value, "sealed:"))
		return "sealed:" + inner, changed, err
	case trimmed[0] == '{' || trimmed[0] == '[':
		return r.json(value)
	}
	return r.blob(value)
}

func (r *Resealer) blob(value string) (string, bool, error) {
	if len(value) < 40 {
		return value, false, nil
	}
	payload, err := base64.StdEncoding.DecodeString(value)
	size := r.old.NonceSize()
	if err != nil || len(payload) < size+r.old.Overhead() {
		return value, false, nil
	}
	plain, err := r.old.Open(nil, payload[:size], payload[size:], nil)
	if err != nil {
		return value, false, nil
	}
	sealed, err := r.seal(plain)
	return sealed, err == nil, err
}

func (r *Resealer) seal(plain []byte) (string, error) {
	nonce := make([]byte, r.next.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(append(nonce, r.next.Seal(nil, nonce, plain, nil)...)), nil
}

// envelope is the credential store's older JSON form.
type envelope struct {
	Version    int    `json:"version"`
	Algorithm  string `json:"algorithm"`
	IV         string `json:"iv"`
	Ciphertext string `json:"ciphertext"`
	Tag        string `json:"tag"`
}

func (r *Resealer) json(value string) (string, bool, error) {
	var old envelope
	if json.Unmarshal([]byte(value), &old) == nil && old.Version == 1 && old.Algorithm == "aes-256-gcm" && old.IV != "" {
		iv, ivErr := base64.StdEncoding.DecodeString(old.IV)
		body, bodyErr := base64.StdEncoding.DecodeString(old.Ciphertext)
		tag, tagErr := base64.StdEncoding.DecodeString(old.Tag)
		if ivErr == nil && bodyErr == nil && tagErr == nil && len(iv) == r.old.NonceSize() {
			if plain, err := r.old.Open(nil, iv, append(body, tag...), nil); err == nil {
				// The credential store reads the plain base64 form too.
				sealed, err := r.seal(plain)
				return sealed, err == nil, err
			}
		}
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	var document any
	if decoder.Decode(&document) != nil || decoder.More() {
		return value, false, nil
	}
	walked, changed, err := r.walk(document)
	if err != nil || !changed {
		return value, false, err
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(walked); err != nil {
		return value, false, err
	}
	return strings.TrimSuffix(out.String(), "\n"), true, nil
}

func (r *Resealer) walk(node any) (any, bool, error) {
	switch typed := node.(type) {
	case string:
		next, changed, err := r.Value(typed)
		return next, changed, err
	case map[string]any:
		touched := false
		for key, item := range typed {
			next, changed, err := r.walk(item)
			if err != nil {
				return node, false, err
			}
			if changed {
				typed[key], touched = next, true
			}
		}
		return typed, touched, nil
	case []any:
		touched := false
		for index, item := range typed {
			next, changed, err := r.walk(item)
			if err != nil {
				return node, false, err
			}
			if changed {
				typed[index], touched = next, true
			}
		}
		return typed, touched, nil
	}
	return node, false, nil
}
