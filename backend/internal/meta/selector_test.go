package meta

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

type stubMetaStore struct {
	runs  []db.ValidationRun
	stats map[string]models.StrategyStat
}

func (s *stubMetaStore) GetStrategyStat(_ context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyStat, error) {
	key := strategyID + ":" + regime
	if st, ok := s.stats[key]; ok {
		cp := st
		return &cp, nil
	}
	return nil, nil
}

func (s *stubMetaStore) ListValidationRuns(_ context.Context, _ int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error) {
	out := make([]db.ValidationRun, 0)
	for _, r := range s.runs {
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

func makeTrendBreakoutCandles(start time.Time) []models.Candle {
	out := make([]models.Candle, 0, 75)
	for i := 0; i < 60; i++ {
		p := 100.0
		if i%2 == 0 {
			p = 100.1
		}
		out = append(out, models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      100.0,
			High:      100.4,
			Low:       99.6,
			Close:     p,
			Volume:    1000,
		})
	}
	for i := 0; i < 15; i++ {
		c := 101.0 + float64(i)*2.0
		out = append(out, models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(60+i) * time.Hour),
			Open:      c - 0.8,
			High:      c + 1.0,
			Low:       c - 1.0,
			Close:     c,
			Volume:    3000,
		})
	}
	return out
}

func TestMetaSelector_StrictGatingAndWeightedConsensus(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := makeTrendBreakoutCandles(base)
	sym := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	snap := &data.DataSnapshot{
		Symbol:     sym,
		Timeframe:  "1h",
		CapturedAt: base.Add(75 * time.Hour),
		Candles:    candles,
	}
	pa := priceaction.AnalyzeDefault(candles, "1h")
	reg := strategy.RegimeResult{Regime: strategy.RegimeTrendingUp, ADX: 30, ATR: 2.0}

	// Only ema_cross and donchian_breakout are Approved in ValidationRuns; rsi_mean_reversion was rejected; others missing.
	// In StrategyStats for TRENDING_UP: donchian_breakout passes (0.42R >= 0.15R), ema_cross fails (0.05R < 0.15R).
	store := &stubMetaStore{
		runs: []db.ValidationRun{
			{
				ID:                    1,
				SymbolID:              1,
				Timeframe:             "1h",
				StrategyID:            "donchian_breakout",
				OOSSharpe:             2.1,
				OOSProfitFactor:       1.85,
				MonteCarloP95Drawdown: 9.4,
				Approved:              true,
			},
			{
				ID:                    2,
				SymbolID:              1,
				Timeframe:             "1h",
				StrategyID:            "ema_cross",
				OOSSharpe:             1.7,
				OOSProfitFactor:       1.5,
				MonteCarloP95Drawdown: 11.2,
				Approved:              true,
			},
			{
				ID:                3,
				SymbolID:          1,
				Timeframe:         "1h",
				StrategyID:        "rsi_mean_reversion",
				OOSSharpe:         0.8,
				OOSProfitFactor:   1.05,
				Approved:          false,
				RejectionReasonFA: "نسبت شارپ کمتر از 1.5",
			},
		},
		stats: map[string]models.StrategyStat{
			"donchian_breakout:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
				SampleSize: 25, ExpectancyR: 0.42, IsEnabled: true,
			},
			"ema_cross:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "ema_cross", Regime: "TRENDING_UP",
				SampleSize: 22, ExpectancyR: 0.05, IsEnabled: true,
			},
		},
	}

	sel := NewSelector(store)
	dec, err := sel.Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}

	if dec.Decision != DecisionLong {
		t.Fatalf("expected ConsensusDecision LONG from trusted donchian_breakout, got %+v", dec)
	}
	if dec.TrustedCount != 1 || dec.WinningStrategyID != "donchian_breakout" {
		t.Fatalf("expected 1 trusted strategy (donchian_breakout), got trusted=%v winner=%s", dec.TrustedStrategies, dec.WinningStrategyID)
	}
	if dec.Confidence <= 0 || dec.Confidence > 100 || dec.StopLoss >= dec.Entry || dec.TakeProfit <= dec.Entry {
		t.Fatalf("expected valid LONG bounds & 0..100 confidence, got %+v", dec)
	}

	// Verify ema_cross and rsi_mean_reversion are explicitly disabled with Persian rationale.
	var sawEMADisabled, sawRSIDisabled bool
	for _, sd := range dec.Strategies {
		if sd.StrategyID == "ema_cross" {
			if sd.Status != StatusDisabled || !strings.Contains(sd.ReasonFA, "0.15R") {
				t.Fatalf("expected ema_cross disabled for Expectancy < 0.15R, got %+v", sd)
			}
			sawEMADisabled = true
		}
		if sd.StrategyID == "rsi_mean_reversion" {
			if sd.Status != StatusDisabled || !strings.Contains(sd.ReasonFA, "رد شده") {
				t.Fatalf("expected rsi_mean_reversion disabled for failed validation, got %+v", sd)
			}
			sawRSIDisabled = true
		}
	}
	if !sawEMADisabled || !sawRSIDisabled {
		t.Fatalf("missing disabled assertions in strategy list")
	}

	// Verify Regime mismatch disables donchian_breakout when market switches to HIGH_VOLATILITY (not in its AllowedRegimes).
	highVolDec, err := sel.Evaluate(ctx, snap, &pa, strategy.RegimeResult{Regime: strategy.RegimeHighVolatility, ATR: 3.0})
	if err != nil {
		t.Fatalf("Evaluate high-vol failed: %v", err)
	}
	if highVolDec.Decision != DecisionNoTrade || highVolDec.TrustedCount != 0 {
		t.Fatalf("expected NO_TRADE in HIGH_VOLATILITY when approved strategies mismatch regime, got %+v", highVolDec)
	}
}

