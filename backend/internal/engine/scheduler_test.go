package engine

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/risk"
	"tradebot/internal/strategy"
	"tradebot/internal/validation"
)

type memLifecycleStore struct {
	events []models.StrategyLifecycleEvent
	nextID int64
}

func (m *memLifecycleStore) InsertLifecycleEvent(_ context.Context, ev models.StrategyLifecycleEvent) (models.StrategyLifecycleEvent, error) {
	m.nextID++
	ev.ID = m.nextID
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	m.events = append(m.events, ev)
	return ev, nil
}

func (m *memLifecycleStore) ListLifecycleEvents(_ context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]models.StrategyLifecycleEvent, error) {
	out := make([]models.StrategyLifecycleEvent, 0)
	for i := len(m.events) - 1; i >= 0; i-- {
		ev := m.events[i]
		if symbolID != 0 && ev.SymbolID != symbolID {
			continue
		}
		if timeframe != "" && ev.Timeframe != timeframe {
			continue
		}
		if strategyID != "" && ev.StrategyID != strategyID {
			continue
		}
		out = append(out, ev)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *memLifecycleStore) GetLatestLifecycleEvent(_ context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyLifecycleEvent, error) {
	for i := len(m.events) - 1; i >= 0; i-- {
		ev := m.events[i]
		if ev.SymbolID == symbolID && ev.Timeframe == timeframe && ev.StrategyID == strategyID && ev.Regime == regime {
			cp := ev
			return &cp, nil
		}
	}
	return nil, nil
}

type stubValidator struct {
	calls    []validation.ValidateRequest
	response *validation.ValidateResponse
}

func (s *stubValidator) ValidateAndSave(_ context.Context, req validation.ValidateRequest) (*validation.ValidateResponse, error) {
	s.calls = append(s.calls, req)
	return s.response, nil
}

type stubRefreshFeed struct {
	forcedCalls int
	sym         models.Symbol
}

func (f *stubRefreshFeed) GetOrDownload(_ context.Context, _, tf string, forceRefresh bool) (*models.HistoryResponse, error) {
	if forceRefresh {
		f.forcedCalls++
	}
	return &models.HistoryResponse{Symbol: f.sym, Timeframe: tf}, nil
}

func makeFeatureCandles(n int, start time.Time, base, step, vol float64) []models.Candle {
	out := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		c := base + float64(i)*step
		if i%3 == 0 {
			c -= 0.25 * step
		}
		out[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      c - 0.3*step,
			High:      c + math.Abs(step)*0.8,
			Low:       c - math.Abs(step)*0.8,
			Close:     c,
			Volume:    vol + float64(i%5)*50,
		}
	}
	return out
}

func TestBuildPredictionFeatures_AllFieldsPopulated(t *testing.T) {
	start := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC) // Tuesday (2)
	sol := makeFeatureCandles(55, start, 100.0, 1.0, 1000)
	btc := makeFeatureCandles(55, start, 80000.0, 300.0, 5000)
	dxy := makeFeatureCandles(55, start, 100.0, 0.1, 0)
	htf := makeFeatureCandles(25, start.Add(-25*24*time.Hour), 90.0, 2.0, 20000)
	for i := range htf {
		htf[i].Timeframe = "1d"
	}
	funding := 0.0003
	decisionTime := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC) // NY session, Tuesday

	snap := &data.DataSnapshot{
		Symbol:       models.Symbol{ID: 1, ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
		Timeframe:    "1h",
		HTFTimeframe: "1d",
		Candles:      sol,
		HTFCandles:   htf,
		DXYCandles:   dxy,
		BTCCandles:   btc,
		FundingRate:  &funding,
	}
	reg := strategy.ClassifyRegime(sol)
	pa := priceaction.AnalyzeDefault(sol, "1h")

	feat := BuildPredictionFeatures(snap, sol, htf, pa, reg, &funding, decisionTime)
	raw, err := json.Marshal(feat)
	if err != nil {
		t.Fatalf("marshal PredictionFeatures: %v", err)
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal features JSON: %v", err)
	}
	requiredKeys := []string{
		"regime", "adx14", "atrPct", "rsi14", "volumeZScore",
		"htfBias", "dxyTrend", "btcCorr", "fundingRate",
		"utcHour", "dayOfWeek", "session",
	}
	for _, k := range requiredKeys {
		if _, ok := obj[k]; !ok {
			t.Fatalf("missing required feature key %q in %s", k, string(raw))
		}
	}
	if feat.Session != "NY" || feat.UTCHour != 14 || feat.DayOfWeek != int(time.Tuesday) {
		t.Fatalf("unexpected time/session features: %+v", feat)
	}
	if feat.DXYTrend != "bullish" || feat.HTFBias != "bullish" {
		t.Fatalf("expected bullish DXYTrend and HTFBias, got dxy=%s htf=%s", feat.DXYTrend, feat.HTFBias)
	}
	if feat.BTCCorr == nil || *feat.BTCCorr < 0.9 || feat.FundingRate == nil || *feat.FundingRate != funding || feat.VolumeZScore == nil {
		t.Fatalf("unexpected correlation/funding/volumeZ features: %+v", feat)
	}
}

