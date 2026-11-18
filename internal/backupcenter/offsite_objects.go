package backupcenter

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/objstore"
)

// Small objects other parts of the panel keep at the offsite targets: the
// daily audit seals and archived log segments (log audit design LA5). They
// go under the target's prefix or folder like backup copies, and S3 targets
// with Object Lock keep them locked the same way.

// target opens one enabled target's store.
func (o *Offsite) target(ctx context.Context, id string) (OffsiteTarget, objstore.Store, error) {
	if err := o.ready(); err != nil {
		return OffsiteTarget{}, nil, err
	}
	target, sealed, err := o.Store.GetTarget(ctx, strings.TrimSpace(id))
	if err != nil {
		return OffsiteTarget{}, nil, err
	}
	secret, err := o.secret(sealed)
	if err != nil {
		return target, nil, err
	}
	store, err := o.storeFor(target, secret)
	return target, store, err
}

// PutObject writes one object to a target.
func (o *Offsite) PutObject(ctx context.Context, targetID, name string, data io.Reader) error {
	target, store, err := o.target(ctx, targetID)
	if err != nil {
		return err
	}
	if !target.Enabled {
		return fmt.Errorf("%w: the offsite target is turned off", ErrInvalid)
	}
	writer, err := store.Create(ctx, name)
	if err != nil {
		return err
	}
	if _, err = io.Copy(writer, data); err != nil {
		_ = objstore.Abort(writer, err)
		return err
	}
	return writer.Close()
}

// GetObject reads one object back from a target.
func (o *Offsite) GetObject(ctx context.Context, targetID, name string) (io.ReadCloser, error) {
	_, store, err := o.target(ctx, targetID)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, name)
}

// EnabledTargets lists the targets that are turned on.
func (o *Offsite) EnabledTargets(ctx context.Context) ([]OffsiteTarget, error) {
	targets, err := o.Targets(ctx)
	if err != nil {
		return nil, err
	}
	out := []OffsiteTarget{}
	for _, target := range targets {
		if target.Enabled {
			out = append(out, target)
		}
	}
	return out, nil
}
