package software

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	deployment "github.com/dapenginfo/server-panel-v4/deploy"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/componentidentity"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

const brokerSoftwareID = "panel-docker-broker"
const brokerBinaryName = "server-panel-docker-broker"

var brokerAccountPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
var brokerStagePattern = regexp.MustCompile(`^/tmp/server-panel-broker\.[A-Za-z0-9]{10}$`)

type brokerContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *brokerContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// The broker is a trusted release component, not an upload or caller-selected
// artifact. Check its protected release directory, pinned checksum and ABI
// before transferring any executable to a privileged installation operation.
func readBrokerBundle(ctx context.Context) ([]byte, string, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, "", err
	}
	file := filepath.Join(filepath.Dir(executable), brokerBinaryName)
	manifest := filepath.Join(filepath.Dir(executable), "SHA256SUMS")
	if err = protectedBrokerFile(file); err != nil {
		return nil, "", err
	}
	if err = protectedBrokerFile(manifest); err != nil {
		return nil, "", err
	}
	info, err := os.Stat(file)
	if err != nil || info.Size() < 1 || info.Size() > 64<<20 {
		return nil, "", fmt.Errorf("%w: broker release size", ErrUnavailable)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, "", err
	}
	sums, err := os.ReadFile(manifest)
	if err != nil || len(sums) > 64<<10 {
		return nil, "", fmt.Errorf("%w: broker release checksums", ErrUnavailable)
	}
	digest, err := verifyBrokerBundle(data, string(sums))
	if err != nil {
		return nil, "", err
	}
	identityCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(identityCtx, file, "--identity")
	output := &brokerIdentityOutput{}
	command.Stdout = output
	if err = command.Run(); err != nil {
		return nil, "", fmt.Errorf("%w: broker build identity unavailable", ErrUnavailable)
	}
	if err = verifyBrokerIdentity(output.value.Bytes(), componentidentity.Commit); err != nil {
		return nil, "", err
	}
	return data, digest, nil
}

func verifyBrokerBundle(data []byte, sums string) (string, error) {
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	matched := 0
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == brokerBinaryName {
			if fields[0] != digest {
				return "", fmt.Errorf("%w: broker checksum mismatch", ErrArtifactChecksumMismatch)
			}
			matched++
		}
	}
	if matched != 1 {
		return "", fmt.Errorf("%w: broker checksum must be uniquely pinned", ErrArtifactInvalid)
	}
	binary, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("%w: broker is not an ELF executable", ErrArtifactInvalid)
	}
	defer binary.Close()
	if binary.Machine != elf.EM_X86_64 || binary.Class != elf.ELFCLASS64 || (binary.Type != elf.ET_EXEC && binary.Type != elf.ET_DYN) {
		return "", fmt.Errorf("%w: broker requires Linux amd64", ErrArtifactUnsupported)
	}
	return digest, nil
}

func brokerInventory(ctx context.Context, client *remote.SSHConnection) (Installation, error) {
	item, _ := GetSoftware(brokerSoftwareID)
	out, err := client.Run(ctx, "if [ -x /usr/local/sbin/server-panel-docker-broker ]; then printf present; else printf absent; fi")
	if err != nil {
		return Installation{}, err
	}
	if strings.TrimSpace(out) == "absent" {
		return inventoryEntry(item, "direct", true, false, ""), nil
	}
	if strings.TrimSpace(out) != "present" {
		return Installation{}, ErrVerificationFailed
	}
	request, _ := json.Marshal(protocol.DockerRequest{Action: "status"})
	out, err = client.RunInputWithTimeout(ctx, "/usr/local/sbin/server-panel-docker-broker --client-stdio", request, 15*time.Second)
	entry := inventoryEntry(item, "direct", true, true, "system")
	entry.ServiceStatus = brokerStatus(out, err)

	return entry, nil
}

