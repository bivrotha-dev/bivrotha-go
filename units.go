package bivrotha

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Units is a value in a unit that is not an ISO 4217 currency (EV-54): points, credits, tokens. The
// amount is a decimal string the edge rounds half to even to the decimals the org registered for
// the unit (PUT /events/units, warning money_rounded); an unregistered code is kept and warned
// units:unregistered. A unit is never converted to a currency.
//
//	c.Track(ctx, bivrotha.Event{Name: "purchase", Props: bivrotha.Props{
//		"order_id": "o1", "gmv": bivrotha.MustUnits(12.1234567, "usdc")}})
type Units struct {
	Amount string `json:"amount"`
	Unit   string `json:"unit"`
}

var unitCode = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,11}$`)

// NewUnits builds a Units. amount is a float64, an int or a decimal string; a number is written as
// its shortest decimal string (never exponent form) and a string is kept as written. The unit is
// upper-cased and is 2 to 12 letters, digits or _, starting with a letter.
func NewUnits(amount any, unit string) (Units, error) {
	u := strings.ToUpper(strings.TrimSpace(unit))
	if !unitCode.MatchString(u) {
		return Units{}, fmt.Errorf("units: %q is not a unit code", unit)
	}
	var a string
	switch x := amount.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Units{}, fmt.Errorf("units: %v is not a decimal amount", x)
		}
		a = strconv.FormatFloat(x, 'f', -1, 64)
		if a == "-0" {
			a = "0"
		}
	case int:
		a = strconv.Itoa(x)
	case string:
		a = strings.TrimSpace(x)
	}
	if !moneyDecimal.MatchString(a) {
		return Units{}, fmt.Errorf("units: %v is not a decimal amount", amount)
	}
	return Units{Amount: a, Unit: u}, nil
}

// MustUnits is NewUnits for constant inputs; it panics on an invalid amount or unit.
func MustUnits(amount any, unit string) Units {
	u, err := NewUnits(amount, unit)
	if err != nil {
		panic(err)
	}
	return u
}
