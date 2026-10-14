package agenttunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"strings"
	"time"
)

var ErrRelayInterrupted = errors.New("agent transfer relay interrupted")

// Relay forwards only session-bound frames through a bounded receive loop.
// It never buffers a complete file in Panel memory and returns the first
// source/destination failure so callers cannot mark a partial copy successful.
func Relay(ctx context.Context, source, destination *Channel, cancel <-chan struct{}) error {
	if source == nil || destination == nil {
		return ErrRelayInterrupted
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-cancel:
			return ErrRelayInterrupted
		default:
		}
		frame, err := receiveStep(ctx, source)
		if err != nil {
			return fmt.Errorf("waiting for the source Agent: %w", err)
		}
		if frame.Type == "error" || frame.Type == "closed" {
			return fmt.Errorf("source Agent: %s %s: %w", frame.Type, frame.Error, ErrRelayInterrupted)
		}
		if err := destination.Send(protocol.TunnelFrame{Type: frame.Type, SessionID: destination.SessionID(), Purpose: frame.Purpose, Sequence: frame.Sequence, Payload: frame.Payload, Binary: frame.Binary, Error: frame.Error}); err != nil {
			return err
		}
	}
}

// RelayFile copies one source file to one destination Agent without storing
// the file in Panel memory. The source and destination Channels must already
// be authorized for the same transfer task by the caller.
func RelayFile(ctx context.Context, source, destination *Channel, sourcePath, destinationPath string, size int64, checksum string, cancel <-chan struct{}) error {
	return RelayFileResume(ctx, source, destination, sourcePath, destinationPath, size, checksum, 0, cancel)
}

// RelayFileResume resumes a transfer from a verified byte offset. The Panel
// only relays bounded chunks; neither the source nor destination is replaced
// with an arbitrary socket target.
func RelayFileResume(ctx context.Context, source, destination *Channel, sourcePath, destinationPath string, size int64, checksum string, offset int64, cancel <-chan struct{}) error {
	return RelayFileResumeProgress(ctx, source, destination, sourcePath, destinationPath, size, checksum, offset, cancel, nil)
}

// RelayFileResumeProgress reports only bytes durably acknowledged by the
// destination Agent. Callers can persist that offset for an exact resume.
func RelayFileResumeProgress(ctx context.Context, source, destination *Channel, sourcePath, destinationPath string, size int64, checksum string, offset int64, cancel <-chan struct{}, progress func(int64) error) error {
	_, _, err := RelayFileResult(ctx, source, destination, sourcePath, destinationPath, size, checksum, offset, cancel, progress)
	return err
}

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
	if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Payload: protocolPayload(protocol.FileRequest{Action: "upload.begin", Path: destinationPath, Size: size, Offset: offset})}); err != nil {
		return fail(err)
	}
	if err := awaitAck(ctx, destination); err != nil {
		return fail(err)
	}
	if err := source.Send(protocol.TunnelFrame{Type: "data", SessionID: source.SessionID(), Payload: protocolPayload(protocol.FileRequest{Action: "download", Path: sourcePath, Offset: offset, Length: 64 * 1024})}); err != nil {
		return fail(err)
	}
	acknowledged := offset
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
			return fail(fmt.Errorf("source Agent: %s %s: %w", frame.Type, frame.Error, ErrRelayInterrupted))
		}
		if frame.Type != "data" {
			continue
		}
		var chunk protocol.FileRequest
		if json.Unmarshal(frame.Payload, &chunk) != nil {
			return fail(ErrRelayInterrupted)
		}
		if chunk.Action == "download.finalize" {
			if size > 0 && acknowledged != size {
				return fail(ErrRelayInterrupted)
			}
			payload := protocolPayload(protocol.FileRequest{Action: "upload.finalize", Checksum: checksum, Size: size})
			if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Payload: payload}); err != nil {
				return fail(err)
			}
			ackChecksum, err := awaitAckChecksum(ctx, destination)
			if err != nil {
				return fail(err)
			}
			if checksum != "" && ackChecksum != "" && !strings.EqualFold(checksum, ackChecksum) {
				return fail(ErrRelayInterrupted)
			}
			final := ackChecksum
			if final == "" {
				final = checksum
			}
			return acknowledged, final, nil
		}
		if chunk.Action != "download.chunk" {
			return fail(ErrRelayInterrupted)
		}
		var data []byte
		if json.Unmarshal(chunk.Data, &data) != nil || chunk.Offset != acknowledged {
			return fail(ErrRelayInterrupted)
		}
		next := chunk.Offset + int64(len(data))
		if next < acknowledged || (size > 0 && next > size) {
			return fail(ErrRelayInterrupted)
		}
		chunk.Action = "upload.chunk"
		if err := destination.Send(protocol.TunnelFrame{Type: "data", SessionID: destination.SessionID(), Sequence: chunk.Sequence, Payload: protocolPayload(chunk)}); err != nil {
			return fail(err)
		}
		if err := awaitAck(ctx, destination); err != nil {
			return fail(err)
		}
		acknowledged = next
		if progress != nil {
			if err := progress(acknowledged); err != nil {
				return fail(err)
			}
		}
	}
}

func awaitAck(ctx context.Context, destination *Channel) error {
	_, err := awaitAckChecksum(ctx, destination)
	return err
}

// relayStepTimeout bounds every wait on an Agent reply, so a lost frame or a
// silent Agent fails the transfer instead of leaving it "running" forever.
const relayStepTimeout = 60 * time.Second

func receiveStep(ctx context.Context, channel *Channel) (protocol.TunnelFrame, error) {
	stepCtx, cancel := context.WithTimeout(ctx, relayStepTimeout)
	defer cancel()
	return channel.Receive(stepCtx)
}

func awaitAckChecksum(ctx context.Context, destination *Channel) (string, error) {
	frame, err := receiveStep(ctx, destination)
	if err != nil {
		return "", fmt.Errorf("waiting for the destination Agent: %w", err)
	}
	if frame.Type == "error" || frame.Type == "closed" {
		return "", fmt.Errorf("destination Agent: %s %s: %w", frame.Type, frame.Error, ErrRelayInterrupted)
	}
	var result struct {
		Error    string `json:"error"`
		Checksum string `json:"checksum"`
	}
	if json.Unmarshal(frame.Payload, &result) == nil && result.Error != "" {
		return "", ErrRelayInterrupted
	}
	return result.Checksum, nil
}

func protocolPayload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }
