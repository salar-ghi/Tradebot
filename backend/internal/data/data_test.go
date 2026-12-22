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

type stubYahooDirect struct {
	calls   atomic.Int32
	candles []models.Candle
}

func (y *stubYahooDirect) FetchHistory(_ context.Context, _ string, tf string) ([]models.Candle, error) {
	y.calls.Add(1)
	out := make([]models.Candle, len(y.candles))
	copy(out, y.candles)
	for i := range out {
		out[i].Timeframe = tf
	}
	return out, nil
}

type stubCoinVol struct {
	calls atomic.Int32
	vol   float64
}

func (v *stubCoinVol) FetchCoinVolume24hUSD(_ context.Context, _ string) (float64, error) {
	v.calls.Add(1)
	return v.vol, nil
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
		BenchmarkTTL:   15 * time.Minute,
		OrderBookLimit: 20,
	})
	yahooDirect := &stubYahooDirect{
		candles: []models.Candle{
			{Timeframe: "1h", OpenTime: t0, Open: 106.0, High: 106.5, Low: 105.8, Close: 106.3},
		},
	}
	coinVol := &stubCoinVol{vol: 2500000000}
	svc.SetYahooSource(yahooDirect)
	svc.SetCoinVolumeSource(coinVol)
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

func TestDataService_HydratesAndCachesDXYAndBenchmarks(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

	candles := &stubCandles{
		candles: map[string][]models.Candle{
			"SOLUSDT:1h":  {{Timeframe: "1h", OpenTime: t0, Open: 55, High: 56, Low: 54, Close: 55.8, Volume: 1000}},
			"SOLUSDT:1d":  {{Timeframe: "1d", OpenTime: t0, Open: 50, High: 57, Low: 49, Close: 55.8, Volume: 20000}},
			"BTCUSDT:1h":  {{Timeframe: "1h", OpenTime: t0, Open: 90000, High: 91000, Low: 89000, Close: 90500, Volume: 500}},
			"GC=F:1h":     {{Timeframe: "1h", OpenTime: t0, Open: 2650, High: 2660, Low: 2640, Close: 2655, Volume: 0}},
			"GC=F:1d":     {{Timeframe: "1d", OpenTime: t0, Open: 2640, High: 2665, Low: 2630, Close: 2655, Volume: 0}},
			"CL=F:1h":     {{Timeframe: "1h", OpenTime: t0, Open: 70, High: 71, Low: 69, Close: 70.5, Volume: 0}},
			"EURUSD=X:1h": {{Timeframe: "1h", OpenTime: t0, Open: 1.05, High: 1.055, Low: 1.045, Close: 1.052, Volume: 0}},
			"EURUSD=X:1d": {{Timeframe: "1d", OpenTime: t0, Open: 1.04, High: 1.056, Low: 1.038, Close: 1.052, Volume: 0}},
		},
	}
	yahooDirect := &stubYahooDirect{
		candles: []models.Candle{{Timeframe: "1h", OpenTime: t0, Open: 106.0, High: 106.8, Low: 105.9, Close: 106.5}},
	}
	coinVol := &stubCoinVol{vol: 3330000000.0}

	svc := NewService(candles, &stubDepth{}, &stubDerivatives{}, &stubMetrics{}, &stubCalendar{}, Config{
		SnapshotTTL:    15 * time.Second,
		BenchmarkTTL:   15 * time.Minute,
		OrderBookLimit: 20,
	})
	svc.SetYahooSource(yahooDirect)
	svc.SetCoinVolumeSource(coinVol)
	now := t0
	svc.nowFn = func() time.Time { return now }

	// 1. GC=F fetches DXY (DX-Y.NYB via YahooDirectSource), EURUSD=X, and CL=F cleanly.
	gcSnap, err := svc.GetSnapshot(ctx, "GC=F", "1h")
	if err != nil {
		t.Fatalf("GetSnapshot GC=F: %v", err)
	}
	if len(gcSnap.DXYCandles) != 1 || len(gcSnap.EURCandles) != 1 || len(gcSnap.OilCandles) != 1 || yahooDirect.calls.Load() != 1 {
		t.Fatalf("expected DXY/EUR/Oil hydrated and 1 Yahoo DXY call, got dxy=%d eur=%d oil=%d calls=%d",
			len(gcSnap.DXYCandles), len(gcSnap.EURCandles), len(gcSnap.OilCandles), yahooDirect.calls.Load())
	}

	// 2. EURUSD=X within BenchmarkTTL reuses cached DXY candles without re-hitting YahooClient.
	eurSnap, err := svc.GetSnapshot(ctx, "EURUSD=X", "1h")
	if err != nil {
		t.Fatalf("GetSnapshot EURUSD=X: %v", err)
	}
	if len(eurSnap.DXYCandles) != 1 || yahooDirect.calls.Load() != 1 {
		t.Fatalf("expected cached DX-Y.NYB reused (calls=%d)", yahooDirect.calls.Load())
	}

	// 3. Crypto snapshot populates DXYCandles (cached), BTCCandles, Gold/Oil proxies, and CoinGecko Volume24hUSD / MarketCap ratio.
	solSnap, err := svc.GetSnapshot(ctx, "SOLUSDT", "1h")
	if err != nil {
		t.Fatalf("GetSnapshot SOLUSDT: %v", err)
	}
	if len(solSnap.DXYCandles) != 1 || yahooDirect.calls.Load() != 1 {
		t.Fatalf("expected cached DX-Y.NYB hydrated on crypto snapshot (dxy=%d calls=%d)", len(solSnap.DXYCandles), yahooDirect.calls.Load())
	}
	if len(solSnap.BTCCandles) != 1 || solSnap.Volume24hUSD == nil || *solSnap.Volume24hUSD != 3330000000.0 ||
		solSnap.VolumeMarketCapRatio == nil || *solSnap.VolumeMarketCapRatio < 0.099 || *solSnap.VolumeMarketCapRatio > 0.101 {
		t.Fatalf("expected BTCCandles & Volume/MarketCap ratio=0.10, got %+v", solSnap)
	}
}

func TestHigherTimeframeFor_AllSupportedMappings(t *testing.T) {
	want := map[string]string{
		"5m":  "1h",
		"15m": "4h",
		"30m": "4h",
		"1h":  "1d",
		"4h":  "1w",
		"1d":  "1mo",
	}
	for tf, exp := range want {
		got, ok := higherTimeframeFor(tf)
		if !ok || got != exp {
			t.Fatalf("higherTimeframeFor(%q) = (%q, %v), want (%q, true)", tf, got, ok, exp)
		}
	}
	if got, ok := higherTimeframeFor("1w"); ok || got != "" {
		t.Fatalf("expected no HTF for 1w, got (%q, %v)", got, ok)
	}
}
