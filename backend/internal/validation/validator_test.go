package validation

import (
	"context"
	"strings"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/strategy"
)

type memValStore struct {
	sym  *models.Symbol
	runs []db.ValidationRun
}

func (m *memValStore) FindSymbolByQuery(_ context.Context, _ string) (*models.Symbol, error) {
	return m.sym, nil
}
func (m *memValStore) UpsertSymbol(_ context.Context, sym models.Symbol) (models.Symbol, error) {
	sym.ID = 1
	m.sym = &sym
	return sym, nil
}
func (m *memValStore) InsertValidationRun(_ context.Context, run db.ValidationRun) (db.ValidationRun, error) {
	run.ID = int64(len(m.runs) + 1)
	if run.CreatedAt.IsZero() {
		run.CreatedAt = time.Now().UTC()
	}
	m.runs = append(m.runs, run)
	return run, nil
}
func (m *memValStore) ListValidationRuns(_ context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error) {
	out := make([]db.ValidationRun, 0)
	for i := len(m.runs) - 1; i >= 0; i-- {
		r := m.runs[i]
		if symbolID > 0 && r.SymbolID != symbolID {
			continue
		}
		if timeframe != "" && r.Timeframe != timeframe {
			continue
		}
		if strategyID != "" && r.StrategyID != strategyID {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

type memDataSvc struct {
	snap *data.DataSnapshot
	err  error
}

func (m *memDataSvc) GetSnapshot(_ context.Context, _, _ string) (*data.DataSnapshot, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.snap, nil
}

func makeOscillatingSeries(n int, start time.Time) []models.Candle {
	out := make([]models.Candle, n)
	price := 100.0
	for i := 0; i < n; i++ {
		// Repeating cyclical breakout + reversion series generating realistic trades across folds.
		phase := i % 24
		delta := 0.8
		if phase >= 12 {
			delta = -0.65
		}
		open := price
		closeP := price + delta
		hi := closeP + 0.6
		lo := open - 0.5
		if delta < 0 {
			hi = open + 0.5
			lo = closeP - 0.6
		}
		price = closeP
		out[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      open,
			High:      hi,
			Low:       lo,
			Close:     closeP,
			Volume:    1200 + float64(phase)*100,
		}
	}
	return out
}

func TestBuildWalkForwardFolds_70_30DisjointOOS(t *testing.T) {
	folds, ok := buildWalkForwardFolds(1000, 3, 0.70)
	if !ok || len(folds) != 3 {
		t.Fatalf("expected 3 folds, got ok=%v len=%d", ok, len(folds))
	}

	for i, f := range folds {
		tr := float64(f.trainEnd - f.trainStart)
		ts := float64(f.testEnd - f.testStart)
		ratio := tr / (tr + ts)
		if ratio < 0.68 || ratio > 0.72 {
			t.Fatalf("fold %d IS ratio = %.3f, want ~0.70 (train=%d test=%d)", i+1, ratio, int(tr), int(ts))
		}
		if f.trainEnd != f.testStart {
			t.Fatalf("fold %d trainEnd=%d != testStart=%d", i+1, f.trainEnd, f.testStart)
		}
		if i > 0 && f.testStart != folds[i-1].testEnd {
			t.Fatalf("expected contiguous disjoint OOS windows: fold %d testStart=%d != prev testEnd=%d", i+1, f.testStart, folds[i-1].testEnd)
		}
	}
	if folds[len(folds)-1].testEnd != 1000 {
		t.Fatalf("expected last fold testEnd=1000, got %d", folds[len(folds)-1].testEnd)
	}
}

func TestMonteCarlo_1000ShufflesDeterministicAndQuantiles(t *testing.T) {
	trades := make([]models.Trade, 40)
	for i := range trades {
		if i%2 == 0 {
			trades[i] = models.Trade{PnLR: 2.0}
		} else {
			trades[i] = models.Trade{PnLR: -1.0}
		}
	}

	mc1 := RunMonteCarlo(trades, 0.01, 1000, 42)
	mc2 := RunMonteCarlo(trades, 0.01, 1000, 42)

	if mc1.Iterations != 1000 {
		t.Fatalf("expected 1000 iterations, got %d", mc1.Iterations)
	}
	if mc1 != mc2 {
		t.Fatalf("expected deterministic Monte Carlo output with fixed seed: %+v vs %+v", mc1, mc2)
	}
	// Shuffled drawdown must explore losing streaks worse than alternating +2/-1 (where max DD is just 1%).
	if mc1.P95MaxDrawdownPct <= 1.5 {
		t.Fatalf("expected shuffled 95th-percentile drawdown > 1.5%%, got %.2f%%", mc1.P95MaxDrawdownPct)
	}
	if mc1.P5NetReturnPct > mc1.P50NetReturnPct {
		t.Fatalf("expected P5 return <= P50 return: p5=%.2f p50=%.2f", mc1.P5NetReturnPct, mc1.P50NetReturnPct)
	}
}

func TestApprovalGate_StrictBoundariesAndPersianRejection(t *testing.T) {
	cfg := DefaultConfig(models.AssetCrypto)

	cases := []struct {
		name         string
		oos          WindowMetrics
		mc           MonteCarloSummary
		wantApproved bool
		wantSubstr   string
	}{
		{
			name:         "strictly passes all gates",
			oos:          WindowMetrics{SampleSize: 30, SharpeRatio: 1.51, ProfitFactor: 1.31},
			mc:           MonteCarloSummary{Iterations: 1000, P95MaxDrawdownPct: 15.0},
			wantApproved: true,
		},
		{
			name:         "rejects Sharpe <= 1.5 boundary",
			oos:          WindowMetrics{SampleSize: 40, SharpeRatio: 1.50, ProfitFactor: 1.8},
			mc:           MonteCarloSummary{Iterations: 1000, P95MaxDrawdownPct: 8.0},
			wantApproved: false,
			wantSubstr:   "نسبت شارپ",
		},
		{
			name:         "rejects ProfitFactor <= 1.3 boundary",
			oos:          WindowMetrics{SampleSize: 40, SharpeRatio: 2.0, ProfitFactor: 1.30},
			mc:           MonteCarloSummary{Iterations: 1000, P95MaxDrawdownPct: 8.0},
			wantApproved: false,
			wantSubstr:   "ضریب سودآوری",
		},
		{
			name:         "rejects SampleSize < 30",
			oos:          WindowMetrics{SampleSize: 29, SharpeRatio: 2.2, ProfitFactor: 2.0},
			mc:           MonteCarloSummary{Iterations: 1000, P95MaxDrawdownPct: 6.0},
			wantApproved: false,
			wantSubstr:   "کمتر از حداقل استاندارد",
		},
		{
			name:         "rejects MonteCarlo p95 Drawdown > 15%",
			oos:          WindowMetrics{SampleSize: 35, SharpeRatio: 2.0, ProfitFactor: 1.9},
			mc:           MonteCarloSummary{Iterations: 1000, P95MaxDrawdownPct: 15.01},
			wantApproved: false,
			wantSubstr:   "مونت‌کارلو",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gate := ApprovalGateResult{
				MinSharpe:          cfg.MinSharpeRatio,
				MinProfitFactor:    cfg.MinProfitFactor,
				MinSampleSize:      cfg.MinSampleSize,
				MaxMonteCarloP95DD: cfg.MaxMonteCarloP95DDPct,
				PassedSharpe:       tc.oos.SharpeRatio > cfg.MinSharpeRatio,
				PassedProfitFactor: tc.oos.ProfitFactor > cfg.MinProfitFactor,
				PassedSampleSize:   tc.oos.SampleSize >= cfg.MinSampleSize,
				PassedMonteCarloDD: tc.oos.SampleSize > 0 && tc.mc.P95MaxDrawdownPct <= cfg.MaxMonteCarloP95DDPct,
			}
			approved, reason := evaluateGate(gate, tc.oos, tc.mc)
			if approved != tc.wantApproved {
				t.Fatalf("approved=%v, want %v (reason=%s)", approved, tc.wantApproved, reason)
			}
			if !tc.wantApproved && !strings.Contains(reason, tc.wantSubstr) {
				t.Fatalf("expected reason to contain %q, got %q", tc.wantSubstr, reason)
			}
			if tc.wantApproved && reason != "" {
				t.Fatalf("expected empty rejection reason on approval, got %q", reason)
			}
		})
	}
}

func TestValidateAndSave_PersistsWalkForwardAndExplainFA(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	candles := makeOscillatingSeries(480, start)
	sym := models.Symbol{ID: 7, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}

	store := &memValStore{sym: &sym}
	ds := &memDataSvc{
		snap: &data.DataSnapshot{
			Symbol:     sym,
			Timeframe:  "1h",
			CapturedAt: start.Add(480 * time.Hour),
			Candles:    candles,
		},
	}

	svc := NewService(ds, store)
	resp, err := svc.ValidateAndSave(ctx, ValidateRequest{
		Symbol:     "SOLUSDT",
		Timeframe:  "1h",
		StrategyID: "donchian_breakout",
		Folds:      3,
	})
	if err != nil {
		t.Fatalf("ValidateAndSave failed: %v", err)
	}
	if len(resp.Results) != 1 || len(store.runs) != 1 {
		t.Fatalf("expected 1 result and 1 persisted run, got res=%d db=%d", len(resp.Results), len(store.runs))
	}

	res := resp.Results[0]
	if res.FoldsCount != 3 || len(res.Folds) != 3 {
		t.Fatalf("expected 3 walk-forward folds, got %d", len(res.Folds))
	}
	if res.MonteCarlo.Iterations != 1000 {
		t.Fatalf("expected 1000 Monte Carlo iterations, got %d", res.MonteCarlo.Iterations)
	}
	if res.ExplainFA.Summary == "" || res.ExplainFA.Sharpe == "" || res.ExplainFA.ProfitFactor == "" ||
		res.ExplainFA.Expectancy == "" || res.ExplainFA.MonteCarlo == "" || res.ExplainFA.Verdict == "" {
		t.Fatalf("expected complete ExplainFA fields, got %+v", res.ExplainFA)
	}

	views, err := svc.ListRuns(ctx, "SOLUSDT", "1h", "donchian_breakout", 10)
	if err != nil || len(views) != 1 || views[0].Result == nil {
		t.Fatalf("expected persisted run reloaded with parsed Result JSON, got len=%d err=%v", len(views), err)
	}
	if views[0].StrategyID != "donchian_breakout" || views[0].Result.ExplainFA.MonteCarlo == "" {
		t.Fatalf("unexpected persisted view: %+v", views[0])
	}
}

func TestEvalTargetAt_EnforcesPluggableRegimeAllowed(t *testing.T) {
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	candles := makeOscillatingSeries(30, start)
	// Last bar closes decisively above the 20-bar Donchian upper channel so donchian_breakout emits LONG.
	last := candles[len(candles)-1]
	candles[len(candles)-1].Close = last.Close + 25.0
	candles[len(candles)-1].High = candles[len(candles)-1].Close + 1.0

	sym := models.Symbol{ID: 1, ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	targets, err := resolveValidationTargets("donchian_breakout")
	if err != nil {
		t.Fatalf("resolveValidationTargets: %v", err)
	}
	cfg := DefaultConfig(models.AssetCrypto)

	pa := priceaction.AnalyzeDefault(candles, "1h")

	// Allowed regime (TRENDING_UP) emits trade signal.
	allowedBC := &precomputedBar{
		window:    candles,
		regimeRes: strategy.RegimeResult{Regime: strategy.RegimeTrendingUp, ATR: 1.5},
		pa:        pa,
	}
	dir, _, _, ok := evalTargetAt(sym, "1h", "4h", last.OpenTime, allowedBC, targets[0], cfg)
	if !ok || dir != strategy.DirectionLong {
		t.Fatalf("expected LONG trade in allowed regime TRENDING_UP, got ok=%v dir=%s", ok, dir)
	}

	// Disallowed regime (HIGH_VOLATILITY) must be rejected before simulation.
	blockedBC := &precomputedBar{
		window:    candles,
		regimeRes: strategy.RegimeResult{Regime: strategy.RegimeHighVolatility, ATR: 1.5},
		pa:        pa,
	}
	_, _, _, blockedOK := evalTargetAt(sym, "1h", "4h", last.OpenTime, blockedBC, targets[0], cfg)
	if blockedOK {
		t.Fatalf("expected out-of-regime signal in HIGH_VOLATILITY to be blocked by PluggableRegimeAllowed")
	}
}

func TestValidateAndSave_BoundsFoldsBetween3And8(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	candles := makeOscillatingSeries(600, start)
	sym := models.Symbol{ID: 7, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}

	cases := []struct {
		reqFolds  int
		wantFolds int
	}{
		{reqFolds: 1, wantFolds: 3},
		{reqFolds: 2, wantFolds: 3},
		{reqFolds: 5, wantFolds: 5},
		{reqFolds: 12, wantFolds: 8},
	}

	for _, tc := range cases {
		store := &memValStore{sym: &sym}
		ds := &memDataSvc{snap: &data.DataSnapshot{Symbol: sym, Timeframe: "1h", CapturedAt: start.Add(600 * time.Hour), Candles: candles}}
		svc := NewService(ds, store)

		resp, err := svc.ValidateAndSave(ctx, ValidateRequest{
			Symbol:     "SOLUSDT",
			Timeframe:  "1h",
			StrategyID: "donchian_breakout",
			Folds:      tc.reqFolds,
		})
		if err != nil {
			t.Fatalf("Folds=%d ValidateAndSave failed: %v", tc.reqFolds, err)
		}
		if len(resp.Results) != 1 || resp.Results[0].FoldsCount != tc.wantFolds || len(resp.Results[0].Folds) != tc.wantFolds {
			t.Fatalf("req.Folds=%d -> got FoldsCount=%d len(Folds)=%d, want %d", tc.reqFolds, resp.Results[0].FoldsCount, len(resp.Results[0].Folds), tc.wantFolds)
		}
		if store.runs[0].Folds != tc.wantFolds {
			t.Fatalf("req.Folds=%d -> persisted Folds=%d, want %d", tc.reqFolds, store.runs[0].Folds, tc.wantFolds)
		}
	}
}

func TestValidateStrategy_RequiresLiveTelemetry(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	candles := makeOscillatingSeries(480, start)
	sym := models.Symbol{ID: 1, ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}

	liveIDs := []string{"funding_oi_sentiment", "onchain_activity_spike", "macro_news_filter"}
	for _, id := range liveIDs {
		res, err := ValidateStrategy(ctx, sym, "1h", candles, nil, id, DefaultConfig(models.AssetCrypto))
		if err != nil {
			t.Fatalf("ValidateStrategy(%s) failed: %v", id, err)
		}
		if !res.RequiresLiveTelemetry {
			t.Fatalf("expected RequiresLiveTelemetry=true for %s", id)
		}
		if res.Status != StatusLivePaperRequired {
			t.Fatalf("expected Status=LIVE_PAPER_REQUIRED for %s, got %q", id, res.Status)
		}
		if res.ExplanationFA == "" || res.ExplainFA.Verdict == "" {
			t.Fatalf("expected non-empty Persian ExplanationFA for %s, got %+v", id, res)
		}
		if strings.Contains(res.RejectionReasonFA, "کمتر از حداقل استاندارد") || res.RejectionReasonFA != "" {
			t.Fatalf("expected live-telemetry strategy %s not to fail with oosSampleSize=0 rejection, got %q", id, res.RejectionReasonFA)
		}
	}
}

func TestSliceCandlesUpTo_ZeroLookaheadAndBenchmarksPassed(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	// 1. Verify sliceCandlesUpTo strictly excludes candles after cutoff.
	series := makeOscillatingSeries(40, start)
	cut := start.Add(19 * time.Hour)
	sliced := sliceCandlesUpTo(series, cut, 100)
	if len(sliced) != 20 {
		t.Fatalf("expected 20 candles <= cutoff, got %d", len(sliced))
	}
	if sliced[len(sliced)-1].OpenTime.After(cut) {
		t.Fatalf("lookahead violation: last candle %v > cutoff %v", sliced[len(sliced)-1].OpenTime, cut)
	}

	// 2. Verify ValidateAndSave passes time-aligned DXYCandles so macro_trend_bias generates OOS trades on EURUSD=X.
	n := 360
	eur := make([]models.Candle, n)
	dxy := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		ts := start.Add(time.Duration(i) * time.Hour)
		eurPrice := 1.12 - float64(i)*0.0002
		dxyPrice := 100.0 + float64(i)*0.05
		eur[i] = models.Candle{
			Timeframe: "1h", OpenTime: ts,
			Open: eurPrice + 0.0001, High: eurPrice + 0.0005, Low: eurPrice - 0.0005, Close: eurPrice, Volume: 1000,
		}
		dxy[i] = models.Candle{
			Timeframe: "1h", OpenTime: ts,
			Open: dxyPrice - 0.02, High: dxyPrice + 0.08, Low: dxyPrice - 0.08, Close: dxyPrice, Volume: 0,
		}
	}

	sym := models.Symbol{ID: 3, QueryName: "eurusd", DisplayName: "EUR/USD", ExchangePair: "EURUSD=X", AssetClass: models.AssetForex}
	store := &memValStore{sym: &sym}
	ds := &memDataSvc{
		snap: &data.DataSnapshot{
			Symbol:     sym,
			Timeframe:  "1h",
			CapturedAt: start.Add(time.Duration(n) * time.Hour),
			Candles:    eur,
			DXYCandles: dxy,
		},
	}
	resp, err := NewService(ds, store).ValidateAndSave(ctx, ValidateRequest{
		Symbol:     "EURUSD=X",
		Timeframe:  "1h",
		StrategyID: "macro_trend_bias",
		Folds:      3,
	})
	if err != nil {
		t.Fatalf("ValidateAndSave macro_trend_bias failed: %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].OutOfSample.SampleSize == 0 {
		t.Fatalf("expected macro_trend_bias to generate OOS trades with aligned DXYCandles, got %+v", resp.Results)
	}
}
