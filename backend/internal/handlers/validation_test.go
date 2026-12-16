package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/models"
	"tradebot/internal/validation"
)

type stubValStore struct {
	runs []db.ValidationRun
}

func (s *stubValStore) FindSymbolByQuery(_ context.Context, _ string) (*models.Symbol, error) {
	return &models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}, nil
}
func (s *stubValStore) UpsertSymbol(_ context.Context, sym models.Symbol) (models.Symbol, error) {
	sym.ID = 1
	return sym, nil
}
func (s *stubValStore) InsertValidationRun(_ context.Context, run db.ValidationRun) (db.ValidationRun, error) {
	run.ID = int64(len(s.runs) + 1)
	run.CreatedAt = time.Now().UTC()
	s.runs = append(s.runs, run)
	return run, nil
}
func (s *stubValStore) ListValidationRuns(_ context.Context, _ int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error) {
	out := make([]db.ValidationRun, 0)
	for i := len(s.runs) - 1; i >= 0; i-- {
		r := s.runs[i]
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

func TestValidationEndpoints(t *testing.T) {
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 240)
	for i := range candles {
		p := 100.0 + float64(i%12)*0.8
		candles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      p - 0.3,
			High:      p + 0.9,
			Low:       p - 0.8,
			Close:     p,
			Volume:    1500,
		}
	}
	sym := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}

	t.Run("missing symbol returns 400 and unknown strategyId returns 400", func(t *testing.T) {
		api := NewAPI(nil)
		api.SetValidator(validation.NewService(&stubDataService{}, &stubValStore{}))

		rec1 := httptest.NewRecorder()
		api.Validate(rec1, httptest.NewRequest(http.MethodPost, "/api/validate", bytes.NewBufferString(`{}`)))
		if rec1.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec1.Code)
		}

		rec2 := httptest.NewRecorder()
		api.Validate(rec2, httptest.NewRequest(http.MethodPost, "/api/validate", bytes.NewBufferString(`{"symbol":"SOLUSDT","strategyId":"nonexistent"}`)))
		if rec2.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec2.Code)
		}
	})

	t.Run("POST /api/validate all strategies persists and GET /api/validation/runs retrieves reports", func(t *testing.T) {
		valStore := &stubValStore{}
		ds := &stubDataService{
			snap: &data.DataSnapshot{
				Symbol:     sym,
				Timeframe:  "1h",
				CapturedAt: start.Add(240 * time.Hour),
				Candles:    candles,
			},
		}
		api := NewAPI(nil)
		api.SetValidator(validation.NewService(ds, valStore))

		rec := httptest.NewRecorder()
		api.Validate(rec, httptest.NewRequest(http.MethodPost, "/api/validate", bytes.NewBufferString(`{"symbol":"SOLUSDT","timeframe":"1h"}`)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var vResp validation.ValidateResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &vResp); err != nil {
			t.Fatalf("decode ValidateResponse: %v", err)
		}
		if len(vResp.Results) != 10 || len(valStore.runs) != 10 {
			t.Fatalf("expected 10 validated strategies persisted, got results=%d stored=%d", len(vResp.Results), len(valStore.runs))
		}

		getRec := httptest.NewRecorder()
		api.ValidationRuns(getRec, httptest.NewRequest(http.MethodGet, "/api/validation/runs?symbol=SOLUSDT&timeframe=1h", nil))
		if getRec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, want 200 (body=%s)", getRec.Code, getRec.Body.String())
		}
		var listResp ValidationRunsResponse
		if err := json.Unmarshal(getRec.Body.Bytes(), &listResp); err != nil {
			t.Fatalf("decode ValidationRunsResponse: %v", err)
		}
		if len(listResp.Runs) != 10 || listResp.Runs[0].Result == nil || listResp.Runs[0].Result.ExplainFA.Summary == "" {
			t.Fatalf("expected 10 persisted validation reports with Result & ExplainFA, got len=%d", len(listResp.Runs))
		}
	})
}
