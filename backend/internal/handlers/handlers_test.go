package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"tradebot/internal/db"
	"tradebot/internal/engine"
	"tradebot/internal/market"
	"tradebot/internal/models"
	"tradebot/internal/risk"
	"tradebot/internal/service"
)

type stubStore struct {
	findErr error
	sym     *models.Symbol
	candles []models.Candle
	runs    []models.BacktestRun
	stats   []models.StrategyStat
}

func (s *stubStore) FindSymbolByQuery(_ context.Context, _ string) (*models.Symbol, error) {
	if s.findErr != nil {
		return nil, s.findErr
	}
	return s.sym, nil
}
func (s *stubStore) UpsertSymbol(_ context.Context, sym models.Symbol) (models.Symbol, error) {
	sym.ID = 1
	return sym, nil
}
func (s *stubStore) CountCandles(_ context.Context, _ int64, _ string) (int, error) {
	return len(s.candles), nil
}
func (s *stubStore) GetCandles(_ context.Context, _ int64, _ string) ([]models.Candle, error) {
	return s.candles, nil
}
func (s *stubStore) GetDatasetMeta(_ context.Context, _ int64, _ string) (*models.DatasetMeta, error) {
	return nil, nil
}
func (s *stubStore) ReplaceCandles(_ context.Context, _ int64, _ string, _ []models.Candle, _ string) error {
	return nil
}
func (s *stubStore) ListCachedSymbols(_ context.Context) ([]models.SymbolSummary, error) {
	return nil, s.findErr
}
func (s *stubStore) InsertBacktestRun(_ context.Context, run models.BacktestRun) (models.BacktestRun, error) {
	run.ID = int64(len(s.runs) + 1)
	s.runs = append(s.runs, run)
	return run, nil
}
func (s *stubStore) UpsertStrategyStat(_ context.Context, st models.StrategyStat) (models.StrategyStat, error) {
	st.ID = int64(len(s.stats) + 1)
	s.stats = append(s.stats, st)
	return st, nil
}
func (s *stubStore) ListBacktestRuns(_ context.Context, _ int64, _, _ string, _ int) ([]models.BacktestRun, error) {
	return s.runs, nil
}
func (s *stubStore) ListStrategyStats(_ context.Context, _ int64, _, _ string) ([]models.StrategyStat, error) {
	return s.stats, nil
}
func (s *stubStore) GetDatasetPriceStats(_ context.Context, _ int64) (*models.DatasetPriceStats, error) {
	stats := &models.DatasetPriceStats{CandleCount: len(s.candles)}
	var latest time.Time
	for _, c := range s.candles {
		if stats.High == nil || c.High > *stats.High {
			v := c.High
			stats.High = &v
		}
		if stats.Low == nil || c.Low < *stats.Low {
			v := c.Low
			stats.Low = &v
		}
		if latest.IsZero() || !c.OpenTime.Before(latest) {
			latest = c.OpenTime
			v := c.Close
			stats.LatestClose = &v
		}
	}
	return stats, nil
}
func (s *stubStore) OpenPaperTrade(_ context.Context, _ models.Trade) (int64, error) {
	return 1, nil
}
func (s *stubStore) ClosePaperTrade(_ context.Context, _ int64, _, _, _, _, _ float64, _ time.Time) error {
	return nil
}
func (s *stubStore) ListOpenPaperTrades(_ context.Context) ([]models.OpenPaperTrade, error) {
	return []models.OpenPaperTrade{}, nil
}
func (s *stubStore) GetPaperPnLSummary(_ context.Context, _ time.Time) (float64, float64, error) {
	return 0, 0, nil
}
func (s *stubStore) InsertPrediction(_ context.Context, p models.Prediction) (models.Prediction, error) {
	p.ID = 1
	return p, nil
}
func (s *stubStore) ResolvePrediction(_ context.Context, _ int64, _ string, _, _, _ float64, _ time.Time) error {
	return nil
}
func (s *stubStore) ListPendingPredictions(_ context.Context) ([]models.Prediction, error) {
	return []models.Prediction{}, nil
}
func (s *stubStore) ListPredictions(_ context.Context, _ int64, _, _, _ string, _ int) ([]models.Prediction, error) {
	return []models.Prediction{}, nil
}
func (s *stubStore) ListResolvedPredictionsWindow(_ context.Context, _ int64, _, _, _ string, _ int) ([]models.Prediction, error) {
	return []models.Prediction{}, nil
}
func (s *stubStore) GetStrategyStat(_ context.Context, _ int64, _, _, _ string) (*models.StrategyStat, error) {
	return nil, nil
}
func (s *stubStore) ListValidationRuns(_ context.Context, _ int64, _, _ string, _ int) ([]db.ValidationRun, error) {
	return []db.ValidationRun{}, nil
}

