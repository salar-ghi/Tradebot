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
