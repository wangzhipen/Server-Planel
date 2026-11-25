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
	// SpoolDir holds OneDrive uploads while they are staged (Graph needs the
	// size up front); empty uses the system temporary folder.
	SpoolDir string

	drives      map[string]*objstore.OneDriveAuth
	driveLogins map[string]*driveLogin

	mu                 sync.Mutex
	wake               chan struct{}
	running            bool
	configLocks        map[string]*offsiteConfigLock
	freeBytes          func(string) (int64, bool)
	verificationOffset int
}

const (
	OffsiteS3       = "s3"
	OffsiteSFTP     = "sftp"
	OffsiteWebDAV   = "webdav"
	OffsiteOneDrive = "onedrive"

	CopyPending   = "pending"
	CopyUploading = "uploading"
	CopyDeleting  = "deleting"
	CopyUploaded  = "uploaded"
	CopyFailed    = "failed"

	copyArtifact = "artifact"
	copyPanel    = "panel"

	offsiteMaxAttempts = 8
	offsiteInterval    = 2 * time.Minute
	offsiteLease       = 2 * time.Minute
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
	// OneDrive: Cloud is "global" or "china" (21Vianet), Tenant "consumers"
	// for a personal account, "organizations" or a tenant for Microsoft 365,
	// ClientID the owner's own app registration; Account names the
	// signed-in drive. Path is the folder in the drive.
	Cloud    string `json:"cloud,omitempty"`
	Tenant   string `json:"tenant,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	Account  string `json:"account,omitempty"`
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
	KeepDays int `json:"keepDays"`
	// LockDays > 0 (S3 only) writes copies under Object Lock for that many
	// days, so not even a stolen panel or key can delete them in that time;
	// LockMode is "governance" (an account with the bypass permission can
	// still remove them) or "compliance" (nobody can, not even the root
	// account).
	LockDays        int        `json:"lockDays"`
	LockMode        string     `json:"lockMode,omitempty"`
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
	// Authorization is a finished OneDrive sign-in (StartOneDriveLogin).
	Authorization string `json:"authorization,omitempty"`
}

type offsiteSecret struct {
	RefreshToken     string            `json:"refreshToken,omitempty"`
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
	if secret.RefreshToken == "" && secret.SecretKey == "" && secret.Password == "" && secret.PrivateKey == "" && secret.Passphrase == "" && secret.LegacyPassphrase == "" && len(secret.Keys) == 0 {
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

// Object Lock modes of a target.
const (
	LockGovernance = "governance"
	LockCompliance = "compliance"
)

// locked says whether a copy is still under the target's Object Lock.
func (t OffsiteTarget) locked(item OffsiteCopy, now time.Time) bool {
	return t.LockDays > 0 && item.State == CopyUploaded && item.UploadedAt != nil && now.Sub(*item.UploadedAt) < time.Duration(t.LockDays)*24*time.Hour
}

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
	var existingTarget *OffsiteTarget
	now := o.now()
	if target.ID != "" {
		existing, sealed, err := o.Store.GetTarget(ctx, target.ID)
		if err != nil {
			return OffsiteTarget{}, err
		}
		if existing.Kind != target.Kind {
			return OffsiteTarget{}, fmt.Errorf("%w: the type of a saved target cannot change; add a new one", ErrInvalid)
		}
		existingTarget = &existing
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
	case OffsiteWebDAV:
		target.Endpoint = strings.TrimSpace(target.Endpoint)
		if _, err := (objstore.WebDAV{URL: target.Endpoint}).Validate(); err != nil {
			return OffsiteTarget{}, fmt.Errorf("%w: WebDAV needs the folder address, such as https://dav.example.com/remote.php/dav/files/me/backup", ErrInvalid)
		}
		if strings.HasPrefix(target.Endpoint, "http://") && secret.Password != "" {
			return OffsiteTarget{}, fmt.Errorf("%w: a WebDAV password is only sent over https", ErrInvalid)
		}
	case OffsiteOneDrive:
		if err := o.prepareOneDrive(ctx, actor, &target, &secret, input.Authorization, existingTarget); err != nil {
			return OffsiteTarget{}, err
		}
	default:
		return OffsiteTarget{}, fmt.Errorf("%w: kind must be s3, sftp, webdav or onedrive", ErrInvalid)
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
	if target.LockDays < 0 || target.LockDays > 3650 {
		return OffsiteTarget{}, fmt.Errorf("%w: lock days 0-3650", ErrInvalid)
	}
	if target.LockDays > 0 && target.Kind != OffsiteS3 {
		return OffsiteTarget{}, fmt.Errorf("%w: Object Lock needs an S3 target", ErrInvalid)
	}
	switch target.LockMode = strings.ToLower(strings.TrimSpace(target.LockMode)); {
	case target.LockDays == 0:
		target.LockMode = ""
	case target.LockMode == "":
		target.LockMode = LockGovernance
	case target.LockMode != LockGovernance && target.LockMode != LockCompliance:
		return OffsiteTarget{}, fmt.Errorf("%w: lock mode is governance or compliance", ErrInvalid)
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
	// A fresh store, not the cached one: a OneDrive sign-in rotated during
	// the test is stored below with the rest of the secret.
	store, err := o.openStore(target, secret, false)
	if err != nil {
		return OffsiteTarget{}, err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := store.Check(checkCtx); err != nil {
		return OffsiteTarget{}, fmt.Errorf("%w: test write failed: %v", ErrInvalid, err)
	}
	if drive, ok := store.(objstore.OneDrive); ok {
		secret.RefreshToken = drive.Auth.RefreshToken()
	}
	target.HasSecret = secret.SecretKey != "" || secret.Password != "" || secret.PrivateKey != "" || secret.RefreshToken != ""
	target.HasPassphrase = secret.Passphrase != ""
	target.LastCheckAt, target.LastError, target.UpdatedAt = &now, "", now
	sealed, err := o.seal(secret)
	if err != nil {
		return OffsiteTarget{}, err
	}
	if err := o.Store.SaveTarget(ctx, target, sealed); err != nil {
		return OffsiteTarget{}, err
	}
	o.forgetDrive(target.ID)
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
	defer o.forgetDrive(id)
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
		now := o.now()
		for _, item := range copies {
			// A locked copy cannot be deleted; trying would only hide it.
			if item.RemoteKey == "" || target.locked(item, now) {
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
	return o.openStore(target, secret, true)
}

// openStore builds the store; cached reuses (and keeps current) the OneDrive
// sign-in of a saved target.
func (o *Offsite) openStore(target OffsiteTarget, secret offsiteSecret, cached bool) (objstore.Store, error) {
	if o.open != nil {
		return o.open(target, secret)
	}
	switch target.Kind {
	case OffsiteWebDAV:
		store := objstore.WebDAV{URL: target.Endpoint, Username: strings.TrimSpace(target.Username), Password: secret.Password}
		if _, err := store.Validate(); err != nil {
			return nil, err
		}
		return store, nil
	case OffsiteOneDrive:
		return objstore.OneDrive{Auth: o.driveAuth(target, secret, cached), Folder: target.Path, SpoolDir: o.SpoolDir}, nil
	case OffsiteS3:
		store := objstore.S3{Endpoint: target.Endpoint, Region: target.Region, Bucket: target.Bucket, Prefix: target.Prefix, AccessKey: strings.TrimSpace(target.AccessKey), SecretKey: secret.SecretKey, PathStyle: target.PathStyle, LockDays: target.LockDays, LockMode: strings.ToUpper(target.LockMode)}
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

// CopiesForActor scopes offsite copy records to the caller's authorized hosts
// and hides panel-level backups from non-administrators.
func (o *Offsite) CopiesForActor(ctx context.Context, actor hosts.User, targetID string) ([]OffsiteCopy, error) {
	items, err := o.Copies(ctx, targetID)
	if err != nil || actor.Role == "admin" {
		return items, err
	}
	filtered := make([]OffsiteCopy, 0, len(items))
	for _, item := range items {
		if item.Kind == copyPanel {
			continue
		}
		if item.Kind == copyArtifact && o.Center != nil {
			if _, err := o.Center.GetArtifactForActor(ctx, actor, item.Ref); err == nil {
				filtered = append(filtered, item)
			}
		}
	}
	return filtered, nil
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
			if existing.State == CopyFailed || (existing.State == CopyUploaded && existing.Error != "") {
				return o.RetryCopy(ctx, actor, existing.ID)
			}
			return existing, nil
		}
	}
	created := o.newCopy(target, copyArtifact, item.ID, artifactRemoteKey(item, target.Encrypt), item.Name)
	created, err = o.Store.EnsureCopy(ctx, created)
	if err != nil {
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
	if item.Kind == copyPanel {
		if err := requireAdmin(actor); err != nil {
			return OffsiteCopy{}, err
		}
	} else if item.Kind == copyArtifact {
		if o.Center == nil {
			return OffsiteCopy{}, ErrUnavailable
		}
		if _, err := o.Center.GetArtifactForActor(ctx, actor, item.Ref); err != nil {
			return OffsiteCopy{}, ErrRestoreNotAllowed
		}
	} else if err := requireAdmin(actor); err != nil {
		return OffsiteCopy{}, err
	}
	if item.State == CopyUploaded && item.Error == "" {
		return item, nil
	}
	if item.State == CopyUploading || item.State == CopyDeleting {
		return OffsiteCopy{}, fmt.Errorf("%w: upload is active; wait for its lease to expire", ErrInvalid)
	}
	previous := item
	item.State, item.Attempts, item.Error, item.NextAttemptAt, item.UpdatedAt = CopyPending, 0, "", nil, o.now()
	if ok, err := o.Store.SwapCopy(ctx, previous, item); err != nil {
		return OffsiteCopy{}, err
	} else if !ok {
		return OffsiteCopy{}, fmt.Errorf("%w: copy changed; reload before retrying", ErrInvalid)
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
	// Serialize admission for this storage volume so concurrent downloads do
	// not each reserve the same free bytes. Independent targets still proceed.
	release, err := o.lockTarget(ctx, "fetch-storage:"+artifact.StorageID)
	if err != nil {
		return Artifact{}, err
	}
	defer release()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Artifact{}, err
	}
	free := o.freeBytes
	if free == nil {
		free = storageFreeBytes
	}
	if _, err := os.Stat(path); err == nil {
		if artifact.Format == dedupFormat {
			if verifyDedupContext(ctx, path, artifact.Checksum) == nil {
				return artifact, nil
			}
		} else if sum, _, err := sha256FileContext(ctx, path); err == nil && sum == artifact.Checksum {
			return artifact, nil
		}
	}
	if available, known := free(filepath.Dir(path)); !known || artifact.Size < 0 || available < backupReserve || artifact.Size > available-backupReserve {
		return Artifact{}, errBackupDiskFull
	}
	ctx, stopDiskWatch := watchBackupDisk(ctx, filepath.Dir(path))
	defer stopDiskWatch()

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
		if errors.Is(err, os.ErrNotExist) {
			o.invalidateCopy(ctx, item, err)
		}
		return Artifact{}, fmt.Errorf("could not read %s from the target: %w", item.RemoteKey, err)
	}
	defer source.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Artifact{}, err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".offsite-fetch-*")
	if err != nil {
		return Artifact{}, err
	}
	temp := file.Name()
	defer os.Remove(temp)
	guardedWriter := &offsiteFetchWriter{ctx: ctx, file: file, dir: filepath.Dir(path), free: free, limit: artifact.Size}
	if item.Encrypted {
		var passphrase string
		passphrase, err = copyPassphrase(secret, item)
		if passphraseOverride != "" {
			passphrase, err = passphraseOverride, nil
		}
		if err == nil {
			err = panelbackup.Decrypt(guardedWriter, &contextReader{ctx: ctx, reader: source}, passphrase)
			if errors.Is(err, panelbackup.ErrPassphrase) {
				err = ErrOffsitePassphrase
			}
		}
	} else {
		_, err = io.Copy(guardedWriter, &contextReader{ctx: ctx, reader: source})
	}
	if err == nil {
		err = file.Sync()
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
		if errors.Is(err, ErrChecksum) {
			o.invalidateCopy(ctx, item, err)
		}
		_ = os.Remove(temp)
		return Artifact{}, err
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	if artifact.Format == dedupFormat {
		// Put the fetched tar back into the chunk store.
		if err := dedupFetched(ctx, temp, path, artifact.Checksum); err != nil {
			return Artifact{}, err
		}
	} else if err := os.Rename(temp, path); err != nil {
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
	active := map[string]bool{}
	latestPanel := ""
	if o != nil && o.Panel != nil {
		if bundles, err := o.Panel.List(); err == nil {
			var newest time.Time
			for _, b := range bundles {
				if b.CreatedAt.After(newest) {
					newest, latestPanel = b.CreatedAt, b.Name
				}
			}
		}
	}
	if o.ready() != nil {
		summary.Warnings = append(summary.Warnings, "no_offsite")
		return summary
	}
	targets, err := o.Store.ListTargets(ctx)
	if err != nil {
		summary.Warnings = append(summary.Warnings, "status_unavailable")
		return summary
	}
	for _, target := range targets {
		if !target.Enabled {
			continue
		}
		summary.Targets++
		active[target.ID] = target.LastError == ""
		if target.LastError != "" {
			summary.Warnings = append(summary.Warnings, "target_error:"+target.Name)
		}
	}
	copies, listErr := o.Store.ListCopies(ctx, "")
	if listErr != nil {
		summary.Warnings = append(summary.Warnings, "status_unavailable")
	}
	for _, item := range copies {
		if !active[item.TargetID] {
			continue
		}
		switch item.State {
		case CopyUploaded:
			if item.Error != "" {
				summary.Failed++
				continue
			}
			if item.UploadedAt == nil || o.now().Sub(*item.UploadedAt) > 24*time.Hour || o.now().Sub(item.UpdatedAt) > offsiteVerificationMaxAge || item.NextAttemptAt != nil {
				continue
			}
			summary.Uploaded++
			if item.Kind == copyPanel && latestPanel != "" && item.Ref == latestPanel {
				summary.PanelCovered = true
			}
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
	if summary.Targets > 0 && summary.Uploaded == 0 {
		summary.Warnings = append(summary.Warnings, "no_recent_copy")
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
	return OffsiteCopy{ID: "copy-" + uuid.NewSHA1(uuid.NameSpaceOID, []byte(target.ID+"\x00"+kind+"\x00"+ref)).String(), TargetID: target.ID, Kind: kind, Ref: ref, Name: name, RemoteKey: key, Encrypted: target.Encrypt, State: CopyPending, CreatedAt: now, UpdatedAt: now}
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func artifactRemoteKey(item Artifact, encrypt bool) string {
	name := strings.Trim(unsafeKey.ReplaceAllString(item.Name, "-"), "-")
	if name == "" {
		name = "backup"
	}
	format := strings.Trim(unsafeKey.ReplaceAllString(item.Format, ""), ".")
	if item.Format == dedupFormat {
		format = "tar"
	}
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
	verificationContext, stopVerification := context.WithTimeout(ctx, 30*time.Second)
	defer stopVerification()
	verification := &offsiteVerificationBudget{ctx: verificationContext, remaining: 20}
	// Rotate the starting target so large or failing targets cannot indefinitely
	// consume the entire metadata budget before later targets get a turn.
	o.mu.Lock()
	start := o.verificationOffset % len(targets)
	o.verificationOffset = (start + 1) % len(targets)
	o.mu.Unlock()
	targets = append(append([]OffsiteTarget(nil), targets[start:]...), targets[:start]...)
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}
		if !target.Enabled {
			continue
		}
		o.passTarget(ctx, target, artifacts, byID, bundles, bundleSet, verification)
	}
}

func (o *Offsite) passTarget(ctx context.Context, target OffsiteTarget, artifacts []Artifact, byID map[string]Artifact, bundles []panelbackup.Bundle, bundleSet map[string]bool, verification *offsiteVerificationBudget) {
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
		// A backup moved to another host shares the original's file, which
		// is copied already.
		if item.State != ArtifactSucceeded || have[copyArtifact+"\x00"+item.ID] || item.Metadata[metaMigratedFrom] != "" {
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
		if saved, err := o.Store.EnsureCopy(ctx, created); err == nil {
			copies = append(copies, saved)
		}
	}
	if target.PanelBackups {
		for _, bundle := range bundles {
			if have[copyPanel+"\x00"+bundle.Name] || bundle.CreatedAt.Before(target.CreatedAt.Add(-48*time.Hour)) {
				continue
			}
			created := o.newCopy(target, copyPanel, bundle.Name, panelRemoteKey(bundle.Name, target.Encrypt), bundle.Name)
			if saved, err := o.Store.EnsureCopy(ctx, created); err == nil {
				copies = append(copies, saved)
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
	o.verifyRemoteCopies(copies, openStore, verification)
	now := o.now()
	for _, item := range copies {
		if ctx.Err() != nil {
			return
		}
		if (item.State == CopyUploading || item.State == CopyDeleting) && item.NextAttemptAt != nil && item.NextAttemptAt.After(now) {
			continue
		}
		// Retention: a copy whose source is gone goes too, unless the target
		// keeps copies for a number of days and they have not passed yet.
		sourceGone := (item.Kind == copyArtifact && byID[item.Ref].ID == "") || (item.Kind == copyPanel && !bundleSet[item.Ref])
		if sourceGone && item.State != CopyUploading {
			keep := item.State == CopyUploaded && target.KeepDays > 0 && item.UploadedAt != nil && now.Sub(*item.UploadedAt) < time.Duration(target.KeepDays)*24*time.Hour
			// Nor before its Object Lock runs out: the delete would only hide it.
			keep = keep || target.locked(item, now)
			if keep {
				continue
			}
			if item.State == CopyUploaded || item.State == CopyDeleting {
				// Claim BEFORE removing a remote object. A stale retention
				// snapshot must never delete a concurrently repaired copy.
				claimed := item
				expiry := now.Add(offsiteLease)
				claimed.State, claimed.UpdatedAt, claimed.NextAttemptAt = CopyDeleting, now, &expiry
				if ok, err := o.Store.SwapCopy(ctx, item, claimed); err != nil || !ok {
					continue
				}
				removeCtx, stop := context.WithTimeout(ctx, 15*time.Second)
				s := openStore()
				var removeErr error
				if s == nil {
					removeErr = ErrUnavailable
				} else {
					removeErr = s.Remove(removeCtx, item.RemoteKey)
				}
				stop()
				if removeErr != nil {
					failed := claimed
					failed.Error, failed.UpdatedAt = "remote cleanup failed: "+removeErr.Error(), o.now()
					finishCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
					_, _ = o.Store.SwapCopy(finishCtx, claimed, failed)
					finish()
					continue
				} // persisted lease resumes after interruption
				item = claimed
			}
			_, _ = o.Store.DeleteCopyIf(ctx, item)
			continue
		}
		if (item.State != CopyPending && item.State != CopyUploading) || (item.NextAttemptAt != nil && item.NextAttemptAt.After(now)) {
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
	previous := item
	claim := o.now().Truncate(time.Microsecond)
	expires := claim.Add(offsiteLease)
	item.State, item.UpdatedAt, item.NextAttemptAt = CopyUploading, claim, &expires
	if ok, err := o.Store.SwapCopy(ctx, previous, item); err != nil || !ok {
		return
	}
	claimed := item
	transferCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(offsiteLease / 3)
		defer ticker.Stop()
		for {
			select {
			case <-transferCtx.Done():
				return
			case <-ticker.C:
				renewed := claimed
				expiry := o.now().Add(offsiteLease)
				renewed.NextAttemptAt = &expiry
				renewCtx, stop := context.WithTimeout(transferCtx, 10*time.Second)
				ok, err := o.Store.SwapCopy(renewCtx, claimed, renewed)
				stop()
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	size, err := o.send(transferCtx, target, secret, store, item, byID, func() error {
		publishCtx, stop := context.WithTimeout(transferCtx, 10*time.Second)
		defer stop()
		renewed := claimed
		expiry := o.now().Add(offsiteLease)
		renewed.NextAttemptAt = &expiry
		ok, err := o.Store.SwapCopy(publishCtx, claimed, renewed)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("offsite upload lease lost before publication")
		}
		return nil
	})
	cancel()
	<-done
	finalCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	now := o.now()
	item.UpdatedAt = now
	if err == nil {
		item.State, item.Size, item.Error, item.UploadedAt, item.NextAttemptAt = CopyUploaded, size, "", &now, nil
		_, _ = o.Store.SwapCopy(finalCtx, claimed, item)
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
	_, _ = o.Store.SwapCopy(finalCtx, claimed, item)
}

func (o *Offsite) send(ctx context.Context, target OffsiteTarget, secret offsiteSecret, store objstore.Store, item OffsiteCopy, byID map[string]Artifact, beforePublish ...func() error) (int64, error) {
	var path string
	var err error
	dedup := false
	switch item.Kind {
	case copyArtifact:
		artifact, ok := byID[item.Ref]
		if !ok {
			return 0, ErrNotFound
		}
		path, err = o.Center.artifactFile(ctx, artifact)
		dedup = artifact.Format == dedupFormat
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
	var local io.Reader
	if dedup {
		// The copy holds the rebuilt tar, so it restores without the chunks.
		reader, openErr := openDedup(ctx, path)
		if openErr != nil {
			if errors.Is(openErr, os.ErrNotExist) {
				return 0, fmt.Errorf("%w: the local file is gone", ErrNotFound)
			}
			return 0, openErr
		}
		local = reader
	} else {
		file, openErr := os.Open(path)
		if openErr != nil {
			if errors.Is(openErr, os.ErrNotExist) {
				return 0, fmt.Errorf("%w: the local file is gone", ErrNotFound)
			}
			return 0, openErr
		}
		defer file.Close()
		local = file
	}
	writer, err := store.Create(ctx, item.RemoteKey)
	if err != nil {
		return 0, err
	}
	counter := &countingWriter{w: writer}
	source := &contextReader{ctx: ctx, reader: local}
	if item.Encrypted {
		passphrase, keyErr := copyPassphrase(secret, item)
		if keyErr != nil {
			return 0, errors.Join(keyErr, objstore.Abort(writer, ErrInvalid))
		}
		err = panelbackup.Encrypt(counter, source, passphrase)
	} else {
		_, err = io.Copy(counter, source)
	}
	if err != nil {
		return 0, errors.Join(err, objstore.Abort(writer, err))
	}
	if err := ctx.Err(); err != nil {
		_ = objstore.Abort(writer, err)
		return 0, err
	}
	for _, check := range beforePublish {
		if err := check(); err != nil {
			return 0, errors.Join(err, objstore.Abort(writer, err))
		}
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

func (o *Offsite) invalidateCopy(ctx context.Context, item OffsiteCopy, cause error) {
	bounded, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	previous := item
	item.State = CopyFailed
	item.Error = cause.Error()
	item.UpdatedAt = o.now()
	item.NextAttemptAt = nil
	_, _ = o.Store.SwapCopy(bounded, previous, item)
}
