package asset

import (
	"context"
	"errors"
)

// Service registers, edits, marks, and deletes the accounts.
type Service struct {
	store *Store
}

// NewService returns a service that saves to store.
func NewService(store *Store) *Service {
	return &Service{store: store}
}

// Accounts returns every account in the order of registration.
func (s *Service) Accounts(ctx context.Context) ([]Account, error) {
	return s.store.List(ctx)
}

// Account returns the account with id, or ErrNotFound.
func (s *Service) Account(ctx context.Context, id int64) (Account, error) {
	return s.store.Get(ctx, id)
}

// Register saves a new account from in. When a field is wrong, it saves
// nothing and returns the wrong fields.
func (s *Service) Register(ctx context.Context, in AccountInput) (FieldErrors, error) {
	a, errs := in.Account(0)
	if errs != nil {
		return errs, nil
	}
	_, err := s.store.Create(ctx, a)
	return nameTaken(err)
}

// Edit saves in over the account with id. When a field is wrong, it saves
// nothing and returns the wrong fields. It returns ErrNotFound when no account
// has the id.
func (s *Service) Edit(ctx context.Context, id int64, in AccountInput) (FieldErrors, error) {
	a, errs := in.Account(id)
	if errs != nil {
		// A form for an unknown id answers ErrNotFound, also with wrong fields.
		if _, err := s.store.Get(ctx, id); err != nil {
			return nil, err
		}
		return errs, nil
	}
	return nameTaken(s.store.Update(ctx, a))
}

// SetInUse marks the account with id as in use or as not in use. It returns
// ErrNotFound when no account has the id.
func (s *Service) SetInUse(ctx context.Context, id int64, inUse bool) error {
	return s.store.SetInUse(ctx, id, inUse)
}

// Delete removes the account with id. It returns ErrNotFound when no account
// has the id.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// nameTaken turns errNameTaken into the error of the field of the name.
func nameTaken(err error) (FieldErrors, error) {
	if errors.Is(err, errNameTaken) {
		return FieldErrors{FieldName: "この表示用の名前は、ほかの口座が使っています。"}, nil
	}
	return nil, err
}
