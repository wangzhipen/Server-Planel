// Package credentials owns encrypted-at-rest credential records and server-side resolution.
package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
)

type Public struct {
	ID, Username               string
	HasPassword, HasPrivateKey bool
}

var ErrNotFound = errors.New("credential does not exist")

func (p Public) String() string { return p.Username }

type Secret struct{ Username, Password, PrivateKey string }
type Record struct{ ID, Username, Password, PrivateKey string }
type Repository interface {
	Put(Record) error
	Get(string) (Record, error)
	Delete(string) error
}
type publicRepository interface {
	List() ([]Record, error)
}
type Resolver struct {
	repository Repository
	aead       cipher.AEAD
}

func NewResolver(repository Repository, encodedKey string) (*Resolver, error) {
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("PANEL_CREDENTIAL_ENCRYPTION_KEY must be a base64 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Resolver{repository: repository, aead: aead}, nil
}
func (r *Resolver) Store(id, username, password, privateKey string) (Public, error) {
	return r.store(id, username, password, privateKey)
}

func (r *Resolver) Update(id, username, password, privateKey string) (Public, error) {
	if r == nil || r.repository == nil || id == "" {
		return Public{}, ErrNotFound
	}
	if _, err := r.repository.Get(id); err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
			return Public{}, ErrNotFound
		}
		return Public{}, err
	}
	return r.store(id, username, password, privateKey)
}

func (r *Resolver) store(id, username, password, privateKey string) (Public, error) {
	if id == "" || username == "" || (password == "" && privateKey == "") {
		return Public{}, errors.New("credential metadata is invalid")
	}
	passwordBlob, err := r.seal(password)
	if err != nil {
		return Public{}, err
	}
	keyBlob, err := r.seal(privateKey)
	if err != nil {
		return Public{}, err
	}
	if err = r.repository.Put(Record{ID: id, Username: username, Password: passwordBlob, PrivateKey: keyBlob}); err != nil {
		return Public{}, err
	}
	return Public{ID: id, Username: username, HasPassword: password != "", HasPrivateKey: privateKey != ""}, nil
}
func (r *Resolver) Resolve(id string) (Secret, error) {
	row, err := r.repository.Get(id)
	if err != nil {
		return Secret{}, err
	}
	password, err := r.open(row.Password)
	if err != nil {
		return Secret{}, err
	}
	privateKey, err := r.open(row.PrivateKey)
	if err != nil {
		return Secret{}, err
	}
	return Secret{Username: row.Username, Password: password, PrivateKey: privateKey}, nil
}
func (r *Resolver) Delete(id string) error {
	if r == nil || r.repository == nil || id == "" {
		return errors.New("credential id is required")
	}
	return r.repository.Delete(id)
}

// EncryptSecret and DecryptSecret are the narrow encryption seam used by
// feature-specific secret vaults. They do not expose credential records.
func (r *Resolver) EncryptSecret(value string) (string, error) {
	if r == nil || r.aead == nil {
		return "", errors.New("credential encryption is unavailable")
	}
	return r.seal(value)
}

func (r *Resolver) DecryptSecret(value string) (string, error) {
	if r == nil || r.aead == nil {
		return "", errors.New("credential encryption is unavailable")
	}
	return r.open(value)
}

// Public returns credential metadata only. Secret fields are never included
// in this representation and remain resolvable only inside backend services.
func (r *Resolver) Public() ([]Public, error) {
	if r == nil || r.repository == nil {
		return nil, errors.New("credential service unavailable")
	}
	repository, ok := r.repository.(publicRepository)
	if !ok {
		return nil, errors.New("credential listing unavailable")
	}
	rows, err := repository.List()
	if err != nil {
		return nil, err
	}
	result := make([]Public, 0, len(rows))
	for _, row := range rows {
		if row.ID == "" || row.Username == "" {
			continue
		}
		result = append(result, Public{
			ID:            row.ID,
			Username:      row.Username,
			HasPassword:   row.Password != "",
			HasPrivateKey: row.PrivateKey != "",
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}
func (r *Resolver) seal(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	nonce := make([]byte, r.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(append(nonce, r.aead.Seal(nil, nonce, []byte(value), nil)...)), nil
}
func (r *Resolver) open(blob string) (string, error) {
	if blob == "" {
		return "", nil
	}
	if blob[0] == '{' {
		return r.openV3(blob)
	}
	payload, err := base64.StdEncoding.DecodeString(blob)
	if err != nil || len(payload) < r.aead.NonceSize() {
		return "", errors.New("credential ciphertext is invalid")
	}
	raw, err := r.aead.Open(nil, payload[:r.aead.NonceSize()], payload[r.aead.NonceSize():], nil)
	return string(raw), err
}

type v3Envelope struct {
	Version    int    `json:"version"`
	Algorithm  string `json:"algorithm"`
	IV         string `json:"iv"`
	Ciphertext string `json:"ciphertext"`
	Tag        string `json:"tag"`
}

func (r *Resolver) openV3(blob string) (string, error) {
	var envelope v3Envelope
	if err := json.Unmarshal([]byte(blob), &envelope); err != nil || envelope.Version != 1 || envelope.Algorithm != "aes-256-gcm" {
		return "", errors.New("credential ciphertext is invalid")
	}
	iv, err := base64.StdEncoding.DecodeString(envelope.IV)
	if err != nil || len(iv) != r.aead.NonceSize() {
		return "", errors.New("credential ciphertext is invalid")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.Ciphertext)
	if err != nil {
		return "", errors.New("credential ciphertext is invalid")
	}
	tag, err := base64.StdEncoding.DecodeString(envelope.Tag)
	if err != nil || len(tag) != r.aead.Overhead() {
		return "", errors.New("credential ciphertext is invalid")
	}
	raw, err := r.aead.Open(nil, iv, append(ciphertext, tag...), nil)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

type memoryRepository struct{ rows map[string]Record }

func NewMemoryRepository() *memoryRepository     { return &memoryRepository{rows: map[string]Record{}} }
func (r *memoryRepository) Put(row Record) error { r.rows[row.ID] = row; return nil }
func (r *memoryRepository) Get(id string) (Record, error) {
	row, ok := r.rows[id]
	if !ok {
		return Record{}, ErrNotFound
	}
	return row, nil
}
func (r *memoryRepository) Delete(id string) error {
	if _, ok := r.rows[id]; !ok {
		return ErrNotFound
	}
	delete(r.rows, id)
	return nil
}

func (r *memoryRepository) List() ([]Record, error) {
	rows := make([]Record, 0, len(r.rows))
	for _, row := range r.rows {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	return rows, nil
}
