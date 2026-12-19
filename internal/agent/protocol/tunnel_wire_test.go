package protocol

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestTunnelWireBinaryRoundTripAndSavings(t *testing.T) {
	rawPayload := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0xff}, 4096)
	orig := TunnelFrame{
		Type:        "data",
		SessionID:   "sess-42",
		Generation:  7,
		ChannelType: "desktop",
		Purpose:     "rdp",
		Sequence:    99,
		Binary:      rawPayload,
	}

	wire, isBinary, err := EncodeTunnelWire(orig)
	if err != nil {
		t.Fatalf("EncodeTunnelWire failed: %v", err)
	}
	if !isBinary {
		t.Fatal("expected binary-v1 encoding for frame with Binary payload")
	}
	jsonBytes, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	if len(wire) >= len(jsonBytes) {
		t.Fatalf("expected binary wire (%d bytes) to be smaller than JSON base64 (%d bytes)", len(wire), len(jsonBytes))
	}

	decoded, err := DecodeTunnelWire(wire)
	if err != nil {
		t.Fatalf("DecodeTunnelWire failed: %v", err)
	}
	if decoded.Type != orig.Type || decoded.SessionID != orig.SessionID || decoded.Generation != orig.Generation || decoded.Purpose != orig.Purpose || decoded.Sequence != orig.Sequence {
		t.Fatalf("metadata mismatch: got %+v", decoded)
	}
	if !bytes.Equal(decoded.Binary, rawPayload) {
		t.Fatal("binary payload mismatch after round-trip")
	}

	typ, purpose, ch, ok := PeekTunnelWireMeta(wire)
	if !ok || typ != "data" || purpose != "rdp" || ch != "desktop" {
		t.Fatalf("PeekTunnelWireMeta mismatch: %q %q %q ok=%v", typ, purpose, ch, ok)
	}
}

func TestTunnelWireLegacyJSONCompatibility(t *testing.T) {
	orig := TunnelFrame{
		Type:        "data",
		SessionID:   "legacy-1",
		Purpose:     "vnc",
		ChannelType: "desktop",
		Binary:      []byte("rfb-bytes"),
	}
	legacyJSON, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	decoded, err := DecodeTunnelWire(legacyJSON)
	if err != nil {
		t.Fatalf("DecodeTunnelWire(legacyJSON) failed: %v", err)
	}
	if !bytes.Equal(decoded.Binary, orig.Binary) || decoded.SessionID != orig.SessionID {
		t.Fatalf("legacy decode mismatch: %+v", decoded)
	}
	typ, purpose, ch, ok := PeekTunnelWireMeta(legacyJSON)
	if !ok || typ != "data" || purpose != "vnc" || ch != "desktop" {
		t.Fatalf("PeekTunnelWireMeta(legacyJSON) mismatch: %q %q %q ok=%v", typ, purpose, ch, ok)
	}
}

func TestTunnelBinaryHeaderNegotiation(t *testing.T) {
	req := http.Header{}
	if AcceptsBinaryTunnel(req) {
		t.Fatal("empty header must not accept binary tunnel")
	}
	if resp, ok := TunnelBinaryResponseHeader(req); ok || resp != nil {
		t.Fatalf("expected nil response header for legacy peer, got %v %v", resp, ok)
	}
	req.Set(TunnelEncodingHeader, "json, binary-v1")
	resp, ok := TunnelBinaryResponseHeader(req)
	if !ok || !AcceptsBinaryTunnel(resp) {
		t.Fatalf("expected binary-v1 confirmation header, got %v %v", resp, ok)
	}
}

func TestTunnelWSBinaryAndLegacyFallback(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respHeader, bin := TunnelBinaryResponseHeader(r.Header)
		ws, err := upgrader.Upgrade(w, r, respHeader)
		if err != nil {
			return
		}
		defer ws.Close()
		frame, err := ReadTunnelWS(ws)
		if err != nil {
			return
		}
		_ = WriteTunnelWS(ws, frame, bin)
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")

	// Binary-capable peer negotiates BinaryMessage on the wire.
	hdr := http.Header{TunnelEncodingHeader: []string{TunnelEncodingBinaryV1}}
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, hdr)
	if err != nil {
		t.Fatalf("binary dial failed: %v", err)
	}
	defer conn.Close()
	if !AcceptsBinaryTunnel(resp.Header) {
		t.Fatal("server failed to echo binary-v1 response header")
	}
	sample := TunnelFrame{Type: "data", SessionID: "s1", Purpose: "rdp", Binary: []byte{1, 2, 3, 4, 5}}
	if err := WriteTunnelWS(conn, sample, true); err != nil {
		t.Fatalf("WriteTunnelWS failed: %v", err)
	}
	msgType, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage failed: %v", err)
	}
	if msgType != websocket.BinaryMessage {
		t.Fatalf("expected websocket.BinaryMessage, got %d", msgType)
	}
	echoed, err := DecodeTunnelWire(raw)
	if err != nil || !bytes.Equal(echoed.Binary, sample.Binary) {
		t.Fatalf("echoed binary mismatch: %+v err=%v", echoed, err)
	}

	// Legacy peer without header receives JSON TextMessage transparently.
	legacyConn, legacyResp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("legacy dial failed: %v", err)
	}
	defer legacyConn.Close()
	if AcceptsBinaryTunnel(legacyResp.Header) {
		t.Fatal("legacy peer must not receive binary-v1 confirmation header")
	}
	if err := legacyConn.WriteJSON(sample); err != nil {
		t.Fatalf("legacy WriteJSON failed: %v", err)
	}
	legacyType, legacyRaw, err := legacyConn.ReadMessage()
	if err != nil {
		t.Fatalf("legacy ReadMessage failed: %v", err)
	}
	if legacyType != websocket.TextMessage {
		t.Fatalf("expected websocket.TextMessage for legacy peer, got %d", legacyType)
	}
	var legacyFrame TunnelFrame
	if err := json.Unmarshal(legacyRaw, &legacyFrame); err != nil || !bytes.Equal(legacyFrame.Binary, sample.Binary) {
		t.Fatalf("legacy JSON mismatch: %+v err=%v", legacyFrame, err)
	}
}
