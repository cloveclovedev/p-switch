package asset

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/mkuri/p-switch/internal/core/japantime"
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
// has the id, and ErrHasRecords when holding records refer to it.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return s.store.Delete(ctx, id)
}

// HasRecords reports whether holding records refer to the account with id.
func (s *Service) HasRecords(ctx context.Context, id int64) (bool, error) {
	return s.store.HasRecords(ctx, id)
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

// BaseCandidates returns the asset definitions that an estimate of the asset
// definition with id can use: every one that is not an estimate, beside the
// one with id. A new asset definition has the id 0.
func (s *Service) BaseCandidates(ctx context.Context, id int64) ([]AssetDefinition, error) {
	defs, err := s.store.ListAssets(ctx)
	if err != nil {
		return nil, err
	}
	var bases []AssetDefinition
	for _, d := range defs {
		if d.ID != id && d.PriceMethod != PriceEstimate {
			bases = append(bases, d)
		}
	}
	return bases, nil
}

// RegisterAsset saves a new asset definition from in, with only the items of
// its price method. An estimate gets the date of today in Japan time. When a
// field is wrong, it saves nothing and returns the wrong fields.
func (s *Service) RegisterAsset(ctx context.Context, in AssetInput) (FieldErrors, error) {
	return s.saveAsset(ctx, 0, in)
}

// EditAsset saves in over the asset definition with id, with only the items
// of its price method. The id stays, also when the code changes. The date of
// the coefficient becomes today when the coefficient changes or the method
// becomes estimate; otherwise it stays. When a field is wrong, it saves
// nothing and returns the wrong fields. It returns ErrNotFound when no asset
// definition has the id.
func (s *Service) EditAsset(ctx context.Context, id int64, in AssetInput) (FieldErrors, error) {
	return s.saveAsset(ctx, id, in)
}

// errRefused rolls back the transaction of saveAsset for wrong fields.
var errRefused = errors.New("asset: wrong fields")

// saveAsset checks in and saves it in one transaction, as a new asset
// definition when id is 0.
func (s *Service) saveAsset(ctx context.Context, id int64, in AssetInput) (FieldErrors, error) {
	d, fieldErrs := in.Definition()
	err := s.store.InTx(ctx, func(st *Store) error {
		var old AssetDefinition
		if id != 0 {
			// A form for an unknown id answers ErrNotFound, also with wrong fields.
			var err error
			if old, err = st.LockAsset(ctx, id, true); err != nil {
				return err
			}
		}
		if fieldErrs != nil {
			return errRefused
		}
		d.ID = id
		if d.PriceMethod == PriceEstimate {
			var err error
			if fieldErrs, err = checkEstimate(ctx, st, old, d); err != nil {
				return err
			}
			if fieldErrs != nil {
				return errRefused
			}
			d.CoefficientChangedOn = old.CoefficientChangedOn
			if old.PriceMethod != PriceEstimate || !old.Coefficient.Equal(d.Coefficient) {
				d.CoefficientChangedOn = japantime.Today()
			}
		}
		if id == 0 {
			_, err := st.CreateAsset(ctx, d)
			return err
		}
		return st.UpdateAsset(ctx, d)
	})
	if errors.Is(err, errRefused) {
		return fieldErrs, nil
	}
	// The error of the write rolled the transaction back.
	return assetError(err)
}

// checkEstimate checks the rules of an estimate d that need other asset
// definitions. old is the saved asset definition, or zero for a new one. It
// locks the base, so that the base stays as checked until the end of the
// transaction.
func checkEstimate(ctx context.Context, st *Store, old, d AssetDefinition) (FieldErrors, error) {
	if d.BaseID == d.ID {
		return FieldErrors{FieldBase: "推定に使う資産に、その資産自身は選べません。"}, nil
	}
	base, err := st.LockAsset(ctx, d.BaseID, false)
	if errors.Is(err, ErrNotFound) {
		return FieldErrors{FieldBase: "推定に使う資産を一覧から選んでください。"}, nil
	}
	if err != nil {
		return nil, err
	}
	if base.PriceMethod == PriceEstimate {
		return FieldErrors{FieldBase: "価格の取得方法が推定の資産は、推定に使えません。"}, nil
	}
	if old.ID != 0 && old.PriceMethod != PriceEstimate {
		used, err := st.IsBase(ctx, old.ID)
		if err != nil {
			return nil, err
		}
		if used {
			return FieldErrors{FieldPriceMethod: "この資産はほかの資産の推定に使われているので、推定にできません。"}, nil
		}
	}
	return nil, nil
}

// Estimates returns the asset definitions that estimate their price from the
// asset definition with id, in the order of registration.
func (s *Service) Estimates(ctx context.Context, id int64) ([]AssetDefinition, error) {
	return s.store.ListEstimates(ctx, id)
}

// AssetHasRecords reports whether holding records refer to the asset
// definition with id.
func (s *Service) AssetHasRecords(ctx context.Context, id int64) (bool, error) {
	return s.store.AssetHasRecords(ctx, id)
}

// AssetHasPrices reports whether a price is of the asset definition with id
// or was estimated from it.
func (s *Service) AssetHasPrices(ctx context.Context, id int64) (bool, error) {
	return s.store.AssetHasPrices(ctx, id)
}

// DeleteAsset removes the asset definition with id. It returns ErrNotFound
// when no asset definition has the id, ErrIsBase when another asset
// definition estimates its price from it, ErrHasRecords when holding records
// refer to it, and ErrHasPrices when prices refer to it.
func (s *Service) DeleteAsset(ctx context.Context, id int64) error {
	return s.store.DeleteAsset(ctx, id)
}

// assetError turns errCodeTaken, errCodeNotNormal, errConstraint, and
// errConflict into the errors of the form. It logs the error of PostgreSQL
// behind errConstraint and errConflict, which the form message hides.
func assetError(err error) (FieldErrors, error) {
	switch {
	case errors.Is(err, errCodeTaken):
		return FieldErrors{FieldCode: "このコードは、ほかの資産の定義が使っています。"}, nil
	case errors.Is(err, errCodeNotNormal):
		// PostgreSQL turns a character to upper case that the trim keeps.
		return FieldErrors{FieldCode: "コードに使えない文字があります。"}, nil
	case errors.Is(err, errConstraint), errors.Is(err, errConflict):
		// Another write changed a related asset definition after the checks.
		slog.Warn("asset definition refused by PostgreSQL", "error", err)
		return FieldErrors{FieldForm: "資産の定義の条件を満たさないので、保存できませんでした。一覧を開き直してから、もう一度入力してください。"}, nil
	}
	return nil, err
}

// ManualAccounts returns the accounts that are in use and whose update method
// is manual entry, in the order of registration.
func (s *Service) ManualAccounts(ctx context.Context) ([]Account, error) {
	return s.store.ListManual(ctx)
}

// ManualAccount returns the account with id. It returns ErrNotFound when no
// account has the id, and when the account is not in use or has automatic
// retrieval.
func (s *Service) ManualAccount(ctx context.Context, id int64) (Account, error) {
	a, err := s.store.Get(ctx, id)
	if err != nil {
		return Account{}, err
	}
	if err := manualEntry(a); err != nil {
		return Account{}, err
	}
	return a, nil
}

// manualEntry returns ErrNotFound when the account a is not in use or has
// automatic retrieval.
func manualEntry(a Account) error {
	if !a.InUse || a.UpdateMethod != UpdateManual {
		return ErrNotFound
	}
	return nil
}

// Holdings returns the quantity held of each asset of the account with id on
// the day of date. An empty date is today in Japan time. It returns
// ErrNotFound when no account has the id, and when the account is not in use
// or has automatic retrieval. When the date is wrong, it returns only the
// account, today, and the wrong field.
func (s *Service) Holdings(ctx context.Context, id int64, date string) (AccountHoldings, FieldErrors, error) {
	a, err := s.ManualAccount(ctx, id)
	if err != nil {
		return AccountHoldings{}, nil, err
	}
	now := japantime.Today()
	on, msg := parseDate(date, now)
	if msg != "" {
		return AccountHoldings{Account: a, Today: now}, FieldErrors{FieldDate: msg}, nil
	}
	holdings, err := s.store.Holdings(ctx, id, on)
	if err != nil {
		return AccountHoldings{}, nil, err
	}
	return AccountHoldings{Account: a, On: on, Today: now, Holdings: holdings}, nil, nil
}

// HoldingsOn returns the quantity held of each asset of every account on the
// day of on in Japan time, with one query. A time at midnight in UTC is its
// own day. It includes the quantities of 0 and the accounts that are not in
// use. The order is the account id, then the asset definition id.
func (s *Service) HoldingsOn(ctx context.Context, on time.Time) ([]DayHolding, error) {
	return s.store.HoldingsOn(ctx, japantime.Day(on))
}

// NewestRecords returns, with one query, each account that has a holding
// record, with the date of its newest holding record and whether the account
// is in use, in the order of the account id. An account without a holding
// record is not in the list.
func (s *Service) NewestRecords(ctx context.Context) ([]NewestRecord, error) {
	return s.store.NewestRecords(ctx)
}

// HoldingsBetween returns the holdings of every account on each day from the
// day of from to the day of to in Japan time, with one query. The days take
// from and to as HoldingsOn takes its time. The holdings of each day are the
// list that HoldingsOn gives for that day. A from after to gives no day and
// sends no query. The result holds every day of the period in memory, so the
// caller bounds the length of the period.
func (s *Service) HoldingsBetween(ctx context.Context, from, to time.Time) ([]HoldingsOnDay, error) {
	first, last := japantime.Day(from), japantime.Day(to)
	if first.After(last) {
		return nil, nil
	}
	records, err := s.store.HoldingRecordsFor(ctx, first, last)
	if err != nil {
		return nil, err
	}
	return holdingsByDay(first, last, records), nil
}

// OldestHeldOn returns the date of the oldest holding record of every
// account and asset, at midnight in UTC, with one query. It includes the
// quantities of 0 and the accounts that are not in use. It reports false when
// no holding record exists.
func (s *Service) OldestHeldOn(ctx context.Context) (time.Time, bool, error) {
	return s.store.OldestHeldOn(ctx)
}

// SaveHoldings saves the holding records of manual entry of the account with
// id that in describes, and returns their date. It saves the changed
// quantities of the listed assets and the added asset in one transaction. A
// listed quantity is changed when it differs from the quantity that the page
// showed, so a save between the page and the post stays unless the user
// changed the same quantity. A
// holding record of manual entry on the same date for the same asset gets the
// new quantity and time of saving. When a field is wrong, or when a holding
// record on that date has automatic retrieval or import, it saves nothing and
// returns the wrong fields. It returns ErrNotFound when no account has the
// id, and when the account is not in use or has automatic retrieval.
func (s *Service) SaveHoldings(ctx context.Context, id int64, in HoldingsInput) (time.Time, FieldErrors, error) {
	var (
		on        time.Time
		fieldErrs FieldErrors
		// field is the quantity field of the record that PostgreSQL refused.
		field string
	)
	err := s.store.InTx(ctx, func(st *Store) error {
		// The lock keeps the account in use and of manual entry until the
		// end of the transaction.
		a, err := st.LockAccount(ctx, id)
		if err != nil {
			return err
		}
		if err := manualEntry(a); err != nil {
			return err
		}
		assets, err := st.ListAssets(ctx)
		if err != nil {
			return err
		}
		var (
			msg  string
			held []Holding
		)
		if on, msg = parseDate(in.Date, japantime.Today()); msg == "" {
			if held, err = st.Holdings(ctx, id, on); err != nil {
				return err
			}
		}
		records, errs := in.Records(id, on, held, assets)
		if msg != "" {
			if errs == nil {
				errs = FieldErrors{}
			}
			errs[FieldDate] = msg
		}
		if errs != nil {
			fieldErrs = errs
			return errRefused
		}
		for _, r := range records {
			field = FieldQuantity
			if _, listed := in.Shown[r.AssetID]; listed {
				field = QuantityField(r.AssetID)
			}
			if err := st.SaveManual(ctx, r); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case errors.Is(err, errRefused):
		return time.Time{}, fieldErrs, nil
	case errors.Is(err, errNotManual):
		return time.Time{}, FieldErrors{field: "この日付のこの資産には、自動取得かインポートの保有記録があります。手動入力では置き換えられません。"}, nil
	case errors.Is(err, errAssetGone):
		// Another request deleted the asset definition after the read. A
		// listed asset can be gone too, after a delete of its last holding
		// record, so the error goes to the field of the gone asset.
		if field != FieldQuantity {
			return time.Time{}, FieldErrors{field: staleRowMessage}, nil
		}
		return time.Time{}, FieldErrors{FieldAsset: "資産を一覧から選んでください。"}, nil
	case errors.Is(err, errConflict):
		// A deadlock or a serialization failure is temporary.
		slog.Warn("holding records stopped by another transaction", "error", err)
		return time.Time{}, FieldErrors{FieldForm: "ほかの保存と重なったので、保存できませんでした。もう一度保存してください。"}, nil
	case errors.Is(err, errConstraint):
		slog.Warn("holding record refused by PostgreSQL", "error", err)
		return time.Time{}, FieldErrors{field: "この数量は保存できませんでした。数量を確かめて、もう一度入力してください。"}, nil
	case err != nil:
		return time.Time{}, nil, err
	}
	return on, nil, nil
}

// Records returns the account with id and every holding record of it, the
// newest date first. It also serves an account that is not in use. It returns
// ErrNotFound when no account has the id.
func (s *Service) Records(ctx context.Context, id int64) (AccountRecords, error) {
	a, err := s.store.Get(ctx, id)
	if err != nil {
		return AccountRecords{}, err
	}
	records, err := s.store.Records(ctx, id)
	if err != nil {
		return AccountRecords{}, err
	}
	return AccountRecords{Account: a, Records: records}, nil
}

// Record returns the holding record with id, or ErrNotFound.
func (s *Service) Record(ctx context.Context, id int64) (StoredRecord, error) {
	return s.store.GetRecord(ctx, id)
}

// EditRecord saves the quantity of in over the holding record of manual entry
// with id, with a new time of saving. The account, the asset, and the date
// stay. It returns the holding record as it was before the save. When the
// quantity is wrong, it saves nothing and returns the wrong field. It returns
// ErrNotFound when no holding record has the id, and ErrNotEditable when the
// holding record has automatic retrieval or import, also with a wrong
// quantity.
func (s *Service) EditRecord(ctx context.Context, id int64, quantity string) (StoredRecord, FieldErrors, error) {
	var (
		r         StoredRecord
		fieldErrs FieldErrors
	)
	err := s.store.InTx(ctx, func(st *Store) error {
		var err error
		if r, err = st.LockRecord(ctx, id); err != nil {
			return err
		}
		if !r.Editable() {
			return ErrNotEditable
		}
		q, msg := parseQuantity(quantity)
		if msg != "" {
			fieldErrs = FieldErrors{FieldQuantity: msg}
			return errRefused
		}
		return st.UpdateQuantity(ctx, id, q)
	})
	switch {
	case errors.Is(err, errRefused):
		return r, fieldErrs, nil
	case errors.Is(err, errConflict):
		slog.Warn("holding record stopped by another transaction", "error", err)
		return r, FieldErrors{FieldForm: "ほかの保存と重なったので、保存できませんでした。もう一度保存してください。"}, nil
	case errors.Is(err, errConstraint):
		slog.Warn("holding record refused by PostgreSQL", "error", err)
		return r, FieldErrors{FieldQuantity: "この数量は保存できませんでした。数量を確かめて、もう一度入力してください。"}, nil
	}
	return r, nil, err
}

// DeleteRecord removes the holding record of manual entry with id, and
// returns it as it was. It returns ErrNotFound when no holding record has the
// id, and ErrNotEditable when the holding record has automatic retrieval or
// import.
func (s *Service) DeleteRecord(ctx context.Context, id int64) (StoredRecord, error) {
	var r StoredRecord
	err := s.store.InTx(ctx, func(st *Store) error {
		var err error
		if r, err = st.LockRecord(ctx, id); err != nil {
			return err
		}
		if !r.Editable() {
			return ErrNotEditable
		}
		return st.DeleteRecord(ctx, id)
	})
	return r, err
}
