package softwarebroker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

type fileRelayRequest struct {
	Roots []string             `json:"roots"`
	Frame protocol.TunnelFrame `json:"frame"`
}

// RelayFile runs one file frame in the root broker and passes every response
// frame to send. handled=false means this host has no broker socket and the
// caller should serve the frame itself.
func RelayFile(ctx context.Context, socket string, roots []string, frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) bool {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	// The cause goes with the error (B4-07): "unavailable" alone could not
	// tell a missing socket from a refused or garbled request.
	fail := func(cause string) bool {
		if frame.Type != "close" {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "restricted file helper is unavailable: " + cause})
		}
		return true
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return fail("no helper socket")
	}
	body, err := json.Marshal(fileRelayRequest{Roots: roots, Frame: frame})
	if err != nil || len(body) > 4<<20 {
		return fail("request too large")
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://software-helper/v1/file", bytes.NewReader(body))
	if err != nil {
		return fail("request failed")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		return fail("connect: " + err.Error())
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fail("status " + response.Status)
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var reply protocol.TunnelFrame
		if json.Unmarshal(scanner.Bytes(), &reply) != nil {
			return fail("unreadable reply")
		}
		if send(reply) != nil {
			return true
		}
	}
	if scanner.Err() != nil {
		return fail("reply cut off: " + scanner.Err().Error())
	}
	return true
}
