package bivrotha

import "testing"

func TestMoney(t *testing.T) {
	for _, c := range []struct {
		amount any
		cur    string
		want   Money
	}{
		{12.3, "eur", Money{"12.30", "EUR"}},
		{1500, "JPY", Money{"1500", "JPY"}},
		{"-1.5", "kwd", Money{"-1.5", "KWD"}},
	} {
		if got, err := NewMoney(c.amount, c.cur); err != nil || got != c.want {
			t.Fatalf("%v %s: %v %v", c.amount, c.cur, got, err)
		}
	}
	for _, bad := range []struct {
		amount any
		cur    string
	}{{"ten", "USD"}, {1.0, "dollars"}, {true, "USD"}} {
		if _, err := NewMoney(bad.amount, bad.cur); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}
