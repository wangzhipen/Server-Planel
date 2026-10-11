package software

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/pkg/sftp"
)

const artifactRemoteRoot = "/opt/server-panel/apps/.server-panel-software-artifacts"

var artifactTaskIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var artifactArchitecturePattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// ArtifactStager is the narrow file capability needed by Agent-backed
// software installs. It accepts only server-derived paths and a Panel-cache
// file, never an arbitrary command or caller-selected source.
type ArtifactStager interface {
	Mkdir(context.Context, hosts.User, string, string) error
	UploadFile(context.Context, hosts.User, string, string, string) error
	Move(context.Context, hosts.User, string, string, string) error
	RemoveFile(context.Context, hosts.User, string, string) error
}

func ArtifactRemotePath(sha256sum string) (string, error) {
	if !validSHA256(sha256sum) {
		return "", ErrArtifactInvalid
	}
	return path.Join(artifactRemoteRoot, strings.ToLower(sha256sum)+".artifact"), nil
}

func artifactTransferPath(sha256sum, taskID string) (string, error) {
	finalPath, err := ArtifactRemotePath(sha256sum)
	if err != nil || !artifactTaskIDPattern.MatchString(taskID) {
		return "", ErrInvalidTask
	}
	return finalPath + "." + taskID + ".part", nil
}

func artifactRecordFor(softwareID, version string, artifact Artifact) (ArtifactRecord, error) {
	if err := validateArtifactMetadata(artifact); err != nil {
		return ArtifactRecord{}, err
	}
	record := ArtifactRecord{
		SoftwareID:   softwareID,
		Version:      version,
		Platform:     "linux",
		Architecture: "any",
		Type:         artifactType(artifact),
		SHA256:       strings.ToLower(artifact.SHA256),
		Sources:      []ArtifactSource{{Kind: "OFFICIAL", URL: artifact.ArtifactURL, Priority: 1}},
	}
	if err := validateArtifactRecord(record); err != nil {
		return ArtifactRecord{}, err
	}
	return record, nil
}

func validSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func checksumCommand(filePath, checksum string) string {
	return "printf '%s  %s\\n' " + shellQuote(strings.ToLower(checksum)) + " " + shellQuote(filePath) + " | sha256sum -c -"
}

func artifactArchitectureCheck(architectures []string) (string, error) {
	if len(architectures) == 0 {
		return "", ErrArtifactInvalid
	}
	allowed := map[string]struct{}{}
	for _, architecture := range architectures {
		architecture = strings.ToLower(strings.TrimSpace(architecture))
		if !artifactArchitecturePattern.MatchString(architecture) {
			return "", ErrArtifactInvalid
		}
		switch architecture {
		case "amd64", "x86_64":
			allowed["amd64"], allowed["x86_64"] = struct{}{}, struct{}{}
		case "arm64", "aarch64":
			allowed["arm64"], allowed["aarch64"] = struct{}{}, struct{}{}
		default:
			return "", ErrArtifactUnsupported
		}
	}
	values := make([]string, 0, len(allowed))
	for _, architecture := range []string{"amd64", "x86_64", "arm64", "aarch64"} {
		if _, found := allowed[architecture]; found {
			values = append(values, architecture)
		}
	}
	return "case \"$(uname -m)\" in " + strings.Join(values, "|") + ") ;; *) echo 'target architecture is not supported by this artifact' >&2; exit 1;; esac; ", nil
}

// stageDirectArtifact downloads only on the Panel and transfers the verified
// content over the already authenticated SSH/SFTP connection. The final
// content-addressed target path is promoted only after a target-side checksum
// succeeds.
func stageDirectArtifact(ctx context.Context, connection *remote.SSHConnection, cache *ArtifactManager, taskID, softwareID, version string, artifact Artifact) (string, error) {
	if cache == nil || connection == nil {
		return "", ErrUnavailable
	}
	record, err := artifactRecordFor(softwareID, version, artifact)
	if err != nil {
		return "", err
	}
	key := cache.Acquire(record)
	defer cache.Release(key)
	localPath, err := cache.Download(ctx, record)
	if err != nil {
		return "", err
	}
	if err = VerifyArtifactFile(localPath, record); err != nil {
		return "", err
	}
	finalPath, err := ArtifactRemotePath(record.SHA256)
	if err != nil {
		return "", err
	}
	temporaryPath, err := artifactTransferPath(record.SHA256, taskID)
	if err != nil {
		return "", err
	}
	if artifactExistsAndVerified(ctx, connection, finalPath, record.SHA256) {
		return finalPath, nil
	}
	if err = reportArtifactProgress(ctx, artifactProgress{Stage: string(StageTransferring)}); err != nil {
		return "", err
	}
	if err := uploadArtifactSFTP(ctx, connection, localPath, temporaryPath); err != nil {
		if client, openErr := connection.OpenSFTP(); openErr == nil {
			_ = client.Remove(temporaryPath)
			_ = client.Close()
		}
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			if client, openErr := connection.OpenSFTP(); openErr == nil {
				_ = client.Remove(temporaryPath)
				_ = client.Close()
			}
		}
	}()
	if err = reportArtifactProgress(ctx, artifactProgress{Stage: string(StageVerifyingTransfer)}); err != nil {
		return "", err
	}
	if _, err = connection.Run(ctx, checksumCommand(temporaryPath, record.SHA256)); err != nil {
		return "", fmt.Errorf("%w: target transfer checksum mismatch", ErrArtifactChecksumMismatch)
	}
	client, err := connection.OpenSFTP()
	if err != nil {
		return "", err
	}
	defer client.Close()
	if info, statErr := client.Lstat(finalPath); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", ErrArtifactPathInvalid
		}
		if removeErr := client.Remove(finalPath); removeErr != nil {
			return "", removeErr
		}
	} else if !isSFTPNotFound(statErr) && !errors.Is(statErr, os.ErrNotExist) {
		return "", statErr
	}
	if err := client.Rename(temporaryPath, finalPath); err != nil {
		return "", err
	}
	committed = true
	if _, err := connection.Run(ctx, checksumCommand(finalPath, record.SHA256)); err != nil {
		return "", fmt.Errorf("%w: target artifact verification failed", ErrArtifactChecksumMismatch)
	}
	return finalPath, nil
}

