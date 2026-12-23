package credit

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func TestString(t *testing.T) {
	for a, want := range map[Amount]string{0: "0", 1: "0.1", 10: "1", 25: "2.5", -5: "-0.5", -30: "-3", 123456789: "12345678.9",
		math.MinInt64: "-922337203685477580.8", math.MaxInt64: "922337203685477580.7"} {
		if got := a.String(); got != want {
			t.Errorf("%d: %q, want %q", int64(a), got, want)
		}
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string]Amount{"0": 0, "0.1": 1, ".5": 5, "2.5": 25, "2,5": 25, "3": 30, "3.0": 30, "3.00": 30, " 4 ": 40,
		"-1.5": -15, "+2": 20, "1000000000": Max} {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("%q: %d %v, want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", " ", "2.55", "0.05", "1.", ".", "-", "1e3", "abc", "1.2.3", "2,5,0", "--1", "1000000001", "1 0", "0x10", "1.x"} {
		if got, err := Parse(in); !errors.Is(err, ErrFormat) {
			t.Errorf("%q: %d %v, want an error", in, got, err)
		}
	}
	// every amount survives its own spelling
	for a := Amount(-2000); a <= 2000; a++ {
		if b, err := Parse(a.String()); err != nil || b != a {
			t.Fatalf("%d: %q → %d %v", a, a.String(), b, err)
		}
	}
}

func TestJSON(t *testing.T) {
	type doc struct {
		C Amount  `json:"c"`
		P *Amount `json:"p"`
	}
	b, err := json.Marshal(doc{C: 25, P: new(Amount)})
	if err != nil || string(b) != `{"c":2.5,"p":0}` {
		t.Fatalf("marshal: %s %v", b, err)
	}
	var d doc
	if err := json.Unmarshal([]byte(`{"c":2.5,"p":3}`), &d); err != nil || d.C != 25 || d.P == nil || *d.P != 30 {
		t.Fatalf("unmarshal: %+v %v", d, err)
	}
	if err := json.Unmarshal([]byte(`{"c":3.0,"p":null}`), &d); err != nil || d.C != 30 || d.P != nil {
		t.Fatalf("unmarshal null: %+v %v", d, err)
	}
	for _, in := range []string{`{"c":2.55}`, `{"c":"2.5"}`, `{"c":1e1}`, `{"c":true}`, `{"c":0.05}`} {
		if err := json.Unmarshal([]byte(in), &d); err == nil {
			t.Errorf("%s: accepted", in)
		}
	}
}

func TestWholeAndFloat(t *testing.T) {
	if Whole(3) != 30 || Whole(-2) != -20 || Amount(25).Float() != 2.5 || FromFloat(2.449) != 24 || FromFloat(2.45) != 25 || FromFloat(math.NaN()) != 0 {
		t.Fatal("conversions")
	}
}
