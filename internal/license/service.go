package license

import (
	"context"
	"errors"
	"time"
)

type Store interface {
	Get(context.Context) (License, error)
	Save(context.Context, License) error
	Delete(context.Context) error
}
type Service struct {
	Store Store
	Now   func() time.Time
}

func NewService(store Store) *Service { return &Service{Store: store, Now: time.Now} }
func (s *Service) Get(ctx context.Context) (License, error) {
	if s == nil || s.Store == nil {
		return License{}, errors.New("license unavailable")
	}
	return s.Store.Get(ctx)
}
func (s *Service) Save(ctx context.Context, item License) error {
	if s == nil || s.Store == nil {
		return errors.New("license unavailable")
	}
	if item.Edition == "" {
		item.Edition = "community"
	}
	if err := item.Validate(s.now(), 0, 0); err != nil {
		return err
	}
	if item.IssuedAt.IsZero() {
		item.IssuedAt = s.now()
	}
	return s.Store.Save(ctx, item)
}

// Delete clears the current license. It is intentionally exposed only to the
// authenticated admin API and is used for revoking an expired/test license;
// feature checks continue to fail closed when no license exists.
func (s *Service) Delete(ctx context.Context) error {
	if s == nil || s.Store == nil {
		return errors.New("license unavailable")
	}
	return s.Store.Delete(ctx)
}

func (s *Service) Require(ctx context.Context, feature string) error {
	item, err := s.Get(ctx)
	if err != nil {
		return err
	}
	if err := item.Validate(s.now(), 0, 0); err != nil {
		return err
	}
	if !item.Allows(feature) {
		return ErrLimit
	}
	return nil
}
func (s *Service) Validate(ctx context.Context, agents, users int) error {
	item, err := s.Get(ctx)
	if err != nil {
		return err
	}
	return item.Validate(s.now(), agents, users)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
