package price

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// Service reads the prices, and saves the prices of manual entry, the
// estimated prices, and the prices from the price sources.
type Service struct {
	store *Store
}

// NewService returns a service that reads from store.
func NewService(store *Store) *Service {
	return &Service{store: store}
}

// Assets returns every asset definition except the price method fixed, in
// the order of registration.
func (s *Service) Assets(ctx context.Context) ([]Asset, error) {
	return s.store.Assets(ctx)
}

// NewestPrices returns, with one query, each asset definition that has a
// saved price on or before the day of on in Japan time, except the price
// method fixed, with the date of its newest such price, in the order of
// registration. A time at midnight in UTC is its own day. The date is the
// date of the price that PricesInYen uses on that day. An estimated price is
// a saved price. Each asset also names the assets with the price method
// estimate whose base asset it is.
func (s *Service) NewestPrices(ctx context.Context, on time.Time) ([]NewestPrice, error) {
	assets, err := s.store.NewestPrices(ctx, japantime.Day(on))
	if err != nil {
		return nil, err
	}
	return newestPrices(assets), nil
}

// Coefficients returns, with one query, each asset definition with the price
// method estimate, with the date of the last change of its coefficient, in
// the order of registration.
func (s *Service) Coefficients(ctx context.Context) ([]Coefficient, error) {
	return s.store.Coefficients(ctx)
}

// Asset returns the asset definition with id. It returns ErrNotFound when no
// asset definition has the id, or when the asset has the price method fixed.
func (s *Service) Asset(ctx context.Context, id int64) (Asset, error) {
	return s.store.Asset(ctx, id)
}

// AssetPrices returns the asset definition with id and every price of it,
// the newest date first. It returns ErrNotFound when no asset definition has
// the id, or when the asset has the price method fixed.
func (s *Service) AssetPrices(ctx context.Context, id int64) (AssetPrices, error) {
	a, err := s.store.Asset(ctx, id)
	if err != nil {
		return AssetPrices{}, err
	}
	prices, err := s.store.Prices(ctx, id)
	if err != nil {
		return AssetPrices{}, err
	}
	return AssetPrices{Asset: a, Prices: prices}, nil
}

// PriceInYen returns the price in yen of one unit of the asset definition
// with id on the day of on in Japan time, and whether one exists. A time at
// midnight in UTC is its own day. The price is the newest price on or
// before the day. A price in another currency is multiplied by the newest
// rate on or before the day. The result is divided by the price unit size of
// the asset definition, as InYen divides. No price, or no rate for a price in another currency, gives no price in
// yen and no error. It returns ErrNotFound when no asset definition has the
// id.
func (s *Service) PriceInYen(ctx context.Context, id int64, on time.Time) (decimal.Decimal, bool, error) {
	return priceInYen(ctx, s.store, id, japantime.Day(on))
}

// priceInYen is PriceInYen that reads through st.
func priceInYen(ctx context.Context, st *Store, id int64, on time.Time) (decimal.Decimal, bool, error) {
	a, err := st.AssetOn(ctx, id, on)
	if err != nil {
		return decimal.Decimal{}, false, err
	}
	p, ok, err := a.yenPrice(func(currency string) (decimal.NullDecimal, error) {
		return st.RateOn(ctx, currency, on)
	})
	return p.Value, ok, err
}

// PricesInYen returns the price in yen of one unit of every asset definition
// on the day of on in Japan time, by the id of the asset definition. A time
// at midnight in UTC is its own day. Each price follows the rules of
// PriceInYen, and holds the date of the saved price that it uses and whether
// that saved price is estimated. An asset with the price method fixed
// has a price without a date. An asset without a price in yen has no entry,
// and gives no error. It reads the database with two queries, whatever the
// number of assets: the assets with their newest prices, and the newest rate
// of each currency.
func (s *Service) PricesInYen(ctx context.Context, on time.Time) (map[int64]YenPrice, error) {
	on = japantime.Day(on)
	assets, err := s.store.AssetsOn(ctx, on)
	if err != nil {
		return nil, err
	}
	rates, err := s.store.RatesOn(ctx, on)
	if err != nil {
		return nil, err
	}
	rateOn := func(currency string) (decimal.NullDecimal, error) {
		r, ok := rates[currency]
		if !ok {
			return decimal.NullDecimal{}, nil
		}
		return decimal.NewNullDecimal(r), nil
	}
	prices := make(map[int64]YenPrice, len(assets))
	for _, a := range assets {
		p, ok, err := a.yenPrice(rateOn)
		if err != nil {
			return nil, err
		}
		if ok {
			prices[a.ID] = p
		}
	}
	return prices, nil
}

