package data

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"tradebot/internal/market"
	"tradebot/internal/models"
)

type stubCandles struct {
	calls   atomic.Int32
	candles map[string][]models.Candle
}

func (s *stubCandles) GetOrDownload(_ context.Context, query, timeframe string, _ bool) (*models.HistoryResponse, error) {
	s.calls.Add(1)
	res, ok := market.Resolve(query)
	if !ok {
		return nil, errors.New("unknown symbol")
	}
	key := res.ExchangePair + ":" + timeframe
	bars := s.candles[key]
	if len(bars) == 0 {
		return nil, errors.New("no bars for " + key)
	}
	return &models.HistoryResponse{
		Symbol: models.Symbol{
			ID:           1,
			QueryName:    res.QueryName,
			DisplayName:  res.DisplayName,
			ExchangePair: res.ExchangePair,
			AssetClass:   res.AssetClass,
		},
		Timeframe:   timeframe,
		Source:      "cache",
		CandleCount: len(bars),
		Candles:     bars,
	}, nil
}

type stubDepth struct {
	calls atomic.Int32
	err   error
}

func (d *stubDepth) FetchOrderBookDepth(_ context.Context, pair string, _ int) (*market.OrderBookStats, error) {
	d.calls.Add(1)
	if d.err != nil {
		return nil, d.err
	}
	return &market.OrderBookStats{
		Symbol:    pair,
		BestBid:   55.9,
		BestAsk:   55.95,
		SpreadBps: 8.94,
		Imbalance: 0.28,
		FetchedAt: time.Now().UTC(),
	}, nil
}

type stubDerivatives struct {
	fundingCalls atomic.Int32
	oiCalls      atomic.Int32
	fundingRate  float64
	openInterest float64
	oiErr        error
}

func (d *stubDerivatives) FetchFundingRate(_ context.Context, _ string) (float64, error) {
	d.fundingCalls.Add(1)
	return d.fundingRate, nil
}

func (d *stubDerivatives) FetchOpenInterest(_ context.Context, _ string) (float64, error) {
	d.oiCalls.Add(1)
	if d.oiErr != nil {
		return 0, d.oiErr
	}
	return d.openInterest, nil
}

type stubMetrics struct {
	calls atomic.Int32
}

func (m *stubMetrics) GetCryptoMetrics(_ context.Context, pair string) (*models.CoinMetrics, bool, error) {
	m.calls.Add(1)
	mc := 33300000000.0
	ath := 293.31
	atl := 0.50
	return &models.CoinMetrics{
		ExchangePair: pair,
		CoinGeckoID:  "solana",
		Currency:     "usd",
		MarketCap:    &mc,
		ATH:          &ath,
		ATL:          &atl,
		FetchedAt:    time.Now().UTC(),
	}, true, nil
}

type stubCalendar struct {
	calls  atomic.Int32
	events []market.EconomicEvent
}

func (c *stubCalendar) GetMacroEvents(_ context.Context, _ time.Time) ([]market.EconomicEvent, error) {
	c.calls.Add(1)
	return c.events, nil
}

