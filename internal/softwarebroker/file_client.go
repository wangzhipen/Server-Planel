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
	fail := func() bool {
		if frame.Type != "close" {
			_ = send(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "restricted file helper is unavailable"})
		}
		return true
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return fail()
	}
	body, err := json.Marshal(fileRelayRequest{Roots: roots, Frame: frame})
	if err != nil || len(body) > 4<<20 {
		return fail()
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://software-helper/v1/file", bytes.NewReader(body))
	if err != nil {
		return fail()
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		return fail()
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fail()
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		var reply protocol.TunnelFrame
		if json.Unmarshal(scanner.Bytes(), &reply) != nil {
			return fail()
		}
		if send(reply) != nil {
			return true
		}
	}
	return true
}