// PricesInYenBetween returns the prices in yen of every day from the day of
// from to the day of to in Japan time, the oldest day first. A time at
// midnight in UTC is its own day. The prices of each day are those of
// PricesInYen on that day. It returns no day when to is before from. It reads
// the database with two queries, whatever the number of days and of assets:
// the assets with the prices that the days need, and the rates that the days
// need. The result holds a map for every day of the period in memory, so the
// caller bounds the length of the period.
func (s *Service) PricesInYenBetween(ctx context.Context, from, to time.Time) ([]DayPrices, error) {
	from, to = japantime.Day(from), japantime.Day(to)
	if to.Before(from) {
		return nil, nil
	}
	assets, err := s.store.AssetsBetween(ctx, from, to)
	if err != nil {
		return nil, err
	}
	rates, err := s.store.RatesBetween(ctx, from, to)
	if err != nil {
		return nil, err
	}
	var days []DayPrices
	for on := from; !on.After(to); on = on.AddDate(0, 0, 1) {
		rateOn := func(currency string) (decimal.NullDecimal, error) {
			r := rates[currency]
			i := newestOn(r, on, func(d Dated) time.Time { return d.On })
			if i < 0 {
				return decimal.NullDecimal{}, nil
			}
			return decimal.NewNullDecimal(r[i].Value), nil
		}
		prices := make(map[int64]YenPrice, len(assets))
		for _, a := range assets {
			p, ok, err := a.on(on).yenPrice(rateOn)
			if err != nil {
				return nil, err
			}
			if ok {
				prices[a.asset.ID] = p
			}
		}
		days = append(days, DayPrices{On: on, Prices: prices})
	}
	return days, nil
}

// SaveEstimates saves the estimated price of today in Japan time of each
// asset definition with the price method estimate. The price is the price in
// yen of one unit of the base asset on today times the coefficient, in yen, with the
// record method automatic and the base asset and the coefficient of the
// definition. An asset whose base asset has no price in yen on today gets no
// price. A manual price of today stays, and an automatic one gets the new
// value. It saves every price in one transaction, and saves nothing when ctx
// ends before the commit.
func (s *Service) SaveEstimates(ctx context.Context) error {
	on := japantime.Today()
	return s.store.InTx(ctx, func(st *Store) error {
		estimates, err := st.LockEstimates(ctx)
		if err != nil {
			return err
		}
		for _, e := range estimates {
			baseYen, ok, err := priceInYen(ctx, st, e.BaseID, on)
			if err != nil {
				return err
			}
			if !ok {
				slog.Info("no estimated price: the base asset has no price in yen",
					"asset_definition_id", e.AssetID, "base_id", e.BaseID, "date", on.Format(time.DateOnly))
				continue
			}
			if _, err := st.Save(ctx, e.Price(on, baseYen)); err != nil {
				return err
			}
		}
		// A context that ended after the last statement still stops the
		// commit, so that a stopped run saves nothing.
		return ctx.Err()
	})
}