func TestMetaSelector_ColdStartProvisionalAndMinSampleEnforcement(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := makeTrendBreakoutCandles(base)
	sym := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	snap := &data.DataSnapshot{
		Symbol:     sym,
		Timeframe:  "1h",
		CapturedAt: base.Add(75 * time.Hour),
		Candles:    candles,
	}
	pa := priceaction.AnalyzeDefault(candles, "1h")
	reg := strategy.RegimeResult{Regime: strategy.RegimeTrendingUp, ADX: 30, ATR: 2.0}

	approvedRun := db.ValidationRun{
		ID:                    1,
		SymbolID:              1,
		Timeframe:             "1h",
		StrategyID:            "donchian_breakout",
		OOSSharpe:             2.1,
		OOSProfitFactor:       1.85,
		MonteCarloP95Drawdown: 9.0,
		Approved:              true,
	}

	// 1. Fresh DB (no StrategyStats rows): Approved + Regime match => TRUSTED with Provisional=true (0.5x weight).
	freshStore := &stubMetaStore{
		runs:  []db.ValidationRun{approvedRun},
		stats: map[string]models.StrategyStat{},
	}
	freshDec, err := NewSelector(freshStore).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("fresh DB Evaluate failed: %v", err)
	}
	if freshDec.Decision != DecisionLong || freshDec.TrustedCount != 1 {
		t.Fatalf("expected cold-start TRUSTED LONG decision instead of NO_TRADE, got %+v", freshDec)
	}
	var freshSD *StrategyDecision
	for i := range freshDec.Strategies {
		if freshDec.Strategies[i].StrategyID == "donchian_breakout" {
			freshSD = &freshDec.Strategies[i]
			break
		}
	}
	if freshSD == nil || !freshSD.Provisional || freshSD.Status != StatusTrusted || freshSD.Weight <= 0 {
		t.Fatalf("expected provisional trusted donchian_breakout on empty stats, got %+v", freshSD)
	}

	// 2. Partial history (< 10 trades) with IsEnabled=true: still Provisional=true and 0.5x weight.
	partialStore := &stubMetaStore{
		runs: []db.ValidationRun{approvedRun},
		stats: map[string]models.StrategyStat{
			"donchian_breakout:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
				SampleSize: 7, ExpectancyR: 0.05, IsEnabled: true,
			},
		},
	}
	partialDec, err := NewSelector(partialStore).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("partial stats Evaluate failed: %v", err)
	}
	if partialDec.Decision != DecisionLong || partialDec.TrustedCount != 1 {
		t.Fatalf("expected provisional TRUSTED LONG with <10 enabled trades, got %+v", partialDec)
	}

	// 2b. Manual disable (IsEnabled=false) must stay DISABLED even when SampleSize < 10.
	manuallyDisabledStore := &stubMetaStore{
		runs: []db.ValidationRun{approvedRun},
		stats: map[string]models.StrategyStat{
			"donchian_breakout:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
				SampleSize: 5, ExpectancyR: 0.30, IsEnabled: false,
			},
		},
	}
	manualDec, err := NewSelector(manuallyDisabledStore).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("manual disable Evaluate failed: %v", err)
	}
	if manualDec.Decision != DecisionNoTrade || manualDec.TrustedCount != 0 {
		t.Fatalf("expected DISABLED / NO_TRADE when IsEnabled=false even with SampleSize < 10, got %+v", manualDec)
	}

	// Compare exact 0.5x provisional weight against proven SampleSize=10 at baseline ExpectancyR=0.15 (expFactor=1.0).
	baselineProvenStore := &stubMetaStore{
		runs: []db.ValidationRun{approvedRun},
		stats: map[string]models.StrategyStat{
			"donchian_breakout:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
				SampleSize: 10, ExpectancyR: 0.15, IsEnabled: true,
			},
		},
	}
	provenDec, err := NewSelector(baselineProvenStore).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("proven Evaluate failed: %v", err)
	}
	var provenSD *StrategyDecision
	for i := range provenDec.Strategies {
		if provenDec.Strategies[i].StrategyID == "donchian_breakout" {
			provenSD = &provenDec.Strategies[i]
			break
		}
	}
	if provenSD == nil || provenSD.Provisional || provenSD.Status != StatusTrusted {
		t.Fatalf("expected non-provisional trusted donchian_breakout at SampleSize=10 ExpR=0.15, got %+v", provenSD)
	}
	if freshSD.Weight != round2(provenSD.Weight*0.5) {
		t.Fatalf("expected provisional weight %.2f to equal 0.5x proven weight %.2f", freshSD.Weight, provenSD.Weight)
	}

	// 3. Once SampleSize >= 10 with ExpectancyR < 0.15, enforce ExpectancyR >= 0.15 -> DISABLED / NO_TRADE.
	poorProvenStore := &stubMetaStore{
		runs: []db.ValidationRun{approvedRun},
		stats: map[string]models.StrategyStat{
			"donchian_breakout:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: "TRENDING_UP",
				SampleSize: 10, ExpectancyR: 0.10, IsEnabled: true,
			},
		},
	}
	poorDec, err := NewSelector(poorProvenStore).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("poor proven Evaluate failed: %v", err)
	}
	if poorDec.Decision != DecisionNoTrade || poorDec.TrustedCount != 0 {
		t.Fatalf("expected DISABLED / NO_TRADE when SampleSize >= 10 and ExpectancyR < 0.15, got %+v", poorDec)
	}
}