type stubBinance struct {
	valid bool
	err   error
}

func (b *stubBinance) ValidatePair(_ context.Context, _ string) (bool, error) {
	return b.valid, b.err
}
func (b *stubBinance) FetchHistory(_ context.Context, _, _ string) ([]models.Candle, error) {
	return nil, b.err
}

type stubYahoo struct {
	err error
}

func (y *stubYahoo) FetchHistory(_ context.Context, _, _ string) ([]models.Candle, error) {
	return nil, y.err
}

func TestHistoryStatusCodes(t *testing.T) {
	tests := []struct {
		name       string
		url        string
		store      *stubStore
		binance    *stubBinance
		yahoo      *stubYahoo
		wantStatus int
	}{
		{
			name:       "missing symbol returns 400",
			url:        "/api/history?timeframe=1d",
			store:      &stubStore{},
			binance:    &stubBinance{},
			yahoo:      &stubYahoo{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unsupported timeframe returns 400",
			url:        "/api/history?symbol=SOLUSDT&timeframe=2h",
			store:      &stubStore{},
			binance:    &stubBinance{},
			yahoo:      &stubYahoo{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unavailable symbol returns 400",
			url:        "/api/history?symbol=NOPE&timeframe=1d",
			store:      &stubStore{},
			binance:    &stubBinance{valid: false},
			yahoo:      &stubYahoo{},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "upstream yahoo error returns 502",
			url:        "/api/history?symbol=GC=F&timeframe=1d",
			store:      &stubStore{},
			binance:    &stubBinance{},
			yahoo:      &stubYahoo{err: errors.New("yahoo 503")},
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "database error returns 500",
			url:        "/api/history?symbol=SOLUSDT&timeframe=1d",
			store:      &stubStore{findErr: errors.New("mssql down")},
			binance:    &stubBinance{},
			yahoo:      &stubYahoo{},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "cached hit returns 200",
			url:  "/api/history?symbol=SOLUSDT&timeframe=1d",
			store: &stubStore{
				sym: &models.Symbol{ID: 1, ExchangePair: "SOLUSDT", DisplayName: "سولانا"},
				candles: []models.Candle{
					{Timeframe: "1d", OpenTime: time.Unix(1700000000, 0).UTC(), Open: 1, High: 2, Low: 1, Close: 2, Volume: 10},
				},
			},
			binance:    &stubBinance{},
			yahoo:      &stubYahoo{},
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := service.NewHistoryServiceWithDeps(tc.store, tc.binance, tc.yahoo)
			api := NewAPI(svc)
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			rec := httptest.NewRecorder()

			api.History(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("expected valid JSON response, got %q (%v)", rec.Body.String(), err)
			}
		})
	}
}

func TestPriceActionEndpoint(t *testing.T) {
	t.Run("missing symbol returns 400", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		req := httptest.NewRequest(http.MethodGet, "/api/price-action", nil)
		rec := httptest.NewRecorder()
		api.PriceAction(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("invalid lookback returns 400", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		req := httptest.NewRequest(http.MethodGet, "/api/price-action?symbol=SOLUSDT&timeframe=1h&lookback=0", nil)
		rec := httptest.NewRecorder()
		api.PriceAction(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("not cached returns 404", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		req := httptest.NewRequest(http.MethodGet, "/api/price-action?symbol=SOLUSDT&timeframe=1h", nil)
		rec := httptest.NewRecorder()
		api.PriceAction(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})

	t.Run("cached returns 200 with structured fields", func(t *testing.T) {
		base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		candles := make([]models.Candle, 12)
		for i := range candles {
			candles[i] = models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      100 + float64(i),
				High:      102 + float64(i),
				Low:       99 + float64(i),
				Close:     101 + float64(i),
				Volume:    1000,
			}
		}
		svc := service.NewHistoryServiceWithDeps(&stubStore{
			sym:     &models.Symbol{ID: 1, ExchangePair: "SOLUSDT", DisplayName: "سولانا"},
			candles: candles,
		}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		req := httptest.NewRequest(http.MethodGet, "/api/price-action?symbol=SOLUSDT&timeframe=1h&lookback=10", nil)
		rec := httptest.NewRecorder()
		api.PriceAction(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		for _, key := range []string{"swings", "structureEvents", "fvgs", "orderBlocks", "liquidityLevels", "srZones", "sessionLevels"} {
			if _, ok := body[key]; !ok {
				t.Fatalf("missing key %q in response: %v", key, body)
			}
		}
		if cnt, ok := body["candleCount"].(float64); !ok || int(cnt) != 10 {
			t.Fatalf("candleCount = %v, want 10", body["candleCount"])
		}
		if oa, ok := body["onlyActive"].(bool); !ok || !oa {
			t.Fatalf("expected default onlyActive=true, got %v", body["onlyActive"])
		}
		if mz, ok := body["maxZones"].(float64); !ok || int(mz) != 3 {
			t.Fatalf("expected default maxZones=3, got %v", body["maxZones"])
		}
	})

	t.Run("custom onlyActive and maxZones query params", func(t *testing.T) {
		base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		candles := make([]models.Candle, 12)
		for i := range candles {
			candles[i] = models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      100 + float64(i),
				High:      102 + float64(i),
				Low:       99 + float64(i),
				Close:     101 + float64(i),
				Volume:    1000,
			}
		}
		svc := service.NewHistoryServiceWithDeps(&stubStore{
			sym:     &models.Symbol{ID: 1, ExchangePair: "SOLUSDT", DisplayName: "سولانا"},
			candles: candles,
		}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)

		badReq := httptest.NewRequest(http.MethodGet, "/api/price-action?symbol=SOLUSDT&timeframe=1h&maxZones=0", nil)
		badRec := httptest.NewRecorder()
		api.PriceAction(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", badRec.Code)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/price-action?symbol=SOLUSDT&timeframe=1h&onlyActive=false&maxZones=2", nil)
		rec := httptest.NewRecorder()
		api.PriceAction(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if oa, ok := body["onlyActive"].(bool); !ok || oa {
			t.Fatalf("expected onlyActive=false, got %v", body["onlyActive"])
		}
		if mz, ok := body["maxZones"].(float64); !ok || int(mz) != 2 {
			t.Fatalf("expected maxZones=2, got %v", body["maxZones"])
		}
	})
}

func TestBacktestEndpoints(t *testing.T) {
	t.Run("invalid json returns 400", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		req := httptest.NewRequest(http.MethodPost, "/api/backtest", bytes.NewBufferString("{bad"))
		rec := httptest.NewRecorder()
		api.RunBacktest(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("not cached symbol returns 404", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		req := httptest.NewRequest(http.MethodPost, "/api/backtest", bytes.NewBufferString(`{"symbol":"SOLUSDT","timeframe":"1h"}`))
		rec := httptest.NewRecorder()
		api.RunBacktest(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
	})

	t.Run("cached dataset runs and persists runs and stats", func(t *testing.T) {
		base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		candles := make([]models.Candle, 90)
		for i := range candles {
			p := 100.0 + float64(i)*0.5
			candles[i] = models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      p,
				High:      p + 1.5,
				Low:       p - 1.0,
				Close:     p + 0.4,
				Volume:    1000,
			}
		}
		store := &stubStore{
			sym:     &models.Symbol{ID: 1, ExchangePair: "SOLUSDT", DisplayName: "سولانا", AssetClass: models.AssetCrypto},
			candles: candles,
		}
		svc := service.NewHistoryServiceWithDeps(store, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)

		req := httptest.NewRequest(http.MethodPost, "/api/backtest", bytes.NewBufferString(`{"symbol":"SOLUSDT","timeframe":"1h","strategyId":"all"}`))
		rec := httptest.NewRecorder()
		api.RunBacktest(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
		}
		if len(store.runs) != 3 {
			t.Fatalf("saved runs = %d, want 3", len(store.runs))
		}
		if len(store.stats) == 0 {
			t.Fatalf("expected StrategyStats to be persisted")
		}

		listReq := httptest.NewRequest(http.MethodGet, "/api/backtest/runs?symbol=SOLUSDT&timeframe=1h", nil)
		listRec := httptest.NewRecorder()
		api.BacktestRuns(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /api/backtest/runs status = %d, want 200", listRec.Code)
		}
	})
}

func TestBotControlEndpoints(t *testing.T) {
	store := &stubStore{}
	svc := service.NewHistoryServiceWithDeps(store, &stubBinance{}, &stubYahoo{})
	bot := engine.NewEngine(store, svc, engine.NewPaperBroker(store, 10000.0), risk.NewManager(risk.DefaultConfig()))
	api := NewAPI(svc)
	api.SetBot(bot)

	stRec := httptest.NewRecorder()
	api.BotStatus(stRec, httptest.NewRequest(http.MethodGet, "/api/bot/status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bot/status = %d, want 200", stRec.Code)
	}

	startRec := httptest.NewRecorder()
	api.BotStart(startRec, httptest.NewRequest(http.MethodPost, "/api/bot/start", bytes.NewBufferString(`{"symbols":["SOLUSDT"],"timeframes":["1h"]}`)))
	if startRec.Code != http.StatusOK {
		t.Fatalf("POST /api/bot/start = %d, want 200", startRec.Code)
	}

	stopRec := httptest.NewRecorder()
	api.BotStop(stopRec, httptest.NewRequest(http.MethodPost, "/api/bot/stop", nil))
	if stopRec.Code != http.StatusOK {
		t.Fatalf("POST /api/bot/stop = %d, want 200", stopRec.Code)
	}

	ksRec := httptest.NewRecorder()
	api.BotKillSwitch(ksRec, httptest.NewRequest(http.MethodPost, "/api/bot/kill-switch", nil))
	if ksRec.Code != http.StatusOK {
		t.Fatalf("POST /api/bot/kill-switch = %d, want 200", ksRec.Code)
	}

	predRec := httptest.NewRecorder()
	api.BotPredictions(predRec, httptest.NewRequest(http.MethodGet, "/api/bot/predictions", nil))
	if predRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bot/predictions = %d, want 200", predRec.Code)
	}

	statRec := httptest.NewRecorder()
	api.BotStrategyStats(statRec, httptest.NewRequest(http.MethodGet, "/api/bot/strategy-stats", nil))
	if statRec.Code != http.StatusOK {
		t.Fatalf("GET /api/bot/strategy-stats = %d, want 200", statRec.Code)
	}
}

type stubYahooLive struct{}

func (stubYahooLive) FetchLatest(_ context.Context, _ string, tf string) ([]models.Candle, error) {
	return []models.Candle{
		{
			Timeframe: tf,
			OpenTime:  time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC),
			Open:      2650,
			High:      2655,
			Low:       2648,
			Close:     2653.5,
			Volume:    42,
		},
	}, nil
}

type syncSSERecorder struct {
	mu     sync.Mutex
	header http.Header
	code   int
	buf    bytes.Buffer
	notify chan struct{}
}

func newSyncSSERecorder() *syncSSERecorder {
	return &syncSSERecorder{
		header: make(http.Header),
		notify: make(chan struct{}, 8),
	}
}

func (r *syncSSERecorder) Header() http.Header { return r.header }
func (r *syncSSERecorder) WriteHeader(code int) {
	r.mu.Lock()
	r.code = code
	r.mu.Unlock()
}
func (r *syncSSERecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	n, err := r.buf.Write(p)
	r.mu.Unlock()
	select {
	case r.notify <- struct{}{}:
	default:
	}
	return n, err
}
func (r *syncSSERecorder) Flush() {}
func (r *syncSSERecorder) bodyString() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func TestStreamSSEEndpoint(t *testing.T) {
	store := &stubStore{}
	svc := service.NewHistoryServiceWithDeps(store, &stubBinance{}, &stubYahoo{})
	hub := market.NewStreamHub(stubYahooLive{}, nil, market.StreamConfig{
		YahooPollInterval: time.Second,
	})
	defer hub.Close()

	api := NewAPI(svc)
	api.SetStreamHub(hub)

	badRec := httptest.NewRecorder()
	api.Stream(badRec, httptest.NewRequest(http.MethodGet, "/api/stream", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("missing symbol status = %d, want 400", badRec.Code)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/stream?symbol=GC=F&timeframe=1h", nil).WithContext(ctx)
	rec := newSyncSSERecorder()

	done := make(chan struct{})
	go func() {
		api.Stream(rec, req)
		close(done)
	}()

	var dataLine string
	deadline := time.After(2 * time.Second)
	for dataLine == "" {
		select {
		case <-rec.notify:
			for _, line := range strings.Split(rec.bodyString(), "\n") {
				if strings.HasPrefix(line, "data: ") {
					dataLine = strings.TrimPrefix(line, "data: ")
					break
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE data event; body=%q", rec.bodyString())
		}
	}
	cancel()
	<-done

	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	var ev market.LiveCandleEvent
	if err := json.Unmarshal([]byte(dataLine), &ev); err != nil {
		t.Fatalf("invalid LiveCandleEvent JSON %q: %v", dataLine, err)
	}
	if ev.Close != 2653.5 || ev.OpenTime.IsZero() {
		t.Fatalf("unexpected SSE event payload: %+v", ev)
	}
}

type stubMetrics struct {
	coin *market.CoinMetrics
	err  error
}

func (s *stubMetrics) GetCryptoMetrics(_ context.Context, pair string) (*market.CoinMetrics, bool, error) {
	if s.err != nil {
		return nil, false, s.err
	}
	if s.coin != nil {
		cp := *s.coin
		cp.ExchangePair = pair
		return &cp, false, nil
	}
	return nil, false, errors.New("no mock metrics")
}

func TestMetricsEndpoint(t *testing.T) {
	t.Run("missing symbol returns 400", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)
		rec := httptest.NewRecorder()
		api.Metrics(rec, httptest.NewRequest(http.MethodGet, "/api/metrics", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("crypto returns coingecko metrics and dataset high/low", func(t *testing.T) {
		mcCap := 84200000000.0
		ath := 293.31
		athPct := -80.9
		atl := 0.5
		atlPct := 11074.5
		sup := 595000000.0
		cp := 56.12

		svc := service.NewHistoryServiceWithDeps(&stubStore{
			sym: &models.Symbol{ID: 1, ExchangePair: "SOLUSDT", DisplayName: "سولانا", AssetClass: models.AssetCrypto},
			candles: []models.Candle{
				{OpenTime: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), High: 112.5, Low: 48.2, Close: 56.0},
			},
		}, &stubBinance{}, &stubYahoo{})
		svc.SetMetricsClient(&stubMetrics{
			coin: &market.CoinMetrics{
				CoinGeckoID:       "solana",
				Currency:          "usd",
				CurrentPrice:      &cp,
				MarketCap:         &mcCap,
				CirculatingSupply: &sup,
				ATH:               &ath,
				ATHChangePct:      &athPct,
				ATL:               &atl,
				ATLChangePct:      &atlPct,
				FetchedAt:         time.Now().UTC(),
			},
		})
		api := NewAPI(svc)

		rec := httptest.NewRecorder()
		api.Metrics(rec, httptest.NewRequest(http.MethodGet, "/api/metrics?symbol=SOLUSDT", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var body service.AssetMetricsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if body.MarketCap == nil || *body.MarketCap != mcCap {
			t.Fatalf("MarketCap = %v, want %v", body.MarketCap, mcCap)
		}
		if body.ATH == nil || *body.ATH != ath || body.ATL == nil || *body.ATL != atl {
			t.Fatalf("unexpected ATH/ATL: %+v", body)
		}
		if body.DatasetHigh == nil || *body.DatasetHigh != 112.5 || body.DatasetLow == nil || *body.DatasetLow != 48.2 {
			t.Fatalf("unexpected Dataset High/Low: %+v", body)
		}
	})

	t.Run("forex returns dataset high/low with nil market cap", func(t *testing.T) {
		svc := service.NewHistoryServiceWithDeps(&stubStore{
			sym: &models.Symbol{ID: 2, ExchangePair: "GC=F", DisplayName: "طلا", AssetClass: models.AssetForex},
			candles: []models.Candle{
				{OpenTime: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), High: 3745.0, Low: 3580.0, Close: 3711.5},
			},
		}, &stubBinance{}, &stubYahoo{})
		api := NewAPI(svc)

		rec := httptest.NewRecorder()
		api.Metrics(rec, httptest.NewRequest(http.MethodGet, "/api/metrics?symbol=GC%3DF", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}

		var body service.AssetMetricsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if body.MarketCap != nil || body.ATH != nil || body.ATL != nil {
			t.Fatalf("expected nil crypto metrics for forex, got %+v", body)
		}
		if body.DatasetHigh == nil || *body.DatasetHigh != 3745.0 || body.DatasetLow == nil || *body.DatasetLow != 3580.0 {
			t.Fatalf("expected Dataset High/Low 3745/3580, got %+v", body)
		}
	})
}
