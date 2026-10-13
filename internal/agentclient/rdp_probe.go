package agentclient

import (
	"io"
	"net"
	"strconv"
	"time"
)

// rdpConnectionRequest is an X.224 Connection Request carrying an RDP
// Negotiation Request for TLS and CredSSP (MS-RDPBCGR 2.2.1.1).
var rdpConnectionRequest = []byte{
	0x03, 0x00, 0x00, 0x13, // TPKT, length 19
	0x0e, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00, // X.224 CR TPDU
	0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00, // RDP_NEG_REQ: TLS|CredSSP
}

// probeRDP reports whether a local service on port answers like an RDP
// server (an X.224 Connection Confirm), not merely whether the port is open.
func probeRDP(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err = conn.Write(rdpConnectionRequest); err != nil {
		return false
	}
	reply := make([]byte, 11)
	if _, err = io.ReadFull(conn, reply); err != nil {
		return false
	}
	return reply[0] == 0x03 && reply[1] == 0x00 && reply[5]&0xf0 == 0xd0
}
