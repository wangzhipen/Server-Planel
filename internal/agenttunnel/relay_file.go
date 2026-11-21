package agenttunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// RelayFileResult is RelayFileResumeProgress that also reports how many bytes
// the destination holds and the checksum it computed, so a task whose size
// was unknown up front still records what was actually copied.
func RelayFileResult(ctx context.Context, source, destination *Channel, sourcePath, destinationPath string, size int64, checksum string, offset int64, cancel <-chan struct{}, progress func(int64) error) (int64, string, error) {
	fail := func(err error) (int64, string, error) { return 0, "", err }
	if source == nil || destination == nil || sourcePath == "" || destinationPath == "" {
		return fail(ErrRelayInterrupted)
	}
	if offset < 0 || (size > 0 && offset > size) {
		return fail(ErrRelayInterrupted)
	}
	// A current destination writes a hidden file, says how much of it it
	// already holds and moves it into place at the end, so a resume continues
	// from what really arrived (B4-05). An older one ignores these fields.
	if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Payload: protocolPayload(protocol.FileRequest{Action: "upload.begin", Path: destinationPath, Size: size, Offset: offset, Staged: true, Resume: true})}); err != nil {
		return fail(err)
	}
	begin, err := awaitReply(ctx, destination)
	if err != nil {
		return fail(err)
	}
	chunkLimit := relayLegacyChunk
	if begin.Staged {
		offset = begin.Offset
		if offset < 0 || (size > 0 && offset > size) {
			return fail(fmt.Errorf("destination Agent: resume offset is invalid: %w", ErrRelayInterrupted))
		}
		chunkLimit = relayUploadChunk
	}
	readFrom := func(at int64) error {
		return source.Send(protocol.TunnelFrame{Type: "data", SessionID: source.SessionID(), Payload: protocolPayload(protocol.FileRequest{Action: "download", Path: sourcePath, Offset: at, Length: relayDownloadChunk, Limit: relaySegment})})
	}
	if err := readFrom(offset); err != nil {
		return fail(err)
	}
	acknowledged, sent := offset, offset
	var sequence uint64
	var inFlight []int64
	// settle waits for destination replies until at most keep chunks are
	// unanswered. Several chunks in flight keep the line busy (B4-06): one
	// chunk per round trip made a 10 MB copy take over a minute.
	settle := func(keep int) error {
		for len(inFlight) > keep {
			if _, err := awaitReply(ctx, destination); err != nil {
				return err
			}
			acknowledged += inFlight[0]
			inFlight = inFlight[1:]
			if progress != nil {
				if err := progress(acknowledged); err != nil {
					return err
				}
			}
		}
		return nil
	}
	var sourceSize, sourceModified int64
	for {
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-cancel:
			return fail(ErrRelayInterrupted)
		default:
		}
		frame, err := receiveStep(ctx, source)
		if err != nil {
			return fail(fmt.Errorf("waiting for the source Agent: %w", err))
		}
		if frame.Type == "error" || frame.Type == "closed" {
			return fail(fmt.Errorf("source Agent: %s: %w", firstNonEmpty(frame.Error, frame.Type), ErrRelayInterrupted))
		}
		if frame.Type != "data" {
			continue
		}
		var chunk struct {
			protocol.FileRequest
			Modified int64 `json:"modified"`
		}
		if json.Unmarshal(frame.Payload, &chunk) != nil {
			return fail(ErrRelayInterrupted)
		}
		switch chunk.Action {
		case "download.chunk":
			var data []byte
			if json.Unmarshal(chunk.Data, &data) != nil || chunk.Offset != sent {
				return fail(fmt.Errorf("source Agent: chunk out of order: %w", ErrRelayInterrupted))
			}
			if size > 0 && sent+int64(len(data)) > size {
				return fail(fmt.Errorf("source file changed during transfer: %w", ErrRelayInterrupted))
			}
			for len(data) > 0 {
				piece := data
				if len(piece) > chunkLimit {
					piece = data[:chunkLimit]
				}
				data = data[len(piece):]
				if err := settle(relayWindow - 1); err != nil {
					return fail(err)
				}
				payload := protocolPayload(protocol.FileRequest{Action: "upload.chunk", Offset: sent, Sequence: sequence, Data: bytesJSON(piece)})
				if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Payload: payload}); err != nil {
					return fail(err)
				}
				sequence++
				sent += int64(len(piece))
				inFlight = append(inFlight, int64(len(piece)))
			}
		case "download.segment":
			if chunk.Offset != sent {
				return fail(fmt.Errorf("source Agent: segment out of order: %w", ErrRelayInterrupted))
			}
			if sourceSize == 0 && sourceModified == 0 {
				sourceSize, sourceModified = chunk.Size, chunk.Modified
			} else if chunk.Size != sourceSize || chunk.Modified != sourceModified {
				return fail(fmt.Errorf("source file changed during transfer: %w", ErrRelayInterrupted))
			}
			if err := readFrom(sent); err != nil {
				return fail(err)
			}
		case "download.finalize":
			if err := settle(0); err != nil {
				return fail(err)
			}
			if size > 0 && acknowledged != size {
				return fail(ErrRelayInterrupted)
			}
			payload := protocolPayload(protocol.FileRequest{Action: "upload.finalize", Checksum: checksum, Size: size})
			if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Payload: payload}); err != nil {
				return fail(err)
			}
			done, err := awaitReply(ctx, destination)
			if err != nil {
				return fail(err)
			}
			if checksum != "" && done.Checksum != "" && !strings.EqualFold(checksum, done.Checksum) {
				return fail(fmt.Errorf("destination Agent: checksum mismatch: %w", ErrRelayInterrupted))
			}
			final := done.Checksum
			if final == "" {
				final = checksum
			}
			return acknowledged, final, nil
		default:
			return fail(ErrRelayInterrupted)
		}
	}
}