// RetrievePrices saves the latest price of each asset definition with the
// price method source, from the source in sources that its price_source
// names, and the latest rate in yen of each price currency other than JPY of
// the asset definitions, from rates. It works in three steps:
//
//  1. It reads the asset definitions and their currencies.
//  2. It calls the source once for each asset definition, and then
//     rates.Source once for each currency, without the database. A source
//     that asks to wait for 60 seconds or less gets one more call after the
//     wait.
//  3. It saves every price and every rate in one transaction.
//
// A price has the date and the value of the source, the price currency of
// the definition, the record method automatic, and the name of the source. A
// rate has the date and the value of the source, the currency JPY, the
// record method automatic, and rates.Name. A manual price or rate of the
// same date stays, and an automatic one gets the new value. An asset fails
// when its source returns an error, when sources has no source with its
// name, when the value is 0 or less, or when the date is zero or after today
// in Japan time. A rate fails in the same ways, and when rates has no source
// or no name.
// A request to wait longer than 60 seconds, and a second request to wait, are
// errors of the source. A failed asset or rate gets no price, and the others
// go on. An error of the database, also in the save of one price, stops the
// run and saves nothing. The transaction locks the asset definitions, and
// skips an asset whose source, code, or currency changed during the calls,
// and a rate of a currency that no asset definition has any more.
// After the save, it returns one error that names each failed asset by its
// source and code, and each failed rate by its currency, with the reason.
// The method FailureReasonExternal of the error gives the same names with
// the kind of each error only, without the reason. It
// saves nothing and returns the error of ctx when ctx ends before the commit.
func (s *Service) RetrievePrices(ctx context.Context, sources map[string]Source, rates Rates) error {
	assets, err := s.store.SourcedAssets(ctx)
	if err != nil {
		return err
	}
	currencies, err := s.store.RateCurrencies(ctx)
	if err != nil {
		return err
	}
	on := japantime.Today()
	prices, called, failures, err := callSources(ctx, sources, assets, on)
	if err != nil {
		return err
	}
	newRates, rateFailures, err := callRates(ctx, rates, currencies, on)
	if err != nil {
		return err
	}
	err = s.store.InTx(ctx, func(st *Store) error {
		locked, err := st.LockSourcedAssets(ctx)
		if err != nil {
			return err
		}
		current := make(map[int64]sourced, len(locked))
		for _, a := range locked {
			current[a.AssetID] = a
		}
		for _, p := range prices {
			if current[p.AssetID] != called[p.AssetID] {
				slog.Info("no retrieved price: the asset definition changed during the retrieval",
					"asset_definition_id", p.AssetID)
				continue
			}
			if _, err := st.Save(ctx, p); err != nil {
				return err
			}
		}
		inUse, err := st.LockRateCurrencies(ctx)
		if err != nil {
			return err
		}
		for _, r := range newRates {
			if !slices.Contains(inUse, r.Currency) {
				slog.Info("no retrieved rate: no asset definition has the currency any more",
					"currency", r.Currency)
				continue
			}
			if _, err := st.SaveRate(ctx, r); err != nil {
				return err
			}
		}
		// A context that ended after the last statement still stops the
		// commit, so that a stopped run saves nothing.
		return ctx.Err()
	})
	if err != nil {
		return err
	}
	var errs []error
	if len(failures) > 0 {
		errs = append(errs, fmt.Errorf("retrieve the prices: %d of %d assets failed:\n%w",
			len(failures), len(assets), joinFailures(failures)))
	}
	if len(rateFailures) > 0 {
		errs = append(errs, fmt.Errorf("retrieve the rates: %d of %d currencies failed:\n%w",
			len(rateFailures), len(currencies), joinFailures(rateFailures)))
	}
	if len(errs) == 0 {
		return nil
	}
	return &retrievalError{err: errors.Join(errs...), failures: append(failures, rateFailures...)}
}

// joinFailures joins failures into one error, one failure on each line.
func joinFailures(failures []retrievalFailure) error {
	errs := make([]error, len(failures))
	for i, f := range failures {
		errs[i] = f
	}
	return errors.Join(errs...)
}

// callSources is the second step of RetrievePrices: it calls the source of
// each asset in assets, without the database. It returns the price of each
// asset that did not fail, the asset definition of each such price by its id,
// and one failure for each failed asset. It returns the error of ctx when ctx
// ends during the calls. today is the day in Japan time, at midnight in UTC.
func callSources(ctx context.Context, sources map[string]Source, assets []sourced, today time.Time) ([]NewPrice, map[int64]sourced, []retrievalFailure, error) {
	var (
		prices   []NewPrice
		failures []retrievalFailure
	)
	called := make(map[int64]sourced, len(assets))
	for _, a := range assets {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		p, err := retrieve(ctx, sources, a, today)
		if ctx.Err() != nil {
			// A source that stops for the end of ctx is not a failure of
			// the asset.
			return nil, nil, nil, ctx.Err()
		}
		if err != nil {
			slog.Error("no retrieved price", "asset_definition_id", a.AssetID,
				"source", a.Source, "code", a.Code, "error", err)
			failures = append(failures, retrievalFailure{target: a.Source + " " + a.Code, err: err})
			continue
		}
		called[a.AssetID] = a
		prices = append(prices, p)
	}
	return prices, called, failures, nil
}

