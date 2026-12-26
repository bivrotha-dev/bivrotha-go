package bivrotha

import (
	"encoding/json"
	"os"
	"testing"
)

// EV-54: the shared vectors every SDK's units() must reproduce.
func TestUnitsConformance(t *testing.T) {
	raw, err := os.ReadFile("testdata/conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		UnitsHelper struct {
			Cases []struct {
				Name   string
				Amount any
				Unit   string
				Expect *Units
				Throws bool
			}
		}
	}
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if len(whole.UnitsHelper.Cases) == 0 {
		t.Fatal("no unitsHelper cases in conformance.json")
	}
	for _, c := range whole.UnitsHelper.Cases {
		got, err := NewUnits(c.Amount, c.Unit)
		if c.Throws {
			if err == nil {
				t.Errorf("%s: accepted %v %q", c.Name, c.Amount, c.Unit)
			}
			continue
		}
		if err != nil || c.Expect == nil || got != *c.Expect {
			t.Errorf("%s: got %v %v, want %v", c.Name, got, err, c.Expect)
		}
	}
}

func TestUnitsTakesIntsAndRejectsOtherTypes(t *testing.T) {
	if got, err := NewUnits(7, " pts "); err != nil || got != (Units{"7", "PTS"}) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := NewUnits(12.0, "pts"); err != nil || got.Amount != "12" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []any{true, nil, []int{1}} {
		if _, err := NewUnits(bad, "PTS"); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}