func artifactExistsAndVerified(ctx context.Context, connection *remote.SSHConnection, remotePath, checksum string) bool {
	client, err := connection.OpenSFTP()
	if err != nil {
		return false
	}
	info, statErr := client.Lstat(remotePath)
	_ = client.Close()
	if statErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	_, err = connection.Run(ctx, checksumCommand(remotePath, checksum))
	return err == nil
}

func uploadArtifactSFTP(ctx context.Context, connection *remote.SSHConnection, localPath, remotePath string) error {
	local, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer local.Close()
	client, err := connection.OpenSFTP()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.MkdirAll(artifactRemoteRoot); err != nil {
		return err
	}
	// Refuse symlinked parent directories so an existing path cannot redirect
	// the upload outside the dedicated artifact cache.
	for _, directory := range []string{"/opt", "/opt/server-panel", "/opt/server-panel/apps", artifactRemoteRoot} {
		info, statErr := client.Lstat(directory)
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return ErrArtifactPathInvalid
		}
	}
	if info, statErr := client.Lstat(remotePath); statErr == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
		return ErrArtifactPathInvalid
	} else if statErr != nil && !isSFTPNotFound(statErr) && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	remote, err := client.OpenFile(remotePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return err
	}
	if err = remote.Chmod(0o600); err != nil {
		_ = remote.Close()
		return err
	}
	buffer := make([]byte, 128*1024)
	for {
		if err := ctx.Err(); err != nil {
			_ = remote.Close()
			return err
		}
		read, readErr := local.Read(buffer)
		if read > 0 {
			written := 0
			for written < read {
				n, writeErr := remote.Write(buffer[written:read])
				if writeErr != nil {
					_ = remote.Close()
					return writeErr
				}
				if n == 0 {
					_ = remote.Close()
					return io.ErrShortWrite
				}
				written += n
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = remote.Close()
			return readErr
		}
	}
	if err := remote.Sync(); err != nil {
		_ = remote.Close()
		return err
	}
	return remote.Close()
}

func stageAgentArtifact(ctx context.Context, stager ArtifactStager, cache *ArtifactManager, user hosts.User, hostID, taskID, softwareID, version string, artifact Artifact) error {
	if stager == nil || cache == nil {
		return ErrUnavailable
	}
	record, err := artifactRecordFor(softwareID, version, artifact)
	if err != nil {
		return err
	}
	key := cache.Acquire(record)
	defer cache.Release(key)
	localPath, err := cache.Download(ctx, record)
	if err != nil {
		return err
	}
	if err := VerifyArtifactFile(localPath, record); err != nil {
		return err
	}
	finalPath, err := ArtifactRemotePath(record.SHA256)
	if err != nil {
		return err
	}
	temporaryPath, err := artifactTransferPath(record.SHA256, taskID)
	if err != nil {
		return err
	}
	if err := stager.Mkdir(ctx, user, hostID, artifactRemoteRoot); err != nil {
		return err
	}
	if err = reportArtifactProgress(ctx, artifactProgress{Stage: string(StageTransferring)}); err != nil {
		return err
	}
	if err := stager.UploadFile(ctx, user, hostID, temporaryPath, localPath); err != nil {
		_ = stager.RemoveFile(context.Background(), user, hostID, temporaryPath)
		return err
	}
	if err := stager.Move(ctx, user, hostID, temporaryPath, finalPath); err != nil {
		_ = stager.RemoveFile(context.Background(), user, hostID, temporaryPath)
		return err
	}
	if err = reportArtifactProgress(ctx, artifactProgress{Stage: string(StageVerifyingTransfer), Message: "传输已提交；目标执行器继续校验 SHA-256"}); err != nil {
		return err
	}
	return nil
}

func isSFTPNotFound(err error) bool {
	var status *sftp.StatusError
	return errors.As(err, &status) && status.FxCode() == sftp.ErrSSHFxNoSuchFile
}