const (
	// relayDownloadChunk is what the relay asks one source frame to carry;
	// an older source Agent sends 64 KiB whatever is asked.
	relayDownloadChunk = 256 << 10
	// relayUploadChunk is the most one destination chunk carries to a
	// current Agent; relayLegacyChunk is the older Agents' limit.
	relayUploadChunk = 256 << 10
	relayLegacyChunk = 64 << 10
	// relaySegment is how much the source sends before the relay asks for
	// more. It stays well inside the channel's queue, so a slow destination
	// never stalls the source Agent's tunnel.
	relaySegment = 4 << 20
	// relayWindow is how many destination chunks may await a reply.
	relayWindow = 8
)

type relayReply struct {
	Error    string `json:"error"`
	Checksum string `json:"checksum"`
	Offset   int64  `json:"offset"`
	Staged   bool   `json:"staged"`
}

// relayStepTimeout bounds every wait on an Agent reply, so a lost frame or a
// silent Agent fails the transfer instead of leaving it "running" forever.
const relayStepTimeout = 60 * time.Second

func receiveStep(ctx context.Context, channel *Channel) (protocol.TunnelFrame, error) {
	stepCtx, cancel := context.WithTimeout(ctx, relayStepTimeout)
	defer cancel()
	return channel.Receive(stepCtx)
}

// awaitReply reads the destination's answer to its oldest request and puts
// the Agent's own words into the error (B4-04).
func awaitReply(ctx context.Context, destination *Channel) (relayReply, error) {
	var result relayReply
	frame, err := receiveStep(ctx, destination)
	if err != nil {
		return result, fmt.Errorf("waiting for the destination Agent: %w", err)
	}
	if frame.Type == "error" || frame.Type == "closed" {
		return result, fmt.Errorf("destination Agent: %s: %w", firstNonEmpty(frame.Error, frame.Type), ErrRelayInterrupted)
	}
	if json.Unmarshal(frame.Payload, &result) == nil && result.Error != "" {
		return result, fmt.Errorf("destination Agent: %s: %w", result.Error, ErrRelayInterrupted)
	}
	return result, nil
}

func bytesJSON(value []byte) json.RawMessage { raw, _ := json.Marshal(value); return raw }

func protocolPayload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

// DiscardUpload asks the destination to drop the hidden file of the upload
// the user cancelled (B4-08). An interruption keeps it for resuming; a
// cancel should not leave megabytes behind for a week. Replies still in
// flight for earlier chunks are read past until the cancel is answered.
func DiscardUpload(ctx context.Context, destination *Channel) error {
	if destination == nil {
		return ErrRelayInterrupted
	}
	if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Payload: protocolPayload(protocol.FileRequest{Action: "upload.cancel"})}); err != nil {
		return err
	}
	for range 64 {
		frame, err := destination.Receive(ctx)
		if err != nil {
			return err
		}
		if frame.Type == "error" || frame.Type == "closed" {
			return fmt.Errorf("destination Agent: %s: %w", firstNonEmpty(frame.Error, frame.Type), ErrRelayInterrupted)
		}
		var reply struct {
			Action string `json:"action"`
			Error  string `json:"error"`
		}
		if json.Unmarshal(frame.Payload, &reply) == nil && (reply.Action == "upload.cancel" || reply.Error == "upload session unavailable" || reply.Error == "upload cancel failed") {
			if reply.Error != "" {
				return fmt.Errorf("destination Agent: %s", reply.Error)
			}
			return nil
		}
	}
	return ErrRelayInterrupted
}
