// Package objstore writes backup copies away from the panel host: an
// S3-compatible bucket or a folder on another machine over SFTP. Both are
// used as plain object stores (create, open, remove by name).
package objstore

import (
	"context"
	"errors"
	"io"
	"strings"
)

// ErrInvalid marks settings that cannot work (bad endpoint, missing fields).
var ErrInvalid = errors.New("invalid storage settings")

// Store is a place backup copies go to.
type Store interface {
	// Create starts writing an object; Close finishes it, and an object whose
	// writer failed is not left behind half-written.
	Create(ctx context.Context, name string) (io.WriteCloser, error)
	Open(ctx context.Context, name string) (io.ReadCloser, error)
	// Remove deletes an object; a missing one is not an error.
	Remove(ctx context.Context, name string) error
	// Check writes and deletes a small object to prove the settings work.
	Check(ctx context.Context) error
}

// Inspector checks object metadata without transferring its contents.
type Inspector interface {
	ObjectSize(context.Context, string) (int64, error)
}

// Abort drops a write started by Create, leaving nothing behind. Writers
// from both stores support it; a plain Close after a failed write would
// otherwise finish a truncated object.
func Abort(writer io.WriteCloser, cause error) error {
	if aborter, ok := writer.(interface{ Abort(error) error }); ok {
		return aborter.Abort(cause)
	}
	return writer.Close()
}

var (
	_ Store = S3{}
	_ Store = SFTP{}
)

func regionOr(region string) string {
	if strings.TrimSpace(region) == "" {
		return "us-east-1"
	}
	return region
}
