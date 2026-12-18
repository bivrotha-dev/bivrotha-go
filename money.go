package bivrotha

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Money is the money type (EV-12) for `revenue` and prices: a decimal string amount and an
// ISO 4217 currency. Negative amounts are refunds.
//
//	c.Track(ctx, bivrotha.Event{Name: "purchase", Props: bivrotha.Props{
//		"order_id": "o1", "revenue": bivrotha.MustMoney(12.3, "eur")}})
type Money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

var (
	moneyDecimal  = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	moneyCurrency = regexp.MustCompile(`^[A-Z]{3}$`)
	zeroDecimal   = " BIF CLP DJF GNF JPY KMF KRW MGA PYG RWF UGX VND VUV XAF XOF XPF "
	threeDecimal  = " BHD JOD KWD OMR TND "
)

// NewMoney builds a Money. amount is a float64, an int or a decimal string; a number is rounded
// to the currency's minor unit.
func NewMoney(amount any, currency string) (Money, error) {
	c := strings.ToUpper(strings.TrimSpace(currency))
	if !moneyCurrency.MatchString(c) {
		return Money{}, fmt.Errorf("money: %q is not an ISO 4217 code", currency)
	}
	digits := 2
	if strings.Contains(zeroDecimal, " "+c+" ") {
		digits = 0
	} else if strings.Contains(threeDecimal, " "+c+" ") {
		digits = 3
	}
	var a string
	switch x := amount.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Money{}, fmt.Errorf("money: %v is not a decimal amount", x)
		}
		a = strconv.FormatFloat(x, 'f', digits, 64)
	case int:
		a = strconv.FormatFloat(float64(x), 'f', digits, 64)
	case string:
		a = strings.TrimSpace(x)
	}
	if !moneyDecimal.MatchString(a) {
		return Money{}, fmt.Errorf("money: %v is not a decimal amount", amount)
	}
	return Money{Amount: a, Currency: c}, nil
}

// MustMoney is NewMoney for constant inputs; it panics on an invalid amount or currency.
func MustMoney(amount any, currency string) Money {
	m, err := NewMoney(amount, currency)
	if err != nil {
		panic(err)
	}
	return m
}
