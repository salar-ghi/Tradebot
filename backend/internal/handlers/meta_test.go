package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/meta"
	"tradebot/internal/models"
	"tradebot/internal/strategy"
)

type stubMetaStore struct {
	runs  []db.ValidationRun
	stats map[string]models.StrategyStat
}

func (s *stubMetaStore) GetStrategyStat(_ context.Context, _ int64, _, strategyID, regime string) (*models.StrategyStat, error) {
	if st, ok := s.stats[strategyID+":"+regime]; ok {
		cp := st
		return &cp, nil
	}
	return nil, nil
}

func (s *stubMetaStore) ListValidationRuns(_ context.Context, _ int64, _, _ string, _ int) ([]db.ValidationRun, error) {
	return s.runs, nil
}

func TestMetaDecisionEndpoint(t *testing.T) {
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
	sym := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}

	api := NewAPI(nil)
	api.SetDataService(&stubDataService{
		snap: &data.DataSnapshot{
			Symbol:     sym,
			Timeframe:  "1h",
			CapturedAt: base.Add(45 * time.Hour),
			Candles:    candles,
		},
	})
	api.SetMetaSelector(meta.NewSelector(&stubMetaStore{
		runs: []db.ValidationRun{{
			ID: 1, SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout",
			OOSSharpe: 2.1, OOSProfitFactor: 1.75, MonteCarloP95Drawdown: 9.0, Approved: true,
		}},
		stats: map[string]models.StrategyStat{
			"donchian_breakout:" + string(strategy.RegimeTrendingUp): {
				SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: string(strategy.RegimeTrendingUp),
				SampleSize: 20, ExpectancyR: 0.42, IsEnabled: true,
			},
		},
	}))

	rec := httptest.NewRecorder()
	api.MetaDecision(rec, httptest.NewRequest(http.MethodGet, "/api/meta/decision?symbol=SOLUSDT&timeframe=1h", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}

	var dec meta.ConsensusDecision
	if err := json.Unmarshal(rec.Body.Bytes(), &dec); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if dec.Decision != meta.DecisionLong || dec.WinningStrategyID != "donchian_breakout" || dec.TrustedCount != 1 || dec.DisabledCount != 9 {
		t.Fatalf("unexpected meta consensus: %+v", dec)
	}
}
