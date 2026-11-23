package software

import (
	"context"
	"errors"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// MarketRelayDir is where relayed market downloads land on a host; the
// market script creates it (mode 1730 for root+agent group, or 0700 for root
// only, with no world access) and moves each file away once it verified it.
const MarketRelayDir = artifactRemoteRoot + "/market-relay" // RELAY_DIR in the market prelude

var relayName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,250}$`)

// AgentUploader is the Agent file channel's upload.
type AgentUploader interface {
	UploadFile(ctx context.Context, user hosts.User, hostID, remotePath, source string) error
}

// MarketRelay sends files the panel downloaded for a market job to the
// host: through the Agent's file channel, or streamed over the host's SSH
// connection.
type MarketRelay struct {
	Agent  AgentUploader
	Direct *DirectExecutor
}

// Send copies localPath to MarketRelayDir/name on the host.
func (m *MarketRelay) Send(ctx context.Context, user hosts.User, host hosts.Host, name, localPath string) error {
	if !relayName.MatchString(name) {
		return ErrArtifactPathInvalid
	}
	remotePath := path.Join(MarketRelayDir, name)
	if strings.EqualFold(host.ConnectionMode, "agent") {
		if m.Agent == nil {
			return ErrUnavailable
		}
		return m.Agent.UploadFile(ctx, user, host.ID, remotePath, localPath)
	}
	if m.Direct == nil || m.Direct.Direct == nil || m.Direct.SSH == nil {
		return ErrUnavailable
	}
	connection, err := m.Direct.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return err
	}
	client, err := m.Direct.SSH.Connect(ctx, connection, m.Direct.HostKey)
	if err != nil {
		return err
	}
	defer client.Close()
	file, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer file.Close()
	// The directory is writable but not listable for other accounts; the
	// name is random and the script checks the SHA-256 before using it.
	quoted := "'" + remotePath + "'"
	if _, err := client.RunFromReader(ctx, "umask 077; cat > "+quoted+".part && mv -f "+quoted+".part "+quoted, file, 2*time.Hour); err != nil {
		return errors.New("transfer over SSH failed: " + err.Error())
	}
	return nil
}

// Mark writes a small marker next to a relayed file (NAME.ok with its
// SHA-256, or NAME.fail with the reason).
func (m *MarketRelay) Mark(ctx context.Context, user hosts.User, host hosts.Host, name string, data []byte) error {
	temp, err := os.CreateTemp("", "sp-relay-mark-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return m.Send(ctx, user, host, name, temp.Name())
}