func executeBrokerInstall(ctx context.Context, client *remote.SSHConnection, username string, task Task, log func(string, string) error) (resultErr error) {
	if !artifactTaskIDPattern.MatchString(task.ID) || !brokerAccountPattern.MatchString(username) || username == "root" || task.Version != "system" {
		return ErrUnsupportedTarget
	}
	if task.Operation != "install" && task.Operation != "repair" && task.Operation != "upgrade" && task.Operation != "uninstall" {
		return ErrUnsupportedSoftware
	}
	data, digest, err := readBrokerBundle(ctx)
	if err != nil {
		return err
	}
	dir, err := client.Run(ctx, "umask 077; mktemp -d /tmp/server-panel-broker.XXXXXXXXXX")
	if err != nil {
		return err
	}
	dir = strings.TrimSpace(dir)
	if !brokerStagePattern.MatchString(dir) {
		return ErrArtifactPathInvalid
	}
	files, err := client.OpenSFTP()
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, cleanupErr := client.Run(cleanupCtx, "rmdir -- "+shellQuote(dir)); cleanupErr != nil && log != nil {
			_ = log("system", "Broker staging directory cleanup unavailable: "+dir)
		}
		return err
	}
	defer files.Close()
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			_ = files.Close()
		case <-stopWatch:
		}
	}()
	// Cleanup is restricted to the two exact files and the private directory
	// allocated for this task; no recursive shell deletion is used.
	defer func() {
		var cleanupErrors []error
		for _, name := range []string{brokerBinaryName, "broker.service"} {
			if err := files.Remove(path.Join(dir, name)); err != nil && !isSFTPNotFound(err) && !errors.Is(err, os.ErrNotExist) {
				cleanupErrors = append(cleanupErrors, err)
			}
		}
		if err := files.RemoveDirectory(dir); err != nil {
			cleanupErrors = append(cleanupErrors, err)
		}
		if len(cleanupErrors) > 0 {
			if log != nil {
				_ = log("system", "Broker staging cleanup incomplete; inspect task-owned directory: "+dir)
			}
			resultErr = errors.Join(resultErr, fmt.Errorf("%w: broker staging cleanup incomplete", ErrVerificationFailed))
		}
	}()
	for name, content := range map[string][]byte{brokerBinaryName: data, "broker.service": []byte(strings.ReplaceAll(deployment.RestrictedDockerBrokerUnit, "\r\n", "\n"))} {
		file, openErr := files.OpenFile(path.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if openErr != nil {
			return openErr
		}
		_, copyErr := io.Copy(file, &brokerContextReader{ctx: ctx, reader: bytes.NewReader(content)})
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err = files.Chmod(path.Join(dir, name), 0o600); err != nil {
			return err
		}
	}
	unitHash := sha256.Sum256([]byte(strings.ReplaceAll(deployment.RestrictedDockerBrokerUnit, "\r\n", "\n")))
	command := "sudo -n /bin/sh -s -- " + shellQuote(path.Join(dir, brokerBinaryName)) + " " + shellQuote(path.Join(dir, "broker.service")) + " " + shellQuote(username) + " " + shellQuote(digest) + " " + shellQuote(hex.EncodeToString(unitHash[:])) + " " + shellQuote(task.Operation)
	output, err := client.RunInputWithTimeout(ctx, command, []byte(strings.ReplaceAll(deployment.RestrictedDockerBrokerInstaller, "\r\n", "\n")), 45*time.Second)
	if log != nil && output != "" {
		_ = log("system", output)
	}
	return err
}

func brokerStatus(output string, runErr error) string {
	if runErr != nil {
		return "unavailable"
	}
	var result struct {
		Handled  bool                    `json:"handled"`
		Response protocol.DockerResponse `json:"response"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil || !result.Handled || !result.Response.Success || result.Response.Error != "" || !result.Response.Status.Running {
		return "unavailable"
	}
	return "running"
}

type brokerIdentityOutput struct{ value bytes.Buffer }

func (b *brokerIdentityOutput) Write(data []byte) (int, error) {
	if b.value.Len()+len(data) > 1024 {
		return 0, ErrArtifactInvalid
	}
	return b.value.Write(data)
}
func verifyBrokerIdentity(data []byte, expectedCommit string) error {
	var identity struct {
		Component string `json:"component"`
		Commit    string `json:"commit"`
		Protocol  string `json:"protocol"`
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(expectedCommit) || json.Unmarshal(data, &identity) != nil || identity.Component != "docker-broker" || identity.Commit != expectedCommit || identity.Protocol != componentidentity.Protocol {
		return fmt.Errorf("%w: broker source or protocol does not match Panel", ErrArtifactInvalid)
	}
	return nil
}
