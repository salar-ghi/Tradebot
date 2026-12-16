package market

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type fakeMetricsCache struct {
	mu   sync.Mutex
	data map[string]CoinMetrics
}

func newFakeMetricsCache() *fakeMetricsCache {
	return &fakeMetricsCache{data: make(map[string]CoinMetrics)}
}

func (c *fakeMetricsCache) GetCoinMetrics(_ context.Context, pair string) (*CoinMetrics, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m, ok := c.data[strings.ToUpper(pair)]; ok {
		cp := m
		return &cp, nil
	}
	return nil, nil
}

func (c *fakeMetricsCache) UpsertCoinMetrics(_ context.Context, m CoinMetrics) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[strings.ToUpper(m.ExchangePair)] = m
	return nil
}

func TestCoinGeckoIDForPair(t *testing.T) {
	cases := []struct {
		pair   string
		wantID string
		wantSB string
	}{
		{"SOLUSDT", "solana", "sol"},
		{"AVAXUSDT", "avalanche-2", "avax"},
		{"TONUSDT", "the-open-network", "ton"},
		{"WIFUSDT", "", "wif"},
	}
	for _, tc := range cases {
		id, sym := CoinGeckoIDForPair(tc.pair)
		if id != tc.wantID || sym != tc.wantSB {
			t.Fatalf("CoinGeckoIDForPair(%s) = (%q, %q), want (%q, %q)", tc.pair, id, sym, tc.wantID, tc.wantSB)
		}
	}
}

func TestMetricsClient_MemoryAndSQLCache15Min(t *testing.T) {
	var hits atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := hits.Add(1)
			if n > 1 {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Body:       io.NopCloser(strings.NewReader("rate limited")),
					Header:     make(http.Header),
				}, nil
			}
			payload := `[{"id":"solana","symbol":"sol","current_price":56.1,"market_cap":33300000000,"market_cap_rank":7,"circulating_supply":595000000,"ath":293.31,"ath_change_percentage":-80.87,"atl":0.50,"atl_change_percentage":11120.0}]`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(payload)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	cache := newFakeMetricsCache()
	mc := NewMetricsClientWithBaseURL("https://mock.coingecko.local/api/v3", cache, client)

	ctx := context.Background()
	m1, cached1, err := mc.GetCryptoMetrics(ctx, "SOLUSDT")
	if err != nil {
		t.Fatalf("first GetCryptoMetrics error: %v", err)
	}
	if cached1 {
		t.Fatalf("expected first call cached=false")
	}
	if m1.MarketCap == nil || *m1.MarketCap != 33300000000 {
		t.Fatalf("unexpected MarketCap: %v", m1.MarketCap)
	}
	if m1.ATH == nil || *m1.ATH != 293.31 || m1.ATL == nil || *m1.ATL != 0.50 {
		t.Fatalf("unexpected ATH/ATL: ath=%v atl=%v", m1.ATH, m1.ATL)
	}
	if hits.Load() != 1 {
		t.Fatalf("HTTP hits = %d, want 1", hits.Load())
	}

	// Second call hits 15-minute in-memory cache.
	_, cached2, err := mc.GetCryptoMetrics(ctx, "SOLUSDT")
	if err != nil || !cached2 || hits.Load() != 1 {
		t.Fatalf("expected memory cache hit without extra HTTP call (cached=%v hits=%d err=%v)", cached2, hits.Load(), err)
	}

	// New client instance hydrates from SQL Server cache within 15m TTL.
	mcRestarted := NewMetricsClientWithBaseURL("https://mock.coingecko.local/api/v3", cache, client)
	_, cached3, err := mcRestarted.GetCryptoMetrics(ctx, "SOLUSDT")
	if err != nil || !cached3 || hits.Load() != 1 {
		t.Fatalf("expected SQL cache hit on restarted client (cached=%v hits=%d err=%v)", cached3, hits.Load(), err)
	}

	// Simulate expired TTL (>15m) + upstream 429 -> gracefully returns stale fallback.
	cache.mu.Lock()
	stale := cache.data["SOLUSDT"]
	stale.FetchedAt = time.Now().UTC().Add(-20 * time.Minute)
	cache.data["SOLUSDT"] = stale
	cache.mu.Unlock()

	mcExpired := NewMetricsClientWithBaseURL("https://mock.coingecko.local/api/v3", cache, client)
	m4, cached4, err := mcExpired.GetCryptoMetrics(ctx, "SOLUSDT")
	if err != nil || !cached4 || m4 == nil || *m4.ATH != 293.31 {
		t.Fatalf("expected stale cache fallback on 429, got m=%+v cached=%v err=%v", m4, cached4, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected second HTTP attempt after TTL expiry, got %d hits", hits.Load())
	}
}
