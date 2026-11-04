package backupcenter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/objstore"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
)

// Offsite copies finished backups (and the panel's own disaster-recovery
// bundles) to an S3-compatible bucket or another machine over SFTP, so losing
// the panel host does not lose the backups with it. Copies are made by a
// background loop that compares what exists with what has been copied, so a
// failed or missed upload is simply retried on a later pass.
type Offsite struct {
	Center *Service
	Store  OffsiteStore
	Sealer interface {
		EncryptSecret(string) (string, error)
		DecryptSecret(string) (string, error)
	}
	Panel interface {
		List() ([]panelbackup.Bundle, error)
		Path(name string) (string, error)
	}
	// Notify reports a copy that keeps failing (the alert/notification path).
	Notify func(ctx context.Context, title, message string)
	Now    func() time.Time
	// open builds the store for a target; tests replace it.
	open func(OffsiteTarget, offsiteSecret) (objstore.Store, error)

	mu          sync.Mutex
	wake        chan struct{}
	running     bool
	configLocks map[string]*offsiteConfigLock
}

const (
	OffsiteS3   = "s3"
	OffsiteSFTP = "sftp"

	CopyPending   = "pending"
	CopyUploading = "uploading"
	CopyUploaded  = "uploaded"
	CopyFailed    = "failed"

	copyArtifact = "artifact"
	copyPanel    = "panel"

	offsiteMaxAttempts = 8
	offsiteInterval    = 2 * time.Minute
)

type offsiteConfigLock struct {
	gate chan struct{}
	refs int
}

func (o *Offsite) lockTarget(ctx context.Context, id string) (func(), error) {
	if id == "" {
		id = "new-" + uuid.NewString()
	}
	o.mu.Lock()
	if o.configLocks == nil {
		o.configLocks = map[string]*offsiteConfigLock{}
	}
	lock := o.configLocks[id]
	if lock == nil {
		lock = &offsiteConfigLock{gate: make(chan struct{}, 1)}
		o.configLocks[id] = lock
	}
	lock.refs++
	o.mu.Unlock()
	releaseRef := func() {
		o.mu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(o.configLocks, id)
		}
		o.mu.Unlock()
	}
	select {
	case lock.gate <- struct{}{}:
		return func() { <-lock.gate; releaseRef() }, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}

// OffsiteTarget is where copies go. Secrets are never returned; HasSecret and
// HasPassphrase say whether they are set.
type OffsiteTarget struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	PathStyle bool   `json:"pathStyle,omitempty"`
	AccessKey string `json:"accessKey,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
	Username  string `json:"username,omitempty"`
	Path      string `json:"path,omitempty"`
	HostKey   string `json:"hostKey,omitempty"`
	// Encrypt seals each copy with the passphrase (the panel bundle format,
	// readable by `server-panelctl backup decrypt` and panel-restore.sh).
	Encrypt bool `json:"encrypt"`
	// Scope picks the backups copied automatically: "all", "policies" (only
	// PolicyIDs) or "manual" (only what is sent by hand).
	Scope        string   `json:"scope"`
	PolicyIDs    []string `json:"policyIds,omitempty"`
	PanelBackups bool     `json:"panelBackups"`
	// KeepDays keeps copies that long even after the local backup is gone;
	// 0 mirrors the local retention.
	KeepDays        int        `json:"keepDays"`
	Enabled         bool       `json:"enabled"`
	HasSecret       bool       `json:"hasSecret"`
	HasPassphrase   bool       `json:"hasPassphrase"`
	EncryptionKeyID string     `json:"encryptionKeyId,omitempty"`
	LastCheckAt     *time.Time `json:"lastCheckAt,omitempty"`
	LastError       string     `json:"lastError,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// OffsiteTargetInput is a create or change request. Empty secrets keep the
