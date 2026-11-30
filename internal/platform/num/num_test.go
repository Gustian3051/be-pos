package num

import (
	"encoding/json"
	"testing"
)

func TestParseQtyRejects(t *testing.T) {
	for _, s := range []string{"1e3", "1,5", "1.0000001", "-1", "", ".5", "1.", " 1", "+1", "123456789012345"} {
		if _, err := ParseQty(s); err == nil {
			t.Errorf("ParseQty(%q) diterima", s)
		}
	}
}

func TestParseQtyCanonical(t *testing.T) {
	for in, want := range map[string]string{"0": "0", "0.250000": "0.25", "10.0": "10", "007": "7"} {
		q, err := ParseQty(in)
		if err != nil || q.String() != want {
			t.Errorf("ParseQty(%q) = %v, %v; mau %q", in, q.String(), err, want)
		}
	}
}

func TestParseMoney(t *testing.T) {
	for _, s := range []string{"1.0", "9223372036854775808", "-1", "", "1e3"} {
		if _, err := ParseMoney(s); err == nil {
			t.Errorf("ParseMoney(%q) diterima", s)
		}
	}
	m, err := ParseMoney("207000")
	if err != nil || m != 207000 {
		t.Fatalf("got %v %v", m, err)
	}
}

func TestLineTotalRoundsHalfUp(t *testing.T) {
	for _, tc := range []struct {
		qty   string
		price Money
		want  Money
	}{{"0.25", 15000, 3750}, {"0.5", 3, 2}, {"0.5", 1, 1}, {"0.4", 1, 0}} {
		q, err := ParseQty(tc.qty)
		if err != nil {
			t.Fatal(err)
		}
		got, err := LineTotal(q, tc.price)
		if err != nil || got != tc.want {
			t.Errorf("LineTotal(%s,%d) = %d, %v; mau %d", tc.qty, tc.price, got, err, tc.want)
		}
	}
}

func TestOverflow(t *testing.T) {
	q, _ := ParseQty("99999999999999")
	if _, err := LineTotal(q, 9_000_000_000_000_000); err == nil {
		t.Error("LineTotal overflow diterima")
	}
	if _, err := AddMoney(Money(1<<62), Money(1<<62)); err == nil {
		t.Error("AddMoney overflow diterima")
	}
}

func TestJSONIsStringOnly(t *testing.T) {
	var v struct {
		M Money `json:"m"`
		Q Qty   `json:"q"`
	}
	if err := json.Unmarshal([]byte(`{"m":"750000","q":"0.25"}`), &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v)
	if err != nil || string(out) != `{"m":"750000","q":"0.25"}` {
		t.Fatalf("marshal = %s, %v", out, err)
	}
	for _, body := range []string{`{"m":750000}`, `{"q":0.25}`, `{"m":null}`} {
		if err := json.Unmarshal([]byte(body), &v); err == nil && body != `{"m":null}` {
			t.Errorf("%s diterima", body)
		}
	}
}

func TestSQLRoundTrip(t *testing.T) {
	var q Qty
	if err := q.Scan("500.000000"); err != nil || q.String() != "500" {
		t.Fatalf("scan qty = %s, %v", q.String(), err)
	}
	v, err := q.Value()
	if err != nil || v != "500" {
		t.Fatalf("value = %v, %v", v, err)
	}
}