// callRates is the second part of the second step of RetrievePrices: it
// calls rates.Source once for each currency in currencies, without the
// database. It returns the rate of each currency that did not fail, and one
// failure for each failed currency. It returns the error of ctx when ctx ends
// during the calls. today is the day in Japan time, at midnight in UTC.
func callRates(ctx context.Context, rates Rates, currencies []string, today time.Time) ([]NewRate, []retrievalFailure, error) {
	var (
		saved    []NewRate
		failures []retrievalFailure
	)
	for _, c := range currencies {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		r, err := retrieveRate(ctx, rates, c, today)
		if ctx.Err() != nil {
			// A source that stops for the end of ctx is not a failure of
			// the rate.
			return nil, nil, ctx.Err()
		}
		if err != nil {
			slog.Error("no retrieved rate", "currency", c, "source", rates.Name, "error", err)
			failures = append(failures, retrievalFailure{target: "rate " + c, externalTarget: rateTarget(rates.Name, c), err: err})
			continue
		}
		saved = append(saved, r)
	}
	return saved, failures, nil
}

// rateTarget names the rate of currency in the text that may leave the home
// server: by the name of the source, "rate", and the currency, the code of
// the rate. Without a name of the source, it leaves the name out.
func rateTarget(source, currency string) string {
	if source == "" {
		return "rate " + currency
	}
	return source + " rate " + currency
}

// retrieve calls the source of a and returns the price of a, with the wait
// of callWithWait. today is the day in Japan time, at midnight in UTC.
func retrieve(ctx context.Context, sources map[string]Source, a sourced, today time.Time) (NewPrice, error) {
	src, ok := sources[a.Source]
	if !ok {
		return NewPrice{}, withKind(kindNoSource, errors.New("no source with this name"))
	}
	value, on, err := callWithWait(ctx, func() (decimal.Decimal, time.Time, error) {
		return src.Latest(ctx, a.Code, a.Currency)
	})
	if err != nil {
		return NewPrice{}, err
	}
	return a.Price(value, on, today)
}

// retrieveRate calls rates.Source and returns the rate of currency, with the
// wait of callWithWait. today is the day in Japan time, at midnight in UTC.
func retrieveRate(ctx context.Context, rates Rates, currency string, today time.Time) (NewRate, error) {
	if rates.Source == nil {
		return NewRate{}, withKind(kindNoRateSource, errors.New("no source of rates"))
	}
	if rates.Name == "" {
		return NewRate{}, withKind(kindNoSourceName, errors.New("the source of rates has no name"))
	}
	value, on, err := callWithWait(ctx, func() (decimal.Decimal, time.Time, error) {
		return rates.Source.RateInYen(ctx, currency)
	})
	if err != nil {
		return NewRate{}, err
	}
	return rate(currency, rates.Name, value, on, today)
}

// callWithWait runs call, one call of a source. When the source asks to wait
// for maxWait or less, it waits that long, at least minWait, and runs call
// once again. A longer wait, and a second request to wait, are errors. It
// returns the error of ctx when ctx ends during the wait.
func callWithWait(ctx context.Context, call func() (decimal.Decimal, time.Time, error)) (decimal.Decimal, time.Time, error) {
	value, on, err := call()
	var w waitRequest
	if errors.As(err, &w) {
		// A wait of 0 or less, such as a time in the past, still gets the
		// shortest wait.
		wait := max(w.RetryAfter(), minWait)
		if wait > maxWait {
			return decimal.Decimal{}, time.Time{}, withKind(kindLongWait,
				fmt.Errorf("the source asked to wait %s, longer than the limit of %s: %w", wait, maxWait, err))
		}
		if err := sleep(ctx, wait); err != nil {
			return decimal.Decimal{}, time.Time{}, err
		}
		value, on, err = call()
		if errors.As(err, &w) {
			return decimal.Decimal{}, time.Time{}, withKind(kindSecondWait,
				fmt.Errorf("the source asked to wait again after a wait of %s: %w", wait, err))
		}
	}
	return value, on, err
}

