package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/models"
	"tradebot/internal/service"
	"tradebot/internal/strategy"
)

type stubDataService struct {
	snap *data.DataSnapshot
	err  error
}

func (s *stubDataService) GetSnapshot(_ context.Context, _, _ string) (*data.DataSnapshot, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.snap, nil
}

func TestAnalyzeEndpoint(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 65)
	for i := range candles {
		c := 100.0 + float64(i)*0.5
		candles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      c - 0.2,
			High:      c + 0.6,
			Low:       c - 0.6,
			Close:     c,
			Volume:    1500 + float64(i)*25,
		}
	}
	htf := candles[:20]

	t.Run("missing symbol returns 400", func(t *testing.T) {
		api := NewAPI(nil)
		api.SetDataService(&stubDataService{})
		rec := httptest.NewRecorder()
		api.Analyze(rec, httptest.NewRequest(http.MethodGet, "/api/analyze", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("invalid timeframe returns 400", func(t *testing.T) {
		api := NewAPI(nil)
		api.SetDataService(&stubDataService{})
		rec := httptest.NewRecorder()
		api.Analyze(rec, httptest.NewRequest(http.MethodGet, "/api/analyze?symbol=SOLUSDT&timeframe=7m", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("upstream error returns 502", func(t *testing.T) {
		api := NewAPI(nil)
		api.SetDataService(&stubDataService{err: fmt.Errorf("%w: binance timeout", service.ErrUpstream)})
		rec := httptest.NewRecorder()
		api.Analyze(rec, httptest.NewRequest(http.MethodGet, "/api/analyze?symbol=SOLUSDT&timeframe=1h", nil))
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
	})

	t.Run("crypto snapshot returns all 10 votes grouped by category", func(t *testing.T) {
		imb := 0.28
		sp := 6.5
		fund := -0.0007
		oi := 850000.0
		mc := 33000000000.0
		ath := 293.31

		api := NewAPI(nil)
		api.SetDataService(&stubDataService{
			snap: &data.DataSnapshot{
				Symbol:             models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
				Timeframe:          "1h",
				CapturedAt:         candles[len(candles)-1].OpenTime.Add(30 * time.Minute),
				Candles:            candles,
				HTFTimeframe:       "1d",
				HTFCandles:         htf,
				OrderBookImbalance: &imb,
				SpreadBps:          &sp,
				FundingRate:        &fund,
				OpenInterest:       &oi,
				Metrics:            &models.CoinMetrics{MarketCap: &mc, ATH: &ath},
			},
		})

		rec := httptest.NewRecorder()
		api.Analyze(rec, httptest.NewRequest(http.MethodGet, "/api/analyze?symbol=SOLUSDT&timeframe=1h", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var body AnalyzeResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if len(body.Votes) != 10 {
			t.Fatalf("expected 10 strategy votes, got %d", len(body.Votes))
		}
		if len(body.Categories[strategy.CategoryTechnical]) != 5 ||
			len(body.Categories[strategy.CategoryFundamental]) != 2 ||
			len(body.Categories[strategy.CategoryQuantitative]) != 2 ||
			len(body.Categories[strategy.CategoryOnChain]) != 1 {
			t.Fatalf("unexpected category breakdown: tech=%d fund=%d quant=%d onchain=%d",
				len(body.Categories[strategy.CategoryTechnical]),
				len(body.Categories[strategy.CategoryFundamental]),
				len(body.Categories[strategy.CategoryQuantitative]),
				len(body.Categories[strategy.CategoryOnChain]))
		}
		if body.Snapshot.CandleCount != len(candles) || body.Snapshot.FundingRate == nil || *body.Snapshot.FundingRate != fund {
			t.Fatalf("unexpected snapshot summary: %+v", body.Snapshot)
		}
		if body.Regime.Regime == "" || body.Consensus.TotalVotes != 10 {
			t.Fatalf("missing regime or consensus: regime=%+v consensus=%+v", body.Regime, body.Consensus)
		}
		for _, v := range body.Votes {
			if v.NameFA == "" || v.DescriptionFA == "" || v.ReasonFA == "" {
				t.Fatalf("strategy %q missing Persian explanation/metadata: %+v", v.StrategyID, v)
			}
			if v.Confidence < 0 || v.Confidence > 100 {
				t.Fatalf("strategy %q confidence out of 0..100: %v", v.StrategyID, v.Confidence)
			}
		}
	})
}
