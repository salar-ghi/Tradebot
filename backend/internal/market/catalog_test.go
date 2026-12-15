package market

import "testing"

func TestResolve(t *testing.T) {
	tests := []struct {
		query      string
		wantOK     bool
		wantPair   string
		wantSource string
	}{
		{query: "solana", wantOK: true, wantPair: "SOLUSDT", wantSource: SourceBinance},
		{query: "SOLUSDT", wantOK: true, wantPair: "SOLUSDT", wantSource: SourceBinance},
		{query: "سولانا", wantOK: true, wantPair: "SOLUSDT", wantSource: SourceBinance},
		{query: "ETH", wantOK: true, wantPair: "ETHUSDT", wantSource: SourceBinance},
		{query: "pepe", wantOK: true, wantPair: "PEPEUSDT", wantSource: SourceBinance},
		{query: "gold", wantOK: true, wantPair: "GC=F", wantSource: SourceYahoo},
		{query: "GC=F", wantOK: true, wantPair: "GC=F", wantSource: SourceYahoo},
		{query: "طلا", wantOK: true, wantPair: "GC=F", wantSource: SourceYahoo},
		{query: "EURUSD=X", wantOK: true, wantPair: "EURUSD=X", wantSource: SourceYahoo},
		{query: "GBPUSD=X", wantOK: true, wantPair: "GBPUSD=X", wantSource: SourceYahoo},
		{query: "USDJPY=X", wantOK: true, wantPair: "USDJPY=X", wantSource: SourceYahoo},
		{query: "ین ژاپن", wantOK: true, wantPair: "USDJPY=X", wantSource: SourceYahoo},
		{query: "SI=F", wantOK: true, wantPair: "SI=F", wantSource: SourceYahoo},
		{query: "CL=F", wantOK: true, wantPair: "CL=F", wantSource: SourceYahoo},
		{query: "AUDUSD=X", wantOK: true, wantPair: "AUDUSD=X", wantSource: SourceYahoo},
		{query: "", wantOK: false},
		{query: "   ", wantOK: false},
		{query: "=X", wantOK: false},
	}

	for _, tc := range tests {
		got, ok := Resolve(tc.query)
		if ok != tc.wantOK {
			t.Fatalf("Resolve(%q) ok=%v, want %v (got=%+v)", tc.query, ok, tc.wantOK, got)
		}
		if !tc.wantOK {
			continue
		}
		if got.ExchangePair != tc.wantPair || got.Source != tc.wantSource {
			t.Fatalf("Resolve(%q) = (%s, %s), want (%s, %s)",
				tc.query, got.ExchangePair, got.Source, tc.wantPair, tc.wantSource)
		}
	}
}

func TestCanonicalTimeframe(t *testing.T) {
	if tf, ok := CanonicalTimeframe("1M"); !ok || tf != "1mo" {
		t.Fatalf("CanonicalTimeframe(1M) = (%q, %v), want (1mo, true)", tf, ok)
	}
	if tf, ok := CanonicalTimeframe("1m"); !ok || tf != "1m" {
		t.Fatalf("CanonicalTimeframe(1m) = (%q, %v), want (1m, true)", tf, ok)
	}
	if tf, ok := CanonicalTimeframe("1mo"); !ok || tf != "1mo" {
		t.Fatalf("CanonicalTimeframe(1mo) = (%q, %v), want (1mo, true)", tf, ok)
	}
	if _, ok := CanonicalTimeframe("2h"); ok {
		t.Fatalf("expected 2h to be rejected")
	}
}

func TestSearch(t *testing.T) {
	if res := Search(""); len(res) == 0 || len(res) > 12 {
		t.Fatalf("Search(\"\") returned %d items, want 1..12", len(res))
	}
	gold := Search("GC=F")
	if len(gold) == 0 || gold[0].ExchangePair != "GC=F" {
		t.Fatalf("Search(GC=F) = %+v, want GC=F first", gold)
	}
}