// sleep waits for d, and returns the error of ctx when ctx ends first.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// errRefused means that a field of the form is wrong.
var errRefused = errors.New("price: wrong fields")

// SaveManual saves the price of manual entry that in describes for the asset
// definition with id, in the currency of the asset. A price on the same date
// gets the new value and time of saving, whatever its record method. When a
// field is wrong, it saves nothing and returns the wrong fields. It returns
// ErrNotFound when no asset definition has the id, or when the asset has the
// price method fixed, also with wrong fields. today is the day in Japan
// time, at midnight in UTC, and the latest date that it takes. It returns the
// asset and the id of the saved price.
func (s *Service) SaveManual(ctx context.Context, id int64, in PriceInput, today time.Time) (AssetPrice, FieldErrors, error) {
	var (
		ap        AssetPrice
		fieldErrs FieldErrors
	)
	err := s.store.InTx(ctx, func(st *Store) error {
		// The lock keeps the price method and the currency of the asset
		// until the end of the transaction.
		a, err := st.LockAsset(ctx, id)
		if err != nil {
			return err
		}
		p, errs := in.Price(a, today)
		if errs != nil {
			fieldErrs = errs
			return errRefused
		}
		if _, err = st.Save(ctx, p); err != nil {
			return err
		}
		ap.Asset = a
		// Only an estimated asset needs the id, for the page of the new
		// coefficient.
		if a.PriceMethod == PriceEstimate {
			ap.Price.ID, err = st.PriceID(ctx, id, p.PricedOn)
		}
		return err
	})
	switch {
	case errors.Is(err, errRefused):
		return AssetPrice{}, fieldErrs, nil
	case errors.Is(err, errConflict):
		// A deadlock or a serialization failure is temporary.
		slog.Warn("price stopped by another transaction", "error", err)
		return AssetPrice{}, FieldErrors{FieldForm: "ほかの保存と重なったので、保存できませんでした。もう一度保存してください。"}, nil
	case errors.Is(err, errConstraint):
		slog.Warn("price refused by PostgreSQL", "error", err)
		return AssetPrice{}, FieldErrors{FieldValue: "この値は保存できませんでした。値を確かめて、もう一度入力してください。"}, nil
	case err != nil:
		return AssetPrice{}, nil, err
	}
	return ap, nil, nil
}

// Price returns the price of an asset with id, with its asset definition. It
// returns ErrNotFound when no price of an asset has the id.
func (s *Service) Price(ctx context.Context, id int64) (AssetPrice, error) {
	return s.store.GetPrice(ctx, id)
}

// EditPrice saves value over the price of manual entry with id, with a new
// time of saving. The asset, the date, and the currency stay. It returns the
// price as it was before the save. When the value is wrong, it saves nothing
// and returns the wrong field. It returns ErrNotFound when no price of an
// asset has the id, and ErrNotEditable when the price has the record method
// automatic or import, also with a wrong value.
func (s *Service) EditPrice(ctx context.Context, id int64, value string) (AssetPrice, FieldErrors, error) {
	var (
		ap        AssetPrice
		fieldErrs FieldErrors
	)
	err := s.store.InTx(ctx, func(st *Store) error {
		var err error
		if ap, err = st.LockPrice(ctx, id); err != nil {
			return err
		}
		if !ap.Price.Editable() {
			return ErrNotEditable
		}
		v, msg := parseValue(value)
		if msg != "" {
			fieldErrs = FieldErrors{FieldValue: msg}
			return errRefused
		}
		return st.UpdateValue(ctx, id, v)
	})
	switch {
	case errors.Is(err, errRefused):
		return ap, fieldErrs, nil
	case errors.Is(err, errConflict):
		slog.Warn("price stopped by another transaction", "error", err)
		return ap, FieldErrors{FieldForm: "ほかの保存と重なったので、保存できませんでした。もう一度保存してください。"}, nil
	case errors.Is(err, errConstraint):
		slog.Warn("price refused by PostgreSQL", "error", err)
		return ap, FieldErrors{FieldValue: "この値は保存できませんでした。値を確かめて、もう一度入力してください。"}, nil
	}
	return ap, nil, err
}

