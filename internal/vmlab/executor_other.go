//go:build !linux

package vmlab

import (
	"context"
	"errors"
)

type ExecutorClient struct{ Socket string }

func (ExecutorClient) Call(context.Context, ExecutorRequest) (ExecutorResponse, error) {
	return ExecutorResponse{}, errors.Join(ErrExecutorUnavailable, ErrUnavailable)
}
