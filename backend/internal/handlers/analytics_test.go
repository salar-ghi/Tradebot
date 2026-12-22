package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tradebot/internal/engine"
	"tradebot/internal/models"
)

type stubAnalyticsStore struct {
	sym    *models.Symbol
	resp   models.EdgeBreakdownResponse
	events []models.StrategyLifecycleEvent
	preds  []models.Prediction
}

func (s *stubAnalyticsStore) FindSymbolByQuery(_ context.Context, _ string) (*models.Symbol, error) {
	return s.sym, nil
}

func (s *stubAnalyticsStore) GetEdgeBreakdown(_ context.Context, _ int64, symbolLabel string) (models.EdgeBreakdownResponse, error) {
	r := s.resp
	r.Symbol = symbolLabel
	return r, nil
}

func (s *stubAnalyticsStore) ListLifecycleEvents(_ context.Context, _ int64, _, _ string, _ int) ([]models.StrategyLifecycleEvent, error) {
	return s.events, nil
}

func (s *stubAnalyticsStore) ListResolvedPredictionsForExport(_ context.Context, _ int64) ([]models.Prediction, error) {
	return s.preds, nil
}

type stubSchedulerRunner struct {
	resp *engine.RevalidateAllResponse
}

func (s *stubSchedulerRunner) RevalidateAll(_ context.Context) (*engine.RevalidateAllResponse, error) {
	return s.resp, nil
}

