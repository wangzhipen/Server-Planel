package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gorilla/websocket"
)

const (
	// TunnelEncodingHeader negotiates optional binary WebSocket framing on
	// Agent <-> Panel and Relay WebSocket tunnels. Older peers ignore this
	// header and stay on JSON text frames transparently.
	TunnelEncodingHeader   = "X-V8-Tunnel-Encoding"
	TunnelEncodingBinaryV1 = "binary-v1"
)

var (
	tunnelBinaryMagic = [4]byte{'V', '8', 'B', '1'}
	errInvalidWire    = errors.New("invalid binary tunnel frame")
)

// AcceptsBinaryTunnel reports whether the HTTP header advertises or confirms
// the binary-v1 tunnel framing capability.
func AcceptsBinaryTunnel(header http.Header) bool {
	if header == nil {
		return false
	}
	for _, raw := range header.Values(TunnelEncodingHeader) {
		for _, part := range strings.Split(raw, ",") {
			if strings.EqualFold(strings.TrimSpace(part), TunnelEncodingBinaryV1) {
				return true
			}
		}
	}
	return false
}

// TunnelBinaryResponseHeader builds the WebSocket upgrade response header
// confirming binary-v1 framing when the client requested it.
func TunnelBinaryResponseHeader(requestHeader http.Header) (http.Header, bool) {
	if !AcceptsBinaryTunnel(requestHeader) {
		return nil, false
	}
	return http.Header{TunnelEncodingHeader: []string{TunnelEncodingBinaryV1}}, true
}

// EncodeTunnelWire encodes frame into binary-v1 wire bytes when Binary is
// non-empty, avoiding +33% JSON base64 overhead on hot desktop/file streams.
// Frames without Binary remain plain JSON.
func EncodeTunnelWire(frame TunnelFrame) ([]byte, bool, error) {
	if len(frame.Binary) == 0 {
		raw, err := json.Marshal(frame)
		return raw, false, err
	}
	meta := frame
	meta.Binary = nil
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, false, err
	}
	out := make([]byte, 8+len(metaJSON)+len(frame.Binary))
	copy(out[0:4], tunnelBinaryMagic[:])
	binary.BigEndian.PutUint32(out[4:8], uint32(len(metaJSON)))
	copy(out[8:8+len(metaJSON)], metaJSON)
	copy(out[8+len(metaJSON):], frame.Binary)
	return out, true, nil
}

// DecodeTunnelWire decodes either a binary-v1 wire frame or a legacy JSON frame.
func DecodeTunnelWire(raw []byte) (TunnelFrame, error) {
	var frame TunnelFrame
	if len(raw) >= 8 && raw[0] == tunnelBinaryMagic[0] && raw[1] == tunnelBinaryMagic[1] && raw[2] == tunnelBinaryMagic[2] && raw[3] == tunnelBinaryMagic[3] {
		metaLen := binary.BigEndian.Uint32(raw[4:8])
		if uint64(metaLen) > uint64(len(raw)-8) {
			return TunnelFrame{}, errInvalidWire
		}
		if err := json.Unmarshal(raw[8:8+metaLen], &frame); err != nil {
			return TunnelFrame{}, err
		}
		payload := raw[8+metaLen:]
		if len(payload) > 0 {
			frame.Binary = append([]byte(nil), payload...)
		}
		return frame, nil
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return TunnelFrame{}, err
	}
	return frame, nil
}

// PeekTunnelWireMeta extracts Type, Purpose, and ChannelType without parsing
// or copying the raw binary payload, keeping Relay priority scheduling O(1).
func PeekTunnelWireMeta(raw []byte) (typ, purpose, channelType string, ok bool) {
	metaBytes := raw
	if len(raw) >= 8 && raw[0] == tunnelBinaryMagic[0] && raw[1] == tunnelBinaryMagic[1] && raw[2] == tunnelBinaryMagic[2] && raw[3] == tunnelBinaryMagic[3] {
		metaLen := binary.BigEndian.Uint32(raw[4:8])
		if uint64(metaLen) > uint64(len(raw)-8) {
			return "", "", "", false
		}
		metaBytes = raw[8 : 8+metaLen]
	}
	var meta struct {
		Type        string `json:"type"`
		Purpose     string `json:"purpose"`
		ChannelType string `json:"channelType"`
	}
	if json.Unmarshal(metaBytes, &meta) != nil {
		return "", "", "", false
	}
	return meta.Type, meta.Purpose, meta.ChannelType, true
}

// WriteTunnelWS writes a TunnelFrame over WebSocket, using a raw BinaryMessage
// when binary-v1 framing was negotiated and the frame carries binary data.
func WriteTunnelWS(ws *websocket.Conn, frame TunnelFrame, binaryEnabled bool) error {
	if binaryEnabled && len(frame.Binary) > 0 {
		wire, _, err := EncodeTunnelWire(frame)
		if err != nil {
			return err
		}
		return ws.WriteMessage(websocket.BinaryMessage, wire)
	}
	return ws.WriteJSON(frame)
}

// ReadTunnelWS reads either a JSON TextMessage or a binary-v1 BinaryMessage.
func ReadTunnelWS(ws *websocket.Conn) (TunnelFrame, error) {
	msgType, data, err := ws.ReadMessage()
	if err != nil {
		return TunnelFrame{}, err
	}
	if msgType == websocket.BinaryMessage {
		return DecodeTunnelWire(data)
	}
	var frame TunnelFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		return TunnelFrame{}, err
	}
	return frame, nil
}
