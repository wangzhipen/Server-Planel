package operations

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
)

// The panel-side TCP check may not reach the panel's own loopback services
// unless the caller is an admin.
func TestLocalNetworkDiagGuardsInternal(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port, _ := strconv.Atoi(strings.TrimPrefix(listener.Addr().String(), "127.0.0.1:"))
	in := NetworkDiagInput{Kind: "tcp", Target: "127.0.0.1", Port: port}
	res, err := RunLocalNetworkDiag(context.Background(), in, false)
	if err != nil || res.OK || !strings.Contains(res.Summary, "not allowed") {
		t.Fatalf("member reached loopback: %+v %v", res, err)
	}
	res, err = RunLocalNetworkDiag(context.Background(), in, true)
	if err != nil || !res.OK {
		t.Fatalf("admin blocked: %+v %v", res, err)
	}
}
