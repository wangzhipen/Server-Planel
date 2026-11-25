package backupcenter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
)

// FetchPanelCopy brings an uploaded panel-bundle copy back into a new file
// in dir and returns its path, with the checks a fetched backup gets:
// encrypted copies are authenticated chunk by chunk while they decrypt
// (panelbackup.Decrypt fails on a wrong key and on a damaged or cut file),
// the output is bounded by the uploaded size and the free space, and the
// result must match the checksum the bundle was made with while its local
// sidecar is still there. A copy that is gone from the target or does not
// match is marked failed, as FetchArtifact does. The caller removes the file.
func (o *Offsite) FetchPanelCopy(ctx context.Context, copyID, dir string) (string, error) {
	if err := o.ready(); err != nil {
		return "", err
	}
	item, err := o.findCopy(ctx, copyID)
	if err != nil {
		return "", err
	}
	if item.Kind != copyPanel || item.State != CopyUploaded || item.Size <= 0 {
		return "", fmt.Errorf("%w: only an uploaded panel bundle copy can be fetched", ErrInvalid)
	}
	free := o.freeBytes
	if free == nil {
		free = storageFreeBytes
	}
	if available, known := free(dir); !known || available < backupReserve || item.Size > available-backupReserve {
		return "", errBackupDiskFull
	}
	target, sealed, err := o.Store.GetTarget(ctx, item.TargetID)
	if err != nil {
		return "", err
	}
	secret, err := o.secret(sealed)
	if err != nil {
		return "", err
	}
	store, err := o.storeFor(target, secret)
	if err != nil {
		return "", err
	}
	source, err := store.Open(ctx, item.RemoteKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			o.invalidateCopy(ctx, item, err)
		}
		return "", fmt.Errorf("could not read %s from the target: %w", item.RemoteKey, err)
	}
	defer source.Close()
	file, err := os.CreateTemp(dir, ".panel-drill-fetch-*")
	if err != nil {
		return "", err
	}
	temp := file.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(temp)
		}
	}()
	// The plaintext of an encrypted copy is smaller than what was uploaded.
	guarded := &offsiteFetchWriter{ctx: ctx, file: file, dir: dir, free: free, limit: item.Size}
	if item.Encrypted {
		var passphrase string
		if passphrase, err = copyPassphrase(secret, item); err == nil {
			err = panelbackup.Decrypt(guarded, &contextReader{ctx: ctx, reader: source}, passphrase)
			if errors.Is(err, panelbackup.ErrPassphrase) || errors.Is(err, panelbackup.ErrFormat) {
				err = fmt.Errorf("%w (%v)", ErrOffsitePassphrase, err)
			}
		}
	} else {
		var written int64
		written, err = io.Copy(guarded, &contextReader{ctx: ctx, reader: source})
		if err == nil && written != item.Size {
			err = fmt.Errorf("%w: expected %d bytes, got %d", ErrChecksum, item.Size, written)
		}
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && o.Panel != nil {
		if expected := panelBundleChecksum(o.Panel, item.Ref); expected != "" {
			var sum string
			if sum, _, err = sha256FileContext(ctx, temp); err == nil && !strings.EqualFold(sum, expected) {
				err = ErrChecksum
			}
		}
	}
	if err != nil {
		if errors.Is(err, ErrChecksum) {
			o.invalidateCopy(ctx, item, err)
		}
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	keep = true
	return temp, nil
}

// panelBundleChecksum is the SHA-256 panel-backup.sh recorded for a bundle,
// or "" once the local bundle (and its sidecar) has been rotated away; the
// bundle's own SHA256SUMS still covers every file inside it.
func panelBundleChecksum(panel interface {
	List() ([]panelbackup.Bundle, error)
}, name string) string {
	bundles, err := panel.List()
	if err != nil {
		return ""
	}
	for _, bundle := range bundles {
		if bundle.Name == name {
			return strings.TrimSpace(bundle.SHA256)
		}
	}
	return ""
}
