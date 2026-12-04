// Package currency is the one list of supported currencies and their amount
// rules. Request validation, wallet creation and the money rules all use it;
// adding a currency means adding it to the proto enum and to minorUnits.
package currency

import (
	"errors"
	"fmt"
	"sort"

	walletV1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
	"github.com/shopspring/decimal"
)

// minorUnits is the number of decimal places allowed per currency (ISO 4217).
var minorUnits = map[walletV1.Currency]int32{
	walletV1.Currency_ntd: 2,
	walletV1.Currency_usd: 2,
	walletV1.Currency_jpy: 0,
	walletV1.Currency_cny: 2,
}

// MaxAmount bounds a single deposit, withdrawal or transfer. Balances are stored
// as decimal(16,4), i.e. below 10^12.
var MaxAmount = decimal.New(1, 11) // 100,000,000,000

// MaxBalance is the largest balance numeric(16,4) holds. Deposits and transfers
// that would go past it are refused before they reach the database.
var MaxBalance = decimal.RequireFromString("999999999999.9999")

var all = func() []walletV1.Currency {
	var cs []walletV1.Currency
	for v := range walletV1.Currency_name {
		c := walletV1.Currency(v)
		if _, ok := minorUnits[c]; !ok {
			panic(fmt.Sprintf("currency %s has no minor units in internal/currency", c))
		}
		cs = append(cs, c)
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i] < cs[j] })
	return cs
}()

// All returns every supported currency.
func All() []walletV1.Currency {
	return append([]walletV1.Currency(nil), all...)
}

// Names returns the names of every supported currency, e.g. "usd".
func Names() []string {
	names := make([]string, len(all))
	for i, c := range all {
		names[i] = c.String()
	}
	return names
}

// Parse returns the currency named name.
func Parse(name string) (walletV1.Currency, bool) {
	v, ok := walletV1.Currency_value[name]
	if !ok {
		return 0, false
	}
	_, ok = minorUnits[walletV1.Currency(v)]
	return walletV1.Currency(v), ok
}

var (
	ErrNotPositive = errors.New("amount must be greater than 0")
	ErrTooLarge    = errors.New("amount is too large")
)

// ParseAmount parses a decimal amount such as "12.34" and checks it is positive,
// not too large and has no more decimal places than the currency allows.
func ParseAmount(c walletV1.Currency, s string) (decimal.Decimal, error) {
	places, ok := minorUnits[c]
	if !ok {
		return decimal.Zero, fmt.Errorf("unsupported currency %d", c)
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, fmt.Errorf("invalid amount %q", s)
	}
	if !d.IsPositive() {
		return decimal.Zero, ErrNotPositive
	}
	if d.GreaterThan(MaxAmount) {
		return decimal.Zero, ErrTooLarge
	}
	if !d.Equal(d.Truncate(places)) {
		return decimal.Zero, fmt.Errorf("%s allows at most %d decimal places", c, places)
	}
	return d, nil
}
