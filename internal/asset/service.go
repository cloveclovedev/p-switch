package asset

import (
	"context"
	"errors"
)

// Service registers, edits, marks, and deletes the accounts, and registers,
// edits, and deletes the asset definitions.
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

// AssetDefinitions returns every asset definition in the order of
// registration.
func (s *Service) AssetDefinitions(ctx context.Context) ([]AssetDefinition, error) {
	return s.store.ListAssets(ctx)
}

// AssetDefinition returns the asset definition with id, or ErrNotFound.
func (s *Service) AssetDefinition(ctx context.Context, id int64) (AssetDefinition, error) {
	return s.store.GetAsset(ctx, id)
}

// RegisterAsset saves a new asset definition from in, with only the items of
// its price method. When a field is wrong, it saves nothing and returns the
// wrong fields.
func (s *Service) RegisterAsset(ctx context.Context, in AssetInput) (FieldErrors, error) {
	d, errs := in.Definition()
	if errs != nil {
		return errs, nil
	}
	_, err := s.store.CreateAsset(ctx, d)
	return codeError(err)
}

// EditAsset saves in over the asset definition with id, with only the items
// of its price method. The id stays, also when the code changes. When a field
// is wrong, it saves nothing and returns the wrong fields. It returns
// ErrNotFound when no asset definition has the id.
func (s *Service) EditAsset(ctx context.Context, id int64, in AssetInput) (FieldErrors, error) {
	d, errs := in.Definition()
	if errs != nil {
		// A form for an unknown id answers ErrNotFound, also with wrong fields.
		if _, err := s.store.GetAsset(ctx, id); err != nil {
			return nil, err
		}
		return errs, nil
	}
	d.ID = id
	return codeError(s.store.UpdateAsset(ctx, d))
}

// DeleteAsset removes the asset definition with id. It returns ErrNotFound
// when no asset definition has the id.
func (s *Service) DeleteAsset(ctx context.Context, id int64) error {
	return s.store.DeleteAsset(ctx, id)
}

// codeError turns errCodeTaken and errCodeNotNormal into the error of the
// field of the code.
func codeError(err error) (FieldErrors, error) {
	switch {
	case errors.Is(err, errCodeTaken):
		return FieldErrors{FieldCode: "このコードは、ほかの資産の定義が使っています。"}, nil
	case errors.Is(err, errCodeNotNormal):
		// PostgreSQL turns a character to upper case that the trim keeps.
		return FieldErrors{FieldCode: "コードに使えない文字があります。"}, nil
	}
	return nil, err
}
