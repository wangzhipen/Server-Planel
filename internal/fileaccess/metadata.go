package fileaccess

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
)

// EditMutex serializes cooperating file operations in this executor process.
// It is deliberately NOT an operating-system CAS: unrelated host processes
// can still modify a file. Clients must expose that limitation.
var EditMutex sync.Mutex

var ErrConflict = errors.New("FILE_CONFLICT: remote content changed; reload before saving")

func Revision(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// PermissionMode accepts ordinary Unix rwx bits only. Ownership, setuid,
// setgid and sticky bits require a separate, privileged product capability.
func PermissionMode(value string) (uint32, error) {
	if len(value) != 3 {
		return 0, errors.New("permission mode must contain three octal digits")
	}
	for _, digit := range value {
		if digit < '0' || digit > '7' {
			return 0, errors.New("permission mode must contain three octal digits")
		}
	}
	mode, err := strconv.ParseUint(value, 8, 9)
	return uint32(mode), err
}

func PermissionText(mode uint32) string { return fmt.Sprintf("%03o", mode&0777) }

// PermissionMetadata retains special bits for truthful display; accepting a
// chmod request remains limited to ordinary rwx permissions.
func PermissionMetadata(mode os.FileMode) string {
	bits := uint32(mode.Perm())
	if mode&os.ModeSetuid != 0 {
		bits |= 04000
	}
	if mode&os.ModeSetgid != 0 {
		bits |= 02000
	}
	if mode&os.ModeSticky != 0 {
		bits |= 01000
	}
	if bits > 0777 {
		return fmt.Sprintf("%04o", bits)
	}
	return PermissionText(bits)
}
