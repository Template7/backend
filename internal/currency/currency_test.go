package currency

import (
	"testing"

	walletV1 "github.com/Template7/protobuf/gen/proto/template7/wallet"
)

func TestParseAmount(t *testing.T) {
	cases := []struct {
		c    walletV1.Currency
		in   string
		want string // "" = error
	}{
		{walletV1.Currency_usd, "100", "100"},
		{walletV1.Currency_usd, "12.34", "12.34"},
		{walletV1.Currency_usd, "12.345", ""},
		{walletV1.Currency_jpy, "500", "500"},
		{walletV1.Currency_jpy, "1.5", ""},
		{walletV1.Currency_usd, "0", ""},
		{walletV1.Currency_usd, "-1", ""},
		{walletV1.Currency_usd, "abc", ""},
		{walletV1.Currency_usd, "100000000000", "100000000000"},
		{walletV1.Currency_usd, "100000000000.01", ""},
	}
	for _, tc := range cases {
		got, err := ParseAmount(tc.c, tc.in)
		if tc.want == "" {
			if err == nil {
				t.Errorf("%s %s: want error, got %s", tc.c, tc.in, got)
			}
			continue
		}
		if err != nil || got.String() != tc.want {
			t.Errorf("%s %s: got %s, %v; want %s", tc.c, tc.in, got, err, tc.want)
		}
	}
}

func TestNamesCoverEnum(t *testing.T) {
	if len(Names()) != len(walletV1.Currency_name) {
		t.Fatalf("names %v don't cover the enum %v", Names(), walletV1.Currency_name)
	}
	for _, n := range Names() {
		if _, ok := Parse(n); !ok {
			t.Errorf("Parse(%q) failed", n)
		}
	}
	if _, ok := Parse("btc"); ok {
		t.Error("unknown currency must not parse")
	}
}