func TestMetaSelector_LivePaperRequiredStrategies(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := makeTrendBreakoutCandles(base)
	sym := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	snap := &data.DataSnapshot{
		Symbol:     sym,
		Timeframe:  "1h",
		CapturedAt: base.Add(75 * time.Hour),
		Candles:    candles,
	}
	pa := priceaction.AnalyzeDefault(candles, "1h")
	reg := strategy.RegimeResult{Regime: strategy.RegimeTrendingUp, ADX: 30, ATR: 2.0}

	liveRun := db.ValidationRun{
		ID:         99,
		SymbolID:   1,
		Timeframe:  "1h",
		StrategyID: "funding_oi_sentiment",
		Approved:   false,
		ResultJSON: `{"status":"LIVE_PAPER_REQUIRED","requiresLiveTelemetry":true}`,
	}

	findSD := func(dec ConsensusDecision, id string) *StrategyDecision {
		for i := range dec.Strategies {
			if dec.Strategies[i].StrategyID == id {
				return &dec.Strategies[i]
			}
		}
		return nil
	}

	// 1. SampleSize < 10 (empty stats) => TRUSTED, Provisional=true, LivePaperRequired=true, 0.5x weight.
	decCold, err := NewSelector(&stubMetaStore{runs: []db.ValidationRun{liveRun}, stats: map[string]models.StrategyStat{}}).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("cold LIVE_PAPER_REQUIRED Evaluate failed: %v", err)
	}
	sdCold := findSD(decCold, "funding_oi_sentiment")
	if sdCold == nil || sdCold.Status != StatusTrusted || !sdCold.Provisional || !sdCold.LivePaperRequired || sdCold.Weight <= 0 {
		t.Fatalf("expected TRUSTED provisional LIVE_PAPER_REQUIRED on cold start, got %+v", sdCold)
	}

	// 2. SampleSize < 10 with IsEnabled=false => stays DISABLED.
	decManualOff, err := NewSelector(&stubMetaStore{
		runs: []db.ValidationRun{liveRun},
		stats: map[string]models.StrategyStat{
			"funding_oi_sentiment:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "funding_oi_sentiment", Regime: "TRENDING_UP",
				SampleSize: 4, ExpectancyR: 0.40, IsEnabled: false,
			},
		},
	}).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("manual off LIVE_PAPER_REQUIRED Evaluate failed: %v", err)
	}
	sdOff := findSD(decManualOff, "funding_oi_sentiment")
	if sdOff == nil || sdOff.Status != StatusDisabled {
		t.Fatalf("expected DISABLED when manually disabled even with SampleSize < 10, got %+v", sdOff)
	}

	// 3. SampleSize >= 10 with ExpectancyR < 0.15 => DISABLED.
	decPoor, err := NewSelector(&stubMetaStore{
		runs: []db.ValidationRun{liveRun},
		stats: map[string]models.StrategyStat{
			"funding_oi_sentiment:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "funding_oi_sentiment", Regime: "TRENDING_UP",
				SampleSize: 10, ExpectancyR: 0.10, IsEnabled: true,
			},
		},
	}).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("poor LIVE_PAPER_REQUIRED Evaluate failed: %v", err)
	}
	sdPoor := findSD(decPoor, "funding_oi_sentiment")
	if sdPoor == nil || sdPoor.Status != StatusDisabled {
		t.Fatalf("expected DISABLED when SampleSize >= 10 and ExpectancyR < 0.15, got %+v", sdPoor)
	}

	// 4. SampleSize >= 10 with ExpectancyR >= 0.15 and IsEnabled=true => TRUSTED, non-provisional.
	decGood, err := NewSelector(&stubMetaStore{
		runs: []db.ValidationRun{liveRun},
		stats: map[string]models.StrategyStat{
			"funding_oi_sentiment:TRENDING_UP": {
				SymbolID: 1, Timeframe: "1h", StrategyID: "funding_oi_sentiment", Regime: "TRENDING_UP",
				SampleSize: 12, ExpectancyR: 0.25, IsEnabled: true,
			},
		},
	}).Evaluate(ctx, snap, &pa, reg)
	if err != nil {
		t.Fatalf("good LIVE_PAPER_REQUIRED Evaluate failed: %v", err)
	}
	sdGood := findSD(decGood, "funding_oi_sentiment")
	if sdGood == nil || sdGood.Status != StatusTrusted || sdGood.Provisional || !sdGood.LivePaperRequired {
		t.Fatalf("expected non-provisional TRUSTED LIVE_PAPER_REQUIRED when ExpectancyR >= 0.15, got %+v", sdGood)
	}
}