func TestEdgeBreakdownAndRevalidateEndpoints(t *testing.T) {
	t.Run("503 when analytics or scheduler not initialized", func(t *testing.T) {
		api := NewAPI(nil)
		rec1 := httptest.NewRecorder()
		api.EdgeBreakdown(rec1, httptest.NewRequest(http.MethodGet, "/api/analytics/edge-breakdown", nil))
		if rec1.Code != http.StatusServiceUnavailable {
			t.Fatalf("EdgeBreakdown status = %d, want 503", rec1.Code)
		}

		rec2 := httptest.NewRecorder()
		api.BotRevalidateAll(rec2, httptest.NewRequest(http.MethodPost, "/api/bot/revalidate-all", nil))
		if rec2.Code != http.StatusServiceUnavailable {
			t.Fatalf("BotRevalidateAll status = %d, want 503", rec2.Code)
		}

		rec3 := httptest.NewRecorder()
		api.ExportFeaturesCSV(rec3, httptest.NewRequest(http.MethodGet, "/api/analytics/export-features.csv", nil))
		if rec3.Code != http.StatusServiceUnavailable {
			t.Fatalf("ExportFeaturesCSV status = %d, want 503", rec3.Code)
		}

		rec4 := httptest.NewRecorder()
		api.BotLifecycleEvents(rec4, httptest.NewRequest(http.MethodGet, "/api/bot/lifecycle-events", nil))
		if rec4.Code != http.StatusServiceUnavailable {
			t.Fatalf("BotLifecycleEvents status = %d, want 503", rec4.Code)
		}
	})

	t.Run("GET /api/analytics/edge-breakdown filters by symbol and validates input", func(t *testing.T) {
		api := NewAPI(nil)
		api.SetAnalyticsStore(&stubAnalyticsStore{
			sym: &models.Symbol{ID: 1, ExchangePair: "SOLUSDT"},
			resp: models.EdgeBreakdownResponse{
				TotalSamples: 5,
				BySession:    []models.EdgeBucket{{Key: "NY", SampleSize: 3, WinRate: 0.67, ExpectancyR: 0.8}},
				ByRegime:     []models.EdgeBucket{{Key: "TRENDING_UP", SampleSize: 5, WinRate: 0.6, ExpectancyR: 0.5}},
				ByStrategy:   []models.EdgeBucket{{Key: "donchian_breakout", SampleSize: 5, WinRate: 0.6, ExpectancyR: 0.5}},
			},
		})

		badRec := httptest.NewRecorder()
		api.EdgeBreakdown(badRec, httptest.NewRequest(http.MethodGet, "/api/analytics/edge-breakdown?symbol=!!!", nil))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("bad symbol status = %d, want 400", badRec.Code)
		}

		okRec := httptest.NewRecorder()
		api.EdgeBreakdown(okRec, httptest.NewRequest(http.MethodGet, "/api/analytics/edge-breakdown?symbol=SOLUSDT", nil))
		if okRec.Code != http.StatusOK {
			t.Fatalf("ok status = %d, want 200 (body=%s)", okRec.Code, okRec.Body.String())
		}
		var body models.EdgeBreakdownResponse
		if err := json.Unmarshal(okRec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if body.Symbol != "SOLUSDT" || body.TotalSamples != 5 || len(body.BySession) != 1 || body.BySession[0].Key != "NY" {
			t.Fatalf("unexpected edge breakdown payload: %+v", body)
		}
	})

	t.Run("GET /api/analytics/export-features.csv flattens FeaturesJSON and target label", func(t *testing.T) {
		winR, lossR := 2.4, -1.0
		t0 := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
		t1 := t0.Add(3 * time.Hour)
		api := NewAPI(nil)
		api.SetAnalyticsStore(&stubAnalyticsStore{
			sym: &models.Symbol{ID: 1, ExchangePair: "SOLUSDT"},
			preds: []models.Prediction{
				{
					ID: 11, ExchangePair: "SOLUSDT", Timeframe: "1h", StrategyID: "donchian_breakout",
					Regime: "TRENDING_UP", Direction: "LONG", EntryPrice: 100, StopLoss: 95, TakeProfit: 112,
					ExpectedRR: 2.4, Confidence: 78, Status: "WIN", ActualR: &winR,
					FeaturesJSON: `{"regime":"TRENDING_UP","adx14":28.5,"atrPct":62.0,"rsi14":58.2,"volumeZScore":1.4,"htfBias":"bullish","dxyTrend":"bearish","btcCorr":0.82,"fundingRate":0.0001,"utcHour":14,"dayOfWeek":2,"session":"NY"}`,
					CreatedAt:    t0, ResolvedAt: &t1,
				},
				{
					ID: 12, ExchangePair: "SOLUSDT", Timeframe: "1h", StrategyID: "ema_cross",
					Regime: "RANGING", Direction: "SHORT", EntryPrice: 102, StopLoss: 105, TakeProfit: 96,
					ExpectedRR: 2.0, Confidence: 66, Status: "LOSS", ActualR: &lossR,
					FeaturesJSON: `{}`,
					CreatedAt:    time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC), ResolvedAt: &t1,
				},
				{
					ID: 13, ExchangePair: "SOLUSDT", Timeframe: "1h", StrategyID: "ema_cross", Status: "EXPIRED", CreatedAt: t0,
				},
			},
		})

		rec := httptest.NewRecorder()
		api.ExportFeaturesCSV(rec, httptest.NewRequest(http.MethodGet, "/api/analytics/export-features.csv?symbol=SOLUSDT", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("CSV status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
			t.Fatalf("unexpected Content-Type: %q", ct)
		}
		records, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
		if err != nil {
			t.Fatalf("parse CSV: %v", err)
		}
		// Header + 2 WIN/LOSS rows (EXPIRED skipped).
		if len(records) != 3 {
			t.Fatalf("expected header + 2 rows, got %d rows: %#v", len(records), records)
		}
		lastCol := len(records[0]) - 1
		if records[0][lastCol] != "target" || records[1][lastCol] != "1" || records[2][lastCol] != "0" {
			t.Fatalf("unexpected target column values: header=%s row1=%s row2=%s", records[0][lastCol], records[1][lastCol], records[2][lastCol])
		}
		if records[1][11] != "28.5" || records[1][21] != "NY" || records[2][21] != "LONDON" {
			t.Fatalf("unexpected flattened feature values: row1=%v row2=%v", records[1], records[2])
		}
	})

	t.Run("GET /api/bot/lifecycle-events returns transitions", func(t *testing.T) {
		api := NewAPI(nil)
		api.SetAnalyticsStore(&stubAnalyticsStore{
			sym: &models.Symbol{ID: 1, ExchangePair: "SOLUSDT"},
			events: []models.StrategyLifecycleEvent{{
				ID: 1, SymbolID: 1, ExchangePair: "SOLUSDT", Timeframe: "1h", StrategyID: "ema_cross",
				Regime: "TRENDING_UP", FromState: models.LifecycleActive, ToState: models.LifecycleQuarantined,
				Reason: "auto-quarantine: rolling 20-trade ExpectancyR -0.15R < 0.00R",
			}},
		})
		rec := httptest.NewRecorder()
		api.BotLifecycleEvents(rec, httptest.NewRequest(http.MethodGet, "/api/bot/lifecycle-events?symbol=SOLUSDT&limit=10", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var out LifecycleEventsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(out.Events) != 1 || out.Events[0].ToState != models.LifecycleQuarantined {
			t.Fatalf("unexpected lifecycle events payload: %+v", out)
		}
	})

	t.Run("POST /api/bot/revalidate-all runs scheduler and returns transitions", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
		api := NewAPI(nil)
		api.SetScheduler(&stubSchedulerRunner{
			resp: &engine.RevalidateAllResponse{
				StartedAt:        now,
				FinishedAt:       now.Add(2 * time.Second),
				SymbolsRefreshed: 5,
				ValidationsRun:   80,
				ApprovedCount:    12,
				Transitions: []models.StrategyLifecycleEvent{{
					StrategyID: "donchian_breakout",
					FromState:  models.LifecycleProvisional,
					ToState:    models.LifecycleActive,
				}},
			},
		})

		rec := httptest.NewRecorder()
		api.BotRevalidateAll(rec, httptest.NewRequest(http.MethodPost, "/api/bot/revalidate-all", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		var out engine.RevalidateAllResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out.SymbolsRefreshed != 5 || out.ValidationsRun != 80 || len(out.Transitions) != 1 || out.Transitions[0].ToState != models.LifecycleActive {
			t.Fatalf("unexpected revalidate-all response: %+v", out)
		}
	})
}