func TestDataService_GetSnapshotAggregatesAll4SourcesAndCaches(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

	candles := &stubCandles{
		candles: map[string][]models.Candle{
			"SOLUSDT:1h": {
				{Timeframe: "1h", OpenTime: t0, Open: 55, High: 56, Low: 54, Close: 55.8, Volume: 1000},
			},
			"SOLUSDT:1d": {
				{Timeframe: "1d", OpenTime: t0.Add(-24 * time.Hour), Open: 50, High: 57, Low: 49, Close: 55.8, Volume: 20000},
			},
			"GC=F:1h": {
				{Timeframe: "1h", OpenTime: t0, Open: 3700, High: 3715, Low: 3690, Close: 3710, Volume: 0},
			},
			"GC=F:1d": {
				{Timeframe: "1d", OpenTime: t0.Add(-24 * time.Hour), Open: 3650, High: 3720, Low: 3640, Close: 3710, Volume: 0},
			},
		},
	}
	depth := &stubDepth{}
	deriv := &stubDerivatives{fundingRate: 0.0002, openInterest: 950000}
	metrics := &stubMetrics{}
	cal := &stubCalendar{
		events: []market.EconomicEvent{
			{Title: "US CPI", Currency: "USD", Impact: "HIGH", EventTime: t0.Add(2 * time.Hour)},
		},
	}

	var svcInterface DataService
	svc := NewService(candles, depth, deriv, metrics, cal, Config{
		SnapshotTTL:    15 * time.Second,
		OrderBookLimit: 20,
	})
	svcInterface = svc

	now := t0.Add(time.Hour)
	svc.nowFn = func() time.Time { return now }

	// 1. Crypto snapshot aggregates OHLCV + HTF + Depth + Futures Funding/OI + CoinGecko + Calendar.
	snap1, err := svcInterface.GetSnapshot(ctx, "SOLUSDT", "1h")
	if err != nil {
		t.Fatalf("GetSnapshot crypto: %v", err)
	}
	if len(snap1.Candles) != 1 || snap1.HTFTimeframe != "1d" || len(snap1.HTFCandles) != 1 {
		t.Fatalf("unexpected candles/HTF in snapshot: %+v", snap1)
	}
	if snap1.OrderBookImbalance == nil || *snap1.OrderBookImbalance != 0.28 || snap1.SpreadBps == nil || *snap1.SpreadBps != 8.94 {
		t.Fatalf("unexpected depth stats: imb=%v spread=%v", snap1.OrderBookImbalance, snap1.SpreadBps)
	}
	if snap1.FundingRate == nil || *snap1.FundingRate != 0.0002 || snap1.OpenInterest == nil || *snap1.OpenInterest != 950000 {
		t.Fatalf("unexpected futures telemetry: fund=%v oi=%v", snap1.FundingRate, snap1.OpenInterest)
	}
	if snap1.Metrics == nil || *snap1.Metrics.ATH != 293.31 || len(snap1.MacroEvents) != 1 {
		t.Fatalf("unexpected metrics/macro events: %+v", snap1)
	}

	// 2. Subsequent call within 15s returns cached snapshot without invoking providers again.
	callsBefore := candles.calls.Load()
	snap2, err := svcInterface.GetSnapshot(ctx, "SOLUSDT", "1h")
	if err != nil || snap2 == nil || candles.calls.Load() != callsBefore || depth.calls.Load() != 1 || deriv.fundingCalls.Load() != 1 {
		t.Fatalf("expected snapshot cache hit within 15s (calls before=%d after=%d)", callsBefore, candles.calls.Load())
	}

	// 3. Forex/Gold snapshot (GC=F) omits Binance Crypto depth/futures/CoinGecko while hydrating Yahoo + Macro Calendar.
	goldSnap, err := svcInterface.GetSnapshot(ctx, "GC=F", "1h")
	if err != nil {
		t.Fatalf("GetSnapshot GC=F: %v", err)
	}
	if goldSnap.OrderBookImbalance != nil || goldSnap.FundingRate != nil || goldSnap.OpenInterest != nil || goldSnap.Metrics != nil {
		t.Fatalf("expected nil crypto-only fields for GC=F, got %+v", goldSnap)
	}
	if len(goldSnap.Candles) != 1 || len(goldSnap.HTFCandles) != 1 || len(goldSnap.MacroEvents) != 1 {
		t.Fatalf("expected GC=F candles, HTF, and macro events populated, got %+v", goldSnap)
	}

	// 4. Partial auxiliary source failure still succeeds cleanly and surfaces SourceErrors.
	deriv.oiErr = errors.New("fapi blocked")
	now = now.Add(30 * time.Second)
	degraded, err := svcInterface.GetSnapshot(ctx, "SOLUSDT", "1h")
	if err != nil {
		t.Fatalf("expected snapshot to degrade gracefully when OI fails, got err=%v", err)
	}
	if degraded.OpenInterest != nil || degraded.SourceErrors["open_interest"] == "" || len(degraded.Candles) != 1 {
		t.Fatalf("expected partial SourceErrors recorded cleanly, got %+v", degraded)
	}
}
