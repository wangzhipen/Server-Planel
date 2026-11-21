//go:build linux

package agentclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
	"github.com/dapenginfo/server-panel-v4/internal/softwarebroker"
)

// brokerReadPiece is the most one broker "read" returns.
const brokerReadPiece = 256 << 10

func init() {
	if os.Geteuid() != 0 {
		logship.RestrictedRead = brokerReadLog
	}
}

// brokerReadLog reads a log file the non-root Agent cannot open through the
// root broker, in the pieces its "read" action allows (LG-01).
func brokerReadLog(ctx context.Context, path string, offset, limit int64) ([]byte, error) {
	out := []byte{}
	for int64(len(out)) < limit {
		length := min(limit-int64(len(out)), brokerReadPiece)
		piece, eof, err := brokerReadOnce(ctx, path, offset+int64(len(out)), length)
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		out = append(out, piece...)
		if eof || len(piece) == 0 {
			break
		}
	}
	return out, nil
}

func brokerReadOnce(ctx context.Context, path string, offset, length int64) ([]byte, bool, error) {
	id := make([]byte, 8)
	_, _ = rand.Read(id)
	payload, _ := json.Marshal(protocol.FileRequest{Action: "read", Path: path, Offset: offset, Length: length})
	frame := protocol.TunnelFrame{Type: "file", SessionID: "oplog-" + hex.EncodeToString(id), Payload: payload}
	readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var reply *protocol.TunnelFrame
	handled := softwarebroker.RelayFile(readCtx, softwarebroker.SocketPath, []string{filepath.Dir(path)}, frame, func(got protocol.TunnelFrame) error {
		if reply == nil {
			copied := got
			reply = &copied
		}
		return nil
	})
	// Drop the broker's session for this one-off read.
	softwarebroker.RelayFile(readCtx, softwarebroker.SocketPath, []string{filepath.Dir(path)}, protocol.TunnelFrame{Type: "close", SessionID: frame.SessionID}, func(protocol.TunnelFrame) error { return nil })
	if !handled {
		return nil, false, os.ErrPermission
	}
	if reply == nil {
		return nil, false, errors.New("log read: no reply from the file helper")
	}
	if reply.Type == "error" {
		return nil, false, errors.New("log read: " + reply.Error)
	}
	var result struct {
		Content string `json:"content"`
		Raw     []byte `json:"raw"`
		Length  int    `json:"length"`
		EOF     bool   `json:"eof"`
	}
	if json.Unmarshal(reply.Payload, &result) != nil {
		return nil, false, errors.New("log read: unreadable reply")
	}
	data := result.Raw
	if data == nil {
		data = []byte(result.Content)
	}
	return data, result.EOF, nil
}
