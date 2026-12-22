package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tradebot/internal/engine"
	"tradebot/internal/models"
)

type stubAnalyticsStore struct {
	sym  *models.Symbol
	resp models.EdgeBreakdownResponse
}

func (s *stubAnalyticsStore) FindSymbolByQuery(_ context.Context, _ string) (*models.Symbol, error) {
	return s.sym, nil
}

func (s *stubAnalyticsStore) GetEdgeBreakdown(_ context.Context, _ int64, symbolLabel string) (models.EdgeBreakdownResponse, error) {
	r := s.resp
	r.Symbol = symbolLabel
	return r, nil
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
