package agentclient

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Staged uploads (B4-01/B4-02, 2026-11 inspection). An upload used to write
// the target directly and refuse any existing name, so "overwrite" always
// failed, and a dropped connection left a cut-off file under the real name
// that then blocked every retry. Now the data goes to a hidden file in the
// same folder, which a retry continues, and finalize moves it into place:
// over an existing file only when the user confirmed the overwrite.

const stagedSuffix = ".sp-upload"

// stagedUploadAge is how long an abandoned hidden upload file is kept for a
// retry before the next upload into the same folder removes it.
const stagedUploadAge = 7 * 24 * time.Hour

// stagedPath is the hidden file an upload to target writes first.
func stagedPath(target string) string {
	name := "." + filepath.Base(target) + stagedSuffix
	if len(name) > 255 {
		sum := sha256.Sum256([]byte(filepath.Base(target)))
		name = "." + hex.EncodeToString(sum[:8]) + stagedSuffix
	}
	return filepath.Join(filepath.Dir(target), name)
}

func (o *Operations) stagedBegin(id, target string, request protocol.FileRequest) any {
	if existing, err := os.Lstat(target); err == nil {
		if !request.Overwrite {
			return map[string]string{"error": "upload target already exists"}
		}
		if !existing.Mode().IsRegular() {
			return map[string]string{"error": "upload target is not a regular file"}
		}
	}
	removeStaleUploads(filepath.Dir(target), time.Now())
	temp := stagedPath(target)
	var file *os.File
	offset := int64(0)
	if info, err := os.Lstat(temp); err == nil {
		switch {
		case request.Resume && info.Mode().IsRegular() && (request.Size <= 0 || info.Size() <= request.Size):
			opened, openErr := os.OpenFile(temp, os.O_RDWR, 0)
			if openErr != nil {
				return map[string]string{"error": "upload resume failed"}
			}
			file, offset = opened, info.Size()
		default:
			if removeErr := os.Remove(temp); removeErr != nil {
				return map[string]string{"error": "upload begin failed"}
			}
		}
	}
	if file == nil {
		created, err := os.OpenFile(temp, os.O_CREATE|os.O_RDWR|os.O_EXCL, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrPermission) {
				return map[string]string{"error": "upload begin failed: permission denied"}
			}
			return map[string]string{"error": "upload begin failed"}
		}
		file = created
	}
	digest := sha256.New()
	if offset > 0 {
		if _, err := io.CopyN(digest, file, offset); err != nil {
			_ = file.Close()
			return map[string]string{"error": "upload resume failed"}
		}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		return map[string]string{"error": "upload seek failed"}
	}
	o.uploads[id] = &uploadSession{path: temp, file: file, hash: digest, size: request.Size, written: offset, created: true, staged: true, target: target, overwrite: request.Overwrite}
	return map[string]any{"success": true, "action": "upload.begin", "path": target, "size": request.Size, "offset": offset, "staged": true}
}

// stagedFinalize moves a verified hidden file to its real name.
func (o *Operations) stagedFinalize(u *uploadSession, size int64, checksum string) any {
	existing, err := os.Lstat(u.target)
	replaced := err == nil
	if replaced {
		// Keep the hidden file: the user can retry with overwrite.
		if !u.overwrite || !existing.Mode().IsRegular() {
			return map[string]string{"error": "upload target already exists"}
		}
		if err := os.Chmod(u.path, existing.Mode().Perm()); err != nil {
			return map[string]string{"error": "upload replace failed"}
		}
		if runtime.GOOS != "windows" {
			file, openErr := os.OpenFile(u.path, os.O_RDWR, 0)
			if openErr != nil {
				return map[string]string{"error": "upload replace failed"}
			}
			ownerErr := preserveFileOwner(file, existing)
			_ = file.Close()
			if ownerErr != nil {
				return map[string]string{"error": "upload cannot keep the file's owner"}
			}
		}
	}
	if err := os.Rename(u.path, u.target); err != nil {
		return map[string]string{"error": "upload replace failed"}
	}
	if o.adoptParent && !replaced {
		_ = adoptParent(u.target, false)
		o.ownShared(u.target)
	}
	return map[string]any{"success": true, "action": "upload.finalize", "path": u.target, "size": size, "checksum": checksum, "replaced": replaced}
}

// removeStaleUploads deletes hidden upload files nobody resumed for a week.
func removeStaleUploads(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, stagedSuffix) || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > stagedUploadAge {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