// DeletePrice removes the price of manual entry with id, and returns it as it
// was. It returns ErrNotFound when no price of an asset has the id, and
// ErrNotEditable when the price has the record method automatic or import.
func (s *Service) DeletePrice(ctx context.Context, id int64) (AssetPrice, error) {
	var ap AssetPrice
	err := s.store.InTx(ctx, func(st *Store) error {
		var err error
		if ap, err = st.LockPrice(ctx, id); err != nil {
			return err
		}
		if !ap.Price.Editable() {
			return ErrNotEditable
		}
		return st.DeletePrice(ctx, id)
	})
	return ap, err
}

// Proposal returns the new coefficient for the asset of the price of manual
// entry with id, from that price and the price in yen of one unit of the
// base asset. It changes nothing. A proposal without such a price in yen, or with a new
// coefficient that the apply refuses, has OK false. It
// returns ErrNotFound when no price of manual entry of an asset with the
// price method estimate has the id.
func (s *Service) Proposal(ctx context.Context, id int64) (Proposal, error) {
	e, err := s.store.Estimate(ctx, id)
	if err != nil {
		return Proposal{}, err
	}
	p := Proposal{Estimate: e}
	if e.BaseMethod == PriceFixed {
		p.BasePrice = &Dated{Quote: Quote{Value: decimal.NewFromInt(1), Currency: e.BaseCurrency}}
	} else if p.BasePrice, err = s.store.NewestPrice(ctx, e.BaseID, basePriceDay(e.BaseCurrency, e.Price.PricedOn)); err != nil {
		return Proposal{}, err
	}
	if p.BasePrice == nil {
		return p, nil
	}
	var rate decimal.NullDecimal
	if p.BasePrice.Currency != yen {
		if p.Rate, err = s.store.NewestRate(ctx, p.BasePrice.Currency, e.Price.PricedOn); err != nil {
			return Proposal{}, err
		}
		if p.Rate != nil {
			rate = decimal.NewNullDecimal(p.Rate.Value)
		}
	}
	var inYen bool
	if p.BaseYen, inYen = InYen(p.BasePrice.Quote, rate, e.BaseUnitSize); !inYen {
		return p, nil
	}
	p.New = NewCoefficient(e.Price.Value, p.BaseYen)
	// The apply refuses a coefficient that rounds to 0 or is too long.
	p.OutOfRange = !p.New.IsPositive() || utf8.RuneCountInString(p.New.String()) > MaxValueLength
	p.OK = !p.OutOfRange
	return p, nil
}

// ApplyCoefficient saves value as the coefficient of the asset of the price
// of manual entry with id, with today as the date of the change, in one
// transaction. No saved price changes. When value is wrong, it saves nothing
// and returns the wrong field. It returns ErrNotFound when no price of manual
// entry of an asset with the price method estimate has the id, also with a
// wrong value. today is the day in Japan time, at midnight in UTC.
func (s *Service) ApplyCoefficient(ctx context.Context, id int64, value string, today time.Time) (Estimate, FieldErrors, error) {
	var (
		e         Estimate
		fieldErrs FieldErrors
	)
	err := s.store.InTx(ctx, func(st *Store) error {
		var err error
		if e, err = st.LockEstimate(ctx, id); err != nil {
			return err
		}
		c, msg := parseCoefficient(value)
		if msg != "" {
			fieldErrs = FieldErrors{FieldCoefficient: msg}
			return errRefused
		}
		return st.UpdateCoefficient(ctx, e.Asset.ID, c, today)
	})
	switch {
	case errors.Is(err, errRefused):
		return e, fieldErrs, nil
	case errors.Is(err, errConflict):
		slog.Warn("coefficient stopped by another transaction", "error", err)
		return e, FieldErrors{FieldForm: "ほかの保存と重なったので、保存できませんでした。もう一度適用してください。"}, nil
	case errors.Is(err, errConstraint):
		slog.Warn("coefficient refused by PostgreSQL", "error", err)
		return e, FieldErrors{FieldCoefficient: wrongCoefficient}, nil
	}
	return e, nil, err
}