func TestEvaluateSnapshot_LogsFeaturesJSONOnPrediction(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	lc := &memLifecycleStore{}
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 0, 45)
	for i := 0; i < 30; i++ {
		p := 100.0
		if i%2 == 0 {
			p = 100.1
		}
		candles = append(candles, models.Candle{
			Timeframe: "1h", OpenTime: base.Add(time.Duration(i) * time.Hour),
			Open: 100.0, High: 100.4, Low: 99.6, Close: p, Volume: 1000,
		})
	}
	for i := 0; i < 15; i++ {
		c := 101.0 + float64(i)*2.0
		candles = append(candles, models.Candle{
			Timeframe: "1h", OpenTime: base.Add(time.Duration(30+i) * time.Hour),
			Open: c - 0.8, High: c + 1.0, Low: c - 1.0, Close: c, Volume: 3000,
		})
	}
	store.valRuns = []db.ValidationRun{{
		ID: 1, SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout",
		OOSSharpe: 2.0, OOSProfitFactor: 1.8, MonteCarloP95Drawdown: 8.5, Approved: true,
	}}
	store.stats[statMapKey(1, "1h", "donchian_breakout", string(strategy.RegimeTrendingUp))] = models.StrategyStat{
		SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: string(strategy.RegimeTrendingUp),
		SampleSize: 15, ExpectancyR: 0.45, IsEnabled: true,
	}

	eng := NewEngine(store, &memFeed{store: store}, NewPaperBroker(store, 10000), risk.NewManager(risk.DefaultConfig()))
	eng.SetLifecycleStore(lc)
	now := candles[len(candles)-1].OpenTime.Add(2 * time.Hour)
	snap := &data.DataSnapshot{Symbol: sol, Timeframe: "1h", Candles: candles, CapturedAt: now}
	if err := eng.evaluateSnapshot(ctx, snap, nil, now); err != nil {
		t.Fatalf("evaluateSnapshot: %v", err)
	}
	if len(store.predictions) == 0 {
		t.Fatalf("expected predictions recorded")
	}
	for _, p := range store.predictions {
		var feat models.PredictionFeatures
		if err := json.Unmarshal([]byte(p.FeaturesJSON), &feat); err != nil || feat.Regime == "" || feat.Session == "" {
			t.Fatalf("prediction %d missing valid FeaturesJSON: %q err=%v", p.ID, p.FeaturesJSON, err)
		}
	}
}

func TestRecalculateStrategyStat_AutoQuarantinesOnExpectancyAndDrawdown(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	// Case A: 20 resolved trades with rolling ExpectancyR < 0.0 -> auto-quarantined & IsEnabled=false.
	storeA := newMemStore()
	lcA := &memLifecycleStore{}
	engA := NewEngine(storeA, &memFeed{store: storeA}, NewPaperBroker(storeA, 10000), risk.NewManager(risk.DefaultConfig()))
	engA.SetLifecycleStore(lcA)
	for i := 0; i < 20; i++ {
		r := -1.0
		status := "LOSS"
		if i%4 == 0 {
			r = 1.5
			status = "WIN"
		}
		resAt := now.Add(time.Duration(i) * time.Hour)
		storeA.predictions = append(storeA.predictions, models.Prediction{
			ID: int64(i + 1), SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
			Status: status, ActualR: &r, CreatedAt: resAt, ResolvedAt: &resAt,
		})
	}
	if err := engA.recalculateStrategyStat(ctx, 1, "1h", "donchian_breakout", "TRENDING_UP"); err != nil {
		t.Fatalf("recalculateStrategyStat case A: %v", err)
	}
	stA := storeA.stats[statMapKey(1, "1h", "donchian_breakout", "TRENDING_UP")]
	if stA.IsEnabled {
		t.Fatalf("expected IsEnabled=false on rolling 20-trade ExpectancyR < 0.0, got %+v", stA)
	}
	if len(lcA.events) != 1 || lcA.events[0].ToState != models.LifecycleQuarantined {
		t.Fatalf("expected QUARANTINED lifecycle event, got %+v", lcA.events)
	}

	// Case B: live rolling drawdown % > validated MonteCarloP95Drawdown -> auto-quarantined even with < 20 trades.
	storeB := newMemStore()
	lcB := &memLifecycleStore{}
	storeB.valRuns = []db.ValidationRun{{
		ID: 1, SymbolID: 1, Timeframe: "1h", StrategyID: "ema_cross", Approved: true, MonteCarloP95Drawdown: 3.0,
	}}
	engB := NewEngine(storeB, &memFeed{store: storeB}, NewPaperBroker(storeB, 10000), risk.NewManager(risk.DefaultConfig()))
	engB.SetLifecycleStore(lcB)
	// 5 consecutive losses => MaxDrawdownR=5.0 => 5 * 0.75% = 3.75% > MC P95 3.0%.
	for i := 0; i < 5; i++ {
		r := -1.0
		resAt := now.Add(time.Duration(i) * time.Hour)
		storeB.predictions = append(storeB.predictions, models.Prediction{
			ID: int64(i + 1), SymbolID: 1, Timeframe: "1h", StrategyID: "ema_cross", Regime: "TRENDING_UP",
			Status: "LOSS", ActualR: &r, CreatedAt: resAt, ResolvedAt: &resAt,
		})
	}
	if err := engB.recalculateStrategyStat(ctx, 1, "1h", "ema_cross", "TRENDING_UP"); err != nil {
		t.Fatalf("recalculateStrategyStat case B: %v", err)
	}
	stB := storeB.stats[statMapKey(1, "1h", "ema_cross", "TRENDING_UP")]
	if stB.IsEnabled {
		t.Fatalf("expected IsEnabled=false when drawdown %.2f%% > MC P95 3.0%%, got %+v", stB.MaxDrawdownR*engB.riskPctPerR, stB)
	}
	if len(lcB.events) != 1 || lcB.events[0].ToState != models.LifecycleQuarantined {
		t.Fatalf("expected QUARANTINED lifecycle event on DD breach, got %+v", lcB.events)
	}
}