// stored ones.
type OffsiteTargetInput struct {
	OffsiteTarget
	SecretKey  string `json:"secretKey,omitempty"`
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

type offsiteSecret struct {
	SecretKey        string            `json:"secretKey,omitempty"`
	Password         string            `json:"password,omitempty"`
	PrivateKey       string            `json:"privateKey,omitempty"`
	Passphrase       string            `json:"passphrase,omitempty"`
	CurrentKey       string            `json:"currentKey,omitempty"`
	LegacyPassphrase string            `json:"legacyPassphrase,omitempty"`
	Keys             map[string]string `json:"keys,omitempty"`
}

// OffsiteCopy is one object at a target.
type OffsiteCopy struct {
	ID            string     `json:"id"`
	TargetID      string     `json:"targetId"`
	Kind          string     `json:"kind"` // artifact | panel
	Ref           string     `json:"ref"`  // artifact id or bundle name
	Name          string     `json:"name"`
	RemoteKey     string     `json:"remoteKey"`
	Size          int64      `json:"size"`
	Encrypted     bool       `json:"encrypted"`
	State         string     `json:"state"`
	Attempts      int        `json:"attempts"`
	Error         string     `json:"error,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	UploadedAt    *time.Time `json:"uploadedAt,omitempty"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
}

// OffsiteSummary feeds the backup overview's 3-2-1 hint.
type OffsiteSummary struct {
	Targets      int        `json:"targets"`
	Uploaded     int        `json:"uploaded"`
	Pending      int        `json:"pending"`
	Failed       int        `json:"failed"`
	LastUploadAt *time.Time `json:"lastUploadAt,omitempty"`
	PanelCovered bool       `json:"panelCovered"`
	Warnings     []string   `json:"warnings"`
}

func (o *Offsite) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

func (o *Offsite) ready() error {
	if o == nil || o.Store == nil || o.Center == nil {
		return ErrUnavailable
	}
	return nil
}

func requireAdmin(actor hosts.User) error {
	if strings.TrimSpace(actor.ID) == "" || actor.Role != "admin" {
		return ErrRestoreNotAllowed
	}
	return nil
}

// ---- targets ----

func (o *Offsite) Targets(ctx context.Context) ([]OffsiteTarget, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	return o.Store.ListTargets(ctx)
}

func (o *Offsite) secret(sealed string) (offsiteSecret, error) {
	var secret offsiteSecret
	if strings.TrimSpace(sealed) == "" {
		return secret, nil
	}
	if o.Sealer == nil {
		return secret, ErrUnavailable
	}
	plain, err := o.Sealer.DecryptSecret(sealed)
	if err != nil {
		return secret, fmt.Errorf("the stored target secret cannot be opened: %w", err)
	}
	err = json.Unmarshal([]byte(plain), &secret)
	return secret, err
}

func (o *Offsite) seal(secret offsiteSecret) (string, error) {
	if secret.SecretKey == "" && secret.Password == "" && secret.PrivateKey == "" && secret.Passphrase == "" && secret.LegacyPassphrase == "" && len(secret.Keys) == 0 {
		return "", nil
	}
	if o.Sealer == nil {
		return "", ErrUnavailable
	}
	plain, err := json.Marshal(secret)
	if err != nil {
		return "", err
	}
	return o.Sealer.EncryptSecret(string(plain))
}

var targetName = regexp.MustCompile(`^[\p{L}\p{N} ._-]{1,64}$`)

var ErrOffsitePassphrase = errors.New("the historical passphrase is needed, or the encrypted copy is damaged")

// SaveTarget validates the settings by writing a test object before saving.
// An SFTP server's key is pinned the first time (and again when the host
// changes).
func (o *Offsite) SaveTarget(ctx context.Context, actor hosts.User, input OffsiteTargetInput) (OffsiteTarget, error) {
	if err := o.ready(); err != nil {
		return OffsiteTarget{}, err
	}
	if err := requireAdmin(actor); err != nil {
		return OffsiteTarget{}, err
	}
	unlock, err := o.lockTarget(ctx, input.ID)
	if err != nil {
		return OffsiteTarget{}, err
	}
	defer unlock()
	target := input.OffsiteTarget
	target.Name = strings.TrimSpace(target.Name)
	if !targetName.MatchString(target.Name) {
		return OffsiteTarget{}, fmt.Errorf("%w: name (1-64 letters, digits, spaces, . _ -)", ErrInvalid)
	}
	var secret offsiteSecret
	now := o.now()
	if target.ID != "" {
		existing, sealed, err := o.Store.GetTarget(ctx, target.ID)
		if err != nil {
			return OffsiteTarget{}, err
		}
		if secret, err = o.secret(sealed); err != nil {
			return OffsiteTarget{}, err
		}
		target.CreatedAt = existing.CreatedAt
		if target.Kind == OffsiteSFTP && existing.Host == target.Host && existing.Port == target.Port && target.HostKey == "" {
			target.HostKey = existing.HostKey
		}
	} else {
		target.ID, target.CreatedAt = "offsite-"+uuid.NewString()[:8], now
	}
	if input.SecretKey != "" {
		secret.SecretKey = input.SecretKey
	}
	if input.Password != "" {
		secret.Password, secret.PrivateKey = input.Password, ""
	}
	if input.PrivateKey != "" {
		secret.PrivateKey, secret.Password = input.PrivateKey, ""
	}
	if input.Passphrase != "" {
		if len(input.Passphrase) < 8 {
			return OffsiteTarget{}, panelbackup.ErrWeak
		}
		if secret.CurrentKey == "" && secret.LegacyPassphrase == "" {
			secret.LegacyPassphrase = secret.Passphrase
		}
		if input.Passphrase != secret.Passphrase || secret.CurrentKey == "" {
			if secret.Keys == nil {
				secret.Keys = map[string]string{}
			}
			secret.CurrentKey = uuid.NewString()
			secret.Keys[secret.CurrentKey] = input.Passphrase
			secret.Passphrase = input.Passphrase
		}
	}
	// The object key identifies its encryption version without a schema change.
	target.EncryptionKeyID = secret.CurrentKey
	switch target.Kind {
	case OffsiteS3:
		target.Endpoint, target.Bucket = strings.TrimSpace(target.Endpoint), strings.TrimSpace(target.Bucket)
		if target.Endpoint == "" || target.Bucket == "" || strings.TrimSpace(target.AccessKey) == "" || secret.SecretKey == "" {
			return OffsiteTarget{}, fmt.Errorf("%w: S3 needs an endpoint, bucket, access key and secret key", ErrInvalid)
		}
	case OffsiteSFTP:
		if strings.TrimSpace(target.Host) == "" || strings.TrimSpace(target.Username) == "" || (secret.Password == "" && secret.PrivateKey == "") {
			return OffsiteTarget{}, fmt.Errorf("%w: SFTP needs a host, user and a password or private key", ErrInvalid)
		}
		if strings.TrimSpace(target.Path) == "" {
			return OffsiteTarget{}, fmt.Errorf("%w: SFTP needs a folder, such as /backup/panel", ErrInvalid)
		}
	default:
		return OffsiteTarget{}, fmt.Errorf("%w: kind must be s3 or sftp", ErrInvalid)
	}
	switch target.Scope {
	case "all", "policies", "manual":
	case "":
		target.Scope = "all"
	default:
		return OffsiteTarget{}, fmt.Errorf("%w: scope", ErrInvalid)
	}
	if target.KeepDays < 0 || target.KeepDays > 3650 {
		return OffsiteTarget{}, fmt.Errorf("%w: keep days 0-3650", ErrInvalid)
	}
	if target.Encrypt && secret.Passphrase == "" {
		return OffsiteTarget{}, fmt.Errorf("%w: encrypted copies need a passphrase of at least 8 characters; keep it safe, the copies cannot be read without it", ErrInvalid)
	}
	if target.Kind == OffsiteSFTP && target.HostKey == "" {
		fingerprint, err := o.sftp(target, secret).Fingerprint(ctx)
		if err != nil {
			return OffsiteTarget{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		target.HostKey = fingerprint
	}
	store, err := o.storeFor(target, secret)
	if err != nil {
		return OffsiteTarget{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := store.Check(checkCtx); err != nil {
		return OffsiteTarget{}, fmt.Errorf("%w: test write failed: %v", ErrInvalid, err)
	}
	target.HasSecret = secret.SecretKey != "" || secret.Password != "" || secret.PrivateKey != ""
	target.HasPassphrase = secret.Passphrase != ""
	target.LastCheckAt, target.LastError, target.UpdatedAt = &now, "", now
	sealed, err := o.seal(secret)
	if err != nil {
		return OffsiteTarget{}, err
	}
	if err := o.Store.SaveTarget(ctx, target, sealed); err != nil {
		return OffsiteTarget{}, err
	}
	o.Wake()
	return target, nil
}

// TestTarget writes and deletes a test object with the stored settings.
func (o *Offsite) TestTarget(ctx context.Context, actor hosts.User, id string) (OffsiteTarget, error) {
	if err := o.ready(); err != nil {
		return OffsiteTarget{}, err
	}
	if err := requireAdmin(actor); err != nil {
		return OffsiteTarget{}, err
	}
	unlock, err := o.lockTarget(ctx, id)
	if err != nil {
		return OffsiteTarget{}, err
	}
	defer unlock()
	target, sealed, err := o.Store.GetTarget(ctx, id)
	if err != nil {
		return OffsiteTarget{}, err
	}
	secret, err := o.secret(sealed)
	if err != nil {
		return OffsiteTarget{}, err
	}
	now := o.now()
	target.LastCheckAt, target.LastError = &now, ""
	store, err := o.storeFor(target, secret)
	if err == nil {
		checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = store.Check(checkCtx)
		cancel()
	}
	if err != nil {
		target.LastError = err.Error()
	}
	if saveErr := o.Store.SaveTarget(ctx, target, sealed); saveErr != nil {
		return target, saveErr
	}
	return target, nil
}

// DeleteTarget forgets a target. With removeCopies its copies are deleted
// from it first; otherwise they stay where they are.
func (o *Offsite) DeleteTarget(ctx context.Context, actor hosts.User, id string, removeCopies bool) error {
	if err := o.ready(); err != nil {
		return err
	}
	if err := requireAdmin(actor); err != nil {
		return err
	}
	unlock, err := o.lockTarget(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	target, sealed, err := o.Store.GetTarget(ctx, id)
	if err != nil {
		return err
	}
	if removeCopies {
		secret, err := o.secret(sealed)
		if err != nil {
			return err
		}
		store, err := o.storeFor(target, secret)
		if err != nil {
			return err
		}
		copies, err := o.Store.ListCopies(ctx, id)
		if err != nil {
			return err
		}
		for _, item := range copies {
			if item.RemoteKey == "" {
				continue
			}
			if err := store.Remove(ctx, item.RemoteKey); err != nil {
				return fmt.Errorf("could not delete %s from the target: %w", item.RemoteKey, err)
			}
		}
	}
	return o.Store.DeleteTarget(ctx, id)
}

func (o *Offsite) sftp(target OffsiteTarget, secret offsiteSecret) objstore.SFTP {
	return objstore.SFTP{Host: strings.TrimSpace(target.Host), Port: target.Port, Username: strings.TrimSpace(target.Username), Password: secret.Password, PrivateKey: secret.PrivateKey, Path: strings.TrimSpace(target.Path), HostKey: target.HostKey}
}

func (o *Offsite) storeFor(target OffsiteTarget, secret offsiteSecret) (objstore.Store, error) {
	if o.open != nil {
		return o.open(target, secret)
	}
	switch target.Kind {
	case OffsiteS3:
		store := objstore.S3{Endpoint: target.Endpoint, Region: target.Region, Bucket: target.Bucket, Prefix: target.Prefix, AccessKey: strings.TrimSpace(target.AccessKey), SecretKey: secret.SecretKey, PathStyle: target.PathStyle}
		if _, err := store.ObjectURL("x", nil); err != nil {
			return nil, fmt.Errorf("%w: the endpoint must look like https://cos.ap-shanghai.myqcloud.com", ErrInvalid)
		}
		return store, nil
	case OffsiteSFTP:
		return o.sftp(target, secret), nil
	}
	return nil, fmt.Errorf("%w: kind", ErrInvalid)
}

// ---- copies ----

func (o *Offsite) Copies(ctx context.Context, targetID string) ([]OffsiteCopy, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	return o.Store.ListCopies(ctx, targetID)
}

// CopyArtifact queues a copy of one backup to a target (or resets a failed
// copy so it is tried again at once).
func (o *Offsite) CopyArtifact(ctx context.Context, actor hosts.User, artifactID, targetID string) (OffsiteCopy, error) {
	if err := o.ready(); err != nil {
		return OffsiteCopy{}, err
	}
	if !actorCanWrite(actor) {
		return OffsiteCopy{}, ErrRestoreNotAllowed
	}
	item, err := o.Center.GetArtifactForActor(ctx, actor, artifactID)
	if err != nil {
		return OffsiteCopy{}, err
	}
	if item.State != ArtifactSucceeded {
		return OffsiteCopy{}, fmt.Errorf("%w: only a finished backup can be copied", ErrInvalid)
	}
	target, _, err := o.Store.GetTarget(ctx, targetID)
	if err != nil {
		return OffsiteCopy{}, err
	}
	copies, err := o.Store.ListCopies(ctx, target.ID)
	if err != nil {
		return OffsiteCopy{}, err
	}
	for _, existing := range copies {
		if existing.Kind == copyArtifact && existing.Ref == item.ID {
			if existing.State == CopyFailed {
				existing.State, existing.Attempts, existing.Error, existing.NextAttemptAt, existing.UpdatedAt = CopyPending, 0, "", nil, o.now()
				if err := o.Store.SaveCopy(ctx, existing); err != nil {
					return OffsiteCopy{}, err
				}
				o.Wake()
			}
			return existing, nil
		}
	}
	created := o.newCopy(target, copyArtifact, item.ID, artifactRemoteKey(item, target.Encrypt), item.Name)
	if err := o.Store.SaveCopy(ctx, created); err != nil {
		return OffsiteCopy{}, err
	}
	o.Wake()
	return created, nil
}

// RetryCopy resets a failed copy.
func (o *Offsite) RetryCopy(ctx context.Context, actor hosts.User, copyID string) (OffsiteCopy, error) {
	if err := o.ready(); err != nil {
		return OffsiteCopy{}, err
	}
	if !actorCanWrite(actor) {
		return OffsiteCopy{}, ErrRestoreNotAllowed
	}
	item, err := o.findCopy(ctx, copyID)
	if err != nil {
		return OffsiteCopy{}, err
	}
	if item.State == CopyUploaded {
		return item, nil
	}
	item.State, item.Attempts, item.Error, item.NextAttemptAt, item.UpdatedAt = CopyPending, 0, "", nil, o.now()
	if err := o.Store.SaveCopy(ctx, item); err != nil {
		return OffsiteCopy{}, err
	}
	o.Wake()
	return item, nil
}

func (o *Offsite) findCopy(ctx context.Context, id string) (OffsiteCopy, error) {
	copies, err := o.Store.ListCopies(ctx, "")
	if err != nil {
		return OffsiteCopy{}, err
	}
	for _, item := range copies {
		if item.ID == id {
			return item, nil
		}
	}
	return OffsiteCopy{}, ErrNotFound
}

// FetchArtifact brings a backup whose local file is gone back from a copy,
// checking it against the recorded checksum before it replaces anything.
func (o *Offsite) FetchArtifact(ctx context.Context, actor hosts.User, copyID string) (Artifact, error) {
	return o.FetchArtifactWithPassphrase(ctx, actor, copyID, "")
}

func (o *Offsite) FetchArtifactWithPassphrase(ctx context.Context, actor hosts.User, copyID, passphraseOverride string) (Artifact, error) {
	if err := o.ready(); err != nil {
		return Artifact{}, err
	}
	if !actorCanWrite(actor) {
		return Artifact{}, ErrRestoreNotAllowed
	}
	if passphraseOverride != "" && actor.Role != "admin" {
		return Artifact{}, ErrRestoreNotAllowed
	}
	item, err := o.findCopy(ctx, copyID)
	if err != nil {
		return Artifact{}, err
	}
	if item.Kind != copyArtifact || item.State != CopyUploaded {
		return Artifact{}, fmt.Errorf("%w: only an uploaded backup copy can be fetched", ErrInvalid)
	}
	artifact, err := o.Center.GetArtifactForActor(ctx, actor, item.Ref)
	if err != nil {
		return Artifact{}, err
	}
	path, err := o.Center.artifactFile(ctx, artifact)
	if err != nil {
		return Artifact{}, err
	}
	if _, err := os.Stat(path); err == nil {
		if sum, _, err := sha256FileContext(ctx, path); err == nil && sum == artifact.Checksum {
			return artifact, nil
		}
	}
	target, sealed, err := o.Store.GetTarget(ctx, item.TargetID)
	if err != nil {
		return Artifact{}, err
	}
	secret, err := o.secret(sealed)
	if err != nil {
		return Artifact{}, err
	}
	store, err := o.storeFor(target, secret)
	if err != nil {
		return Artifact{}, err
	}
	source, err := store.Open(ctx, item.RemoteKey)
	if err != nil {
		return Artifact{}, fmt.Errorf("could not read %s from the target: %w", item.RemoteKey, err)
	}
	defer source.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Artifact{}, err
	}
	temp := path + ".fetch"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return Artifact{}, err
	}
	if item.Encrypted {
		var passphrase string
		passphrase, err = copyPassphrase(secret, item)
		if passphraseOverride != "" {
			passphrase, err = passphraseOverride, nil
		}
		if err == nil {
			err = panelbackup.Decrypt(file, &contextReader{ctx: ctx, reader: source}, passphrase)
			if errors.Is(err, panelbackup.ErrPassphrase) {
				err = ErrOffsitePassphrase
			}
		}
	} else {
		_, err = io.Copy(file, &contextReader{ctx: ctx, reader: source})
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		var sum string
		if sum, _, err = sha256FileContext(ctx, temp); err == nil && sum != artifact.Checksum {
			err = ErrChecksum
		}
	}
	if err != nil {
		_ = os.Remove(temp)
		return Artifact{}, err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return Artifact{}, err
	}
	if artifact.State != ArtifactSucceeded {
		artifact.State = ArtifactSucceeded
		_ = o.Center.Repository.SaveArtifact(ctx, artifact)
	}
	return artifact, nil
}

// Summary is the 3-2-1 view: is there a copy away from this machine.
func (o *Offsite) Summary(ctx context.Context) OffsiteSummary {
	summary := OffsiteSummary{Warnings: []string{}}
	if o.ready() != nil {
		summary.Warnings = append(summary.Warnings, "no_offsite")
		return summary
	}
	targets, err := o.Store.ListTargets(ctx)
	if err != nil {
		return summary
	}
	for _, target := range targets {
		if !target.Enabled {
			continue
		}
		summary.Targets++
		if target.PanelBackups {
			summary.PanelCovered = true
		}
		if target.LastError != "" {
			summary.Warnings = append(summary.Warnings, "target_error:"+target.Name)
		}
	}
	copies, _ := o.Store.ListCopies(ctx, "")
	for _, item := range copies {
		switch item.State {
		case CopyUploaded:
			summary.Uploaded++
			if item.UploadedAt != nil && (summary.LastUploadAt == nil || item.UploadedAt.After(*summary.LastUploadAt)) {
				value := *item.UploadedAt
				summary.LastUploadAt = &value
			}
		case CopyFailed:
			summary.Failed++
		default:
			summary.Pending++
		}
	}
	if summary.Targets == 0 {
		summary.Warnings = append(summary.Warnings, "no_offsite")
	} else if !summary.PanelCovered {
		summary.Warnings = append(summary.Warnings, "panel_not_offsite")
	}
	if summary.Failed > 0 {
		summary.Warnings = append(summary.Warnings, "copies_failed")
	}
	return summary
}

func (o *Offsite) newCopy(target OffsiteTarget, kind, ref, key, name string) OffsiteCopy {
	now := o.now()
	if target.Encrypt && target.EncryptionKeyID != "" {
		key = "keys/" + target.EncryptionKeyID + "/" + key
	}
	return OffsiteCopy{ID: "copy-" + uuid.NewString(), TargetID: target.ID, Kind: kind, Ref: ref, Name: name, RemoteKey: key, Encrypted: target.Encrypt, State: CopyPending, CreatedAt: now, UpdatedAt: now}
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func artifactRemoteKey(item Artifact, encrypt bool) string {
	name := strings.Trim(unsafeKey.ReplaceAllString(item.Name, "-"), "-")
	if name == "" {
		name = "backup"
	}
	format := strings.Trim(unsafeKey.ReplaceAllString(item.Format, ""), ".")
	if format == "" {
		format = "bin"
	}
	key := fmt.Sprintf("artifacts/%s/%s-%s.%s", item.CreatedAt.UTC().Format("2006-01"), name, item.ID, format)
	if encrypt {
		key += ".spenc"
	}
	return key
}

func panelRemoteKey(name string, encrypt bool) string {
	key := "panel/" + name
	if encrypt {
		key += ".spenc"
	}
	return key
}

// ---- the loop ----

// Wake runs a pass soon instead of at the next interval.
func (o *Offsite) Wake() {
	if o == nil {
		return
	}
	o.mu.Lock()
	if o.wake == nil {
		o.wake = make(chan struct{}, 1)
	}
	wake := o.wake
	o.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

// Start runs passes until ctx ends.
func (o *Offsite) Start(ctx context.Context) {
	if o.ready() != nil {
		return
	}
	o.mu.Lock()
	if o.running {
		o.mu.Unlock()
		return
	}
	o.running = true
	if o.wake == nil {
		o.wake = make(chan struct{}, 1)
	}
	wake := o.wake
	o.mu.Unlock()
	go func() {
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			case <-wake:
			}
			o.Pass(ctx)
			timer.Reset(offsiteInterval)
		}
	}()
}

// Pass queues what should be copied, uploads what is due and removes
// copies past their retention. It is safe to call at any time.
func (o *Offsite) Pass(ctx context.Context) {
	if o.ready() != nil {
		return
	}
	targets, err := o.Store.ListTargets(ctx)
	if err != nil || len(targets) == 0 {
		return
	}
	artifacts, err := o.Center.listAllArtifacts(ctx, ArtifactFilter{Limit: 5000})
	if err != nil {
		return
	}
	byID := map[string]Artifact{}
	for _, item := range artifacts {
		byID[item.ID] = item
	}
	var bundles []panelbackup.Bundle
	if o.Panel != nil {
		bundles, _ = o.Panel.List()
	}
	bundleSet := map[string]bool{}
	for _, bundle := range bundles {
		bundleSet[bundle.Name] = true
	}
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}
		if !target.Enabled {
			continue
		}
		o.passTarget(ctx, target, artifacts, byID, bundles, bundleSet)
	}
}

func (o *Offsite) passTarget(ctx context.Context, target OffsiteTarget, artifacts []Artifact, byID map[string]Artifact, bundles []panelbackup.Bundle, bundleSet map[string]bool) {
	copies, err := o.Store.ListCopies(ctx, target.ID)
	if err != nil {
		return
	}
	have := map[string]bool{}
	for _, item := range copies {
		have[item.Kind+"\x00"+item.Ref] = true
	}
	// Queue what the scope asks for.
	policies := map[string]bool{}
	for _, id := range target.PolicyIDs {
		policies[id] = true
	}
	for _, item := range artifacts {
		if item.State != ArtifactSucceeded || have[copyArtifact+"\x00"+item.ID] {
			continue
		}
		if target.Scope == "manual" || (target.Scope == "policies" && !policies[item.PolicyID]) {
			continue
		}
		// Only backups made after the target was added are copied by
		// themselves; older ones are sent by hand.
		if item.CreatedAt.Before(target.CreatedAt) {
			continue
		}
		created := o.newCopy(target, copyArtifact, item.ID, artifactRemoteKey(item, target.Encrypt), item.Name)
		if o.Store.SaveCopy(ctx, created) == nil {
			copies = append(copies, created)
		}
	}
	if target.PanelBackups {
		for _, bundle := range bundles {
			if have[copyPanel+"\x00"+bundle.Name] || bundle.CreatedAt.Before(target.CreatedAt.Add(-48*time.Hour)) {
				continue
			}
			created := o.newCopy(target, copyPanel, bundle.Name, panelRemoteKey(bundle.Name, target.Encrypt), bundle.Name)
			if o.Store.SaveCopy(ctx, created) == nil {
				copies = append(copies, created)
			}
		}
	}
	var store objstore.Store
	var secret offsiteSecret
	opened := false
	openStore := func() objstore.Store {
		if opened {
			return store
		}
		opened = true
		_, sealed, err := o.Store.GetTarget(ctx, target.ID)
		if err == nil {
			secret, err = o.secret(sealed)
		}
		if err == nil {
			store, err = o.storeFor(target, secret)
		}
		if err != nil {
			store = nil
		}
		return store
	}
	now := o.now()
	for _, item := range copies {
		if ctx.Err() != nil {
			return
		}
		// Retention: a copy whose source is gone goes too, unless the target
		// keeps copies for a number of days and they have not passed yet.
		sourceGone := (item.Kind == copyArtifact && byID[item.Ref].ID == "") || (item.Kind == copyPanel && !bundleSet[item.Ref])
		if sourceGone {
			keep := item.State == CopyUploaded && target.KeepDays > 0 && item.UploadedAt != nil && now.Sub(*item.UploadedAt) < time.Duration(target.KeepDays)*24*time.Hour
			if keep {
				continue
			}
			if item.State == CopyUploaded {
				if s := openStore(); s == nil || s.Remove(ctx, item.RemoteKey) != nil {
					continue
				}
			}
			_ = o.Store.DeleteCopy(ctx, item.ID)
			continue
		}
		if item.State != CopyPending || (item.NextAttemptAt != nil && item.NextAttemptAt.After(now)) {
			continue
		}
		s := openStore()
		if s == nil {
			continue
		}
		o.upload(ctx, target, secret, s, item, byID)
	}
}

func (o *Offsite) upload(ctx context.Context, target OffsiteTarget, secret offsiteSecret, store objstore.Store, item OffsiteCopy, byID map[string]Artifact) {
	item.State, item.UpdatedAt = CopyUploading, o.now()
	_ = o.Store.SaveCopy(ctx, item)
	size, err := o.send(ctx, target, secret, store, item, byID)
	now := o.now()
	item.UpdatedAt = now
	if err == nil {
		item.State, item.Size, item.Error, item.UploadedAt, item.NextAttemptAt = CopyUploaded, size, "", &now, nil
		_ = o.Store.SaveCopy(ctx, item)
		return
	}
	item.Attempts++
	item.Error = err.Error()
	if item.Attempts >= offsiteMaxAttempts || errors.Is(err, ErrNotFound) {
		item.State, item.NextAttemptAt = CopyFailed, nil
		if o.Notify != nil {
			o.Notify(ctx, "异地备份复制失败 / Offsite copy failed", fmt.Sprintf("%s → %s: %s", item.Name, target.Name, item.Error))
		}
	} else {
		delay := time.Duration(5<<min(item.Attempts, 6)) * time.Minute
		next := now.Add(min(delay, 6*time.Hour))
		item.State, item.NextAttemptAt = CopyPending, &next
	}
	_ = o.Store.SaveCopy(ctx, item)
}

func (o *Offsite) send(ctx context.Context, target OffsiteTarget, secret offsiteSecret, store objstore.Store, item OffsiteCopy, byID map[string]Artifact) (int64, error) {
	var path string
	var err error
	switch item.Kind {
	case copyArtifact:
		artifact, ok := byID[item.Ref]
		if !ok {
			return 0, ErrNotFound
		}
		path, err = o.Center.artifactFile(ctx, artifact)
	case copyPanel:
		if o.Panel == nil {
			return 0, ErrUnavailable
		}
		path, err = o.Panel.Path(item.Ref)
	default:
		return 0, ErrInvalid
	}
	if err != nil {
		return 0, err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, fmt.Errorf("%w: the local file is gone", ErrNotFound)
		}
		return 0, err
	}
	defer file.Close()
	writer, err := store.Create(ctx, item.RemoteKey)
	if err != nil {
		return 0, err
	}
	counter := &countingWriter{w: writer}
	source := &contextReader{ctx: ctx, reader: file}
	if item.Encrypted {
		passphrase, keyErr := copyPassphrase(secret, item)
		if keyErr != nil {
			_ = objstore.Abort(writer, ErrInvalid)
			return 0, keyErr
		}
		err = panelbackup.Encrypt(counter, source, passphrase)
	} else {
		_, err = io.Copy(counter, source)
	}
	if err != nil {
		_ = objstore.Abort(writer, err)
		return 0, err
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}
	return counter.n, nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func copyPassphrase(secret offsiteSecret, item OffsiteCopy) (string, error) {
	if strings.HasPrefix(item.RemoteKey, "keys/") {
		id, _, ok := strings.Cut(strings.TrimPrefix(item.RemoteKey, "keys/"), "/")
		if ok && secret.Keys[id] != "" {
			return secret.Keys[id], nil
		}
		return "", ErrOffsitePassphrase
	}
	if secret.LegacyPassphrase != "" {
		return secret.LegacyPassphrase, nil
	}
	if secret.CurrentKey == "" && secret.Passphrase != "" {
		return secret.Passphrase, nil
	}
	return "", ErrOffsitePassphrase
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// artifactFile resolves an artifact's local file inside its storage root.
func (s *Service) artifactFile(ctx context.Context, item Artifact) (string, error) {
	storage, err := s.storage(ctx, item.StorageID)
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Clean(item.Path))
	if err != nil || !withinPath(storage.Root, path) {
		return "", ErrUnsafePath
	}
	if err := rejectSymlinkAncestors(filepath.Dir(path)); err != nil {
		return "", err
	}
	return path, nil
}
