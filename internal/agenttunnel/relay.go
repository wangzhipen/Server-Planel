package agenttunnel

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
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