func TestLifecycleScheduler_RevalidateAllTransitions(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	lc := &memLifecycleStore{}
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	feed := &stubRefreshFeed{sym: sol}
	eng := NewEngine(store, feed, NewPaperBroker(store, 10000), risk.NewManager(risk.DefaultConfig()))
	eng.SetLifecycleStore(lc)
	eng.watchedSymbols = []string{"SOLUSDT"}
	eng.watchedTimeframes = []string{"1h"}

	val := &stubValidator{
		response: &validation.ValidateResponse{
			Symbol:        sol,
			Timeframe:     "1h",
			ApprovedCount: 1,
			Results: []validation.ValidationResult{{
				Symbol:     sol,
				Timeframe:  "1h",
				StrategyID: "donchian_breakout",
				Status:     validation.StatusApproved,
				Approved:   true,
				MonteCarlo: validation.MonteCarloSummary{P95MaxDrawdownPct: 5.0},
			}},
		},
	}

	sched := NewLifecycleScheduler(eng, store, lc, feed, val, 0)

	// 1. Seed initial PROVISIONAL event at regime TRENDING_UP via small sample (< 10).
	store.stats[statMapKey(1, "1h", "donchian_breakout", "TRENDING_UP")] = models.StrategyStat{
		SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
		SampleSize: 4, ExpectancyR: 0.25, MaxDrawdownR: 1.0, IsEnabled: true,
	}
	r1, err := sched.RevalidateAll(ctx)
	if err != nil {
		t.Fatalf("RevalidateAll #1: %v", err)
	}
	if feed.forcedCalls == 0 || len(val.calls) != 1 || val.calls[0].StrategyID != "all" {
		t.Fatalf("expected forced refresh and StrategyID=all validation, got forced=%d calls=%+v", feed.forcedCalls, val.calls)
	}
	if len(r1.Transitions) != 1 || r1.Transitions[0].ToState != models.LifecycleProvisional {
		t.Fatalf("expected NONE -> PROVISIONAL, got %+v", r1.Transitions)
	}

	// 2. Promote PROVISIONAL -> ACTIVE once >= 10 trades with ExpectancyR >= 0.15.
	store.stats[statMapKey(1, "1h", "donchian_breakout", "TRENDING_UP")] = models.StrategyStat{
		SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
		SampleSize: 12, ExpectancyR: 0.42, MaxDrawdownR: 2.0, IsEnabled: true,
	}
	r2, err := sched.RevalidateAll(ctx)
	if err != nil {
		t.Fatalf("RevalidateAll #2: %v", err)
	}
	if len(r2.Transitions) != 1 || r2.Transitions[0].FromState != models.LifecycleProvisional || r2.Transitions[0].ToState != models.LifecycleActive {
		t.Fatalf("expected PROVISIONAL -> ACTIVE, got %+v", r2.Transitions)
	}

	// 3. Quarantine ACTIVE -> QUARANTINED when live drawdown exceeds MC P95 (8 * 0.75% = 6.0% > 5.0%).
	store.stats[statMapKey(1, "1h", "donchian_breakout", "TRENDING_UP")] = models.StrategyStat{
		SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
		SampleSize: 14, ExpectancyR: 0.20, MaxDrawdownR: 8.0, IsEnabled: true,
	}
	r3, err := sched.RevalidateAll(ctx)
	if err != nil {
		t.Fatalf("RevalidateAll #3: %v", err)
	}
	if len(r3.Transitions) != 1 || r3.Transitions[0].FromState != models.LifecycleActive || r3.Transitions[0].ToState != models.LifecycleQuarantined {
		t.Fatalf("expected ACTIVE -> QUARANTINED, got %+v", r3.Transitions)
	}
	if store.stats[statMapKey(1, "1h", "donchian_breakout", "TRENDING_UP")].IsEnabled {
		t.Fatalf("expected quarantined strategy disabled in StrategyStats")
	}
}
