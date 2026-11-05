package build

import (
	"context"
	"errors"
)

// ChangeSpool snapshots change payloads in disposable scratch.
type ChangeSpool struct{}

func NewChangeSpool(scratch string, complete bool) (*ChangeSpool, error) {
	return nil, errors.New("change spool is not implemented")
}
func (s *ChangeSpool) Append(ctx context.Context, change Change) error {
	return errors.New("change spool is not implemented")
}
func (s *ChangeSpool) Seal(ctx context.Context) error {
	return errors.New("change spool is not implemented")
}
func (s *ChangeSpool) Walk(ctx context.Context, visit func(Change) error) error {
	return errors.New("change spool is not implemented")
}
func (s *ChangeSpool) Close() error { return nil }
