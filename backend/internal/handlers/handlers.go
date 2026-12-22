package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"tradebot/internal/data"
	"tradebot/internal/engine"
	"tradebot/internal/market"
	"tradebot/internal/meta"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/service"
	"tradebot/internal/validation"
)

type API struct {
	history   *service.HistoryService
	bot       *engine.Engine
	stream    *market.StreamHub
	data      data.DataService
	validator *validation.Service
	meta      *meta.Selector
	analytics AnalyticsStore
	scheduler LifecycleSchedulerRunner
}

type ErrorResponse struct {
	Error string `json:"error"`
}

type HealthResponse struct {
	Status string `json:"status"`
}

type TimeframesResponse struct {
	Timeframes []string `json:"timeframes"`
}

type SearchResponse struct {
	Results []models.SearchResult `json:"results"`
}

type CachedSymbolsResponse struct {
	Symbols []models.SymbolSummary `json:"symbols"`
}

type BotPredictionsResponse struct {
	Predictions []models.Prediction `json:"predictions"`
}

type BotStrategyStatsResponse struct {
	Stats []models.StrategyStat `json:"stats"`
}

func NewAPI(history *service.HistoryService) *API {
	return &API{history: history}
}

func (a *API) SetBot(bot *engine.Engine) {
	a.bot = bot
}

func (a *API) SetDataService(ds data.DataService) {
	a.data = ds
}

func (a *API) SetValidator(v *validation.Service) {
	a.validator = v
}

func (a *API) SetMetaSelector(m *meta.Selector) {
	a.meta = m
}

func (a *API) SetAnalyticsStore(s AnalyticsStore) {
	a.analytics = s
}

func (a *API) SetScheduler(s LifecycleSchedulerRunner) {
	a.scheduler = s
}

// Health godoc
// @Summary Health check
// @Description Returns backend service health status.
// @Tags System
// @Produce json
// @Success 200 {object} HealthResponse
// @Router /health [get]
func (a *API) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{Status: "ok"})
}

// Timeframes godoc
// @Summary List supported timeframes
// @Description Returns all canonical candlestick intervals supported for history, Price Action, and streaming.
// @Tags Market
// @Produce json
// @Success 200 {object} TimeframesResponse
// @Router /api/timeframes [get]
func (a *API) Timeframes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, TimeframesResponse{
		Timeframes: a.history.Timeframes(),
	})
}

// Search godoc
// @Summary Search trading symbols
// @Description Resolves English, Persian, or pair-format queries into suggested crypto, gold, and forex symbols.
// @Tags Market
// @Produce json
// @Param q query string false "Search term (e.g. sol, طلا, EURUSD)"
// @Success 200 {object} SearchResponse
// @Router /api/search [get]
func (a *API) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	writeJSON(w, http.StatusOK, SearchResponse{
		Results: a.history.Search(q),
	})
}

// CachedSymbols godoc
// @Summary List cached symbols
// @Description Lists symbols and timeframes currently cached in SQL Server.
// @Tags Market
// @Produce json
// @Success 200 {object} CachedSymbolsResponse
// @Failure 500 {object} ErrorResponse
// @Router /api/symbols [get]
func (a *API) CachedSymbols(w http.ResponseWriter, r *http.Request) {
	items, err := a.history.ListCached(r.Context())
	if err != nil {
		log.Printf("cached symbols database error: %v", err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to load cached symbols")
		return
	}
	writeJSON(w, http.StatusOK, CachedSymbolsResponse{Symbols: items})
}

// History godoc
// @Summary Get or download candle history
// @Description Loads historical OHLCV candles from SQL Server cache first, or downloads from Binance/Yahoo on cache miss or force=true.
// @Tags Market
// @Produce json
// @Param symbol query string true "Symbol query or exchange pair (e.g. SOLUSDT, solana, GC=F, EURUSD=X)"
// @Param timeframe query string false "Candle interval (default: 1d)"
// @Param force query boolean false "Force re-download from upstream market"
// @Success 200 {object} models.HistoryResponse
// @Failure 400 {object} ErrorResponse
// @Failure 502 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /api/history [get]
func (a *API) History(w http.ResponseWriter, r *http.Request) {
	symbol := strings.TrimSpace(r.URL.Query().Get("symbol"))
	if symbol == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}
	tf := strings.TrimSpace(r.URL.Query().Get("timeframe"))
	if tf == "" {
		tf = "1d"
	}
	force, _ := strconv.ParseBool(r.URL.Query().Get("force"))

	resp, err := a.history.GetOrDownload(r.Context(), symbol, tf, force)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, service.ErrUpstream):
			log.Printf("history upstream error symbol=%q timeframe=%q: %v", symbol, tf, err)
			writeErr(w, http.StatusBadGateway, "upstream market error: "+err.Error())
		default:
			log.Printf("history database error symbol=%q timeframe=%q: %v", symbol, tf, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to load or save market history")
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// Metrics godoc
// @Summary Asset fundamental metrics & dataset highs/lows
// @Description Returns CoinGecko market cap, ATH/ATL, and circulating supply (cached 15 minutes) for crypto assets, plus cached dataset High/Low for all symbols including gold and forex.
// @Tags Market
// @Produce json
// @Param symbol query string true "Symbol query or exchange pair (e.g. SOLUSDT, BTCUSDT, GC=F, EURUSD=X)"
// @Success 200 {object} service.AssetMetricsResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /api/metrics [get]
func (a *API) Metrics(w http.ResponseWriter, r *http.Request) {
	symbol := strings.TrimSpace(r.URL.Query().Get("symbol"))
	if symbol == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}

	resp, err := a.history.GetAssetMetrics(r.Context(), symbol)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, service.ErrUpstream):
			log.Printf("metrics upstream error symbol=%q: %v", symbol, err)
			writeErr(w, http.StatusBadGateway, "upstream market error: "+err.Error())
		default:
			log.Printf("metrics database error symbol=%q: %v", symbol, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to load market metrics")
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// PriceAction godoc
// @Summary Analyze Price Action structure & zones
// @Description Runs deterministic Price Action analysis (BOS/CHoCH, FVGs, Order Blocks, S/R, EQH/EQL, PDH/PDL) over cached candles with noise filtering.
// @Tags PriceAction
// @Produce json
// @Param symbol query string true "Symbol query or exchange pair (e.g. SOLUSDT, GC=F)"
// @Param timeframe query string false "Candle interval (default: 1d)"
// @Param lookback query integer false "Max cached candles to analyze (default: 500, max: 5000)"
// @Param onlyActive query boolean false "Filter out mitigated FVGs and Order Blocks (default: true)"
// @Param maxZones query integer false "Nearest zones per category (default: 3, max: 50)"
// @Success 200 {object} service.PriceActionResponse
// @Failure 400 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /api/price-action [get]
func (a *API) PriceAction(w http.ResponseWriter, r *http.Request) {
	symbol := strings.TrimSpace(r.URL.Query().Get("symbol"))
	if symbol == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}
	tf := strings.TrimSpace(r.URL.Query().Get("timeframe"))
	if tf == "" {
		tf = "1d"
	}
	lookback := 500
	if rawLB := strings.TrimSpace(r.URL.Query().Get("lookback")); rawLB != "" {
		parsed, err := strconv.Atoi(rawLB)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "lookback must be a positive integer")
			return
		}
		if parsed > 5000 {
			parsed = 5000
		}
		lookback = parsed
	}

	opts := priceaction.DefaultFilterOptions()
	if rawActive := strings.TrimSpace(r.URL.Query().Get("onlyActive")); rawActive != "" {
		parsed, err := strconv.ParseBool(rawActive)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "onlyActive must be a boolean")
			return
		}
		opts.OnlyActive = parsed
	}
	if rawMax := strings.TrimSpace(r.URL.Query().Get("maxZones")); rawMax != "" {
		parsed, err := strconv.Atoi(rawMax)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "maxZones must be a positive integer")
			return
		}
		if parsed > 50 {
			parsed = 50
		}
		opts.MaxZones = parsed
	}

	resp, err := a.history.PriceAction(r.Context(), symbol, tf, lookback, opts)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, service.ErrNotCached):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			log.Printf("price-action database error symbol=%q timeframe=%q: %v", symbol, tf, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to analyze cached market history")
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// RunBacktest godoc
// @Summary Run walk-forward strategy backtest
// @Description Replays cached candles chronologically with spread, fee, and slippage modeling and persists BacktestRuns & StrategyStats.
// @Tags Backtest
// @Accept json
// @Produce json
// @Param request body service.BacktestRequest true "Backtest configuration"
// @Success 200 {object} service.BacktestResponse
// @Failure 400 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /api/backtest [post]
func (a *API) RunBacktest(w http.ResponseWriter, r *http.Request) {
	var req service.BacktestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON request body")
		return
	}
	if strings.TrimSpace(req.Symbol) == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}

	resp, err := a.history.RunBacktest(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, service.ErrNotCached):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			log.Printf("backtest database error symbol=%q timeframe=%q: %v", req.Symbol, req.Timeframe, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to run or save backtest")
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// BacktestRuns godoc
// @Summary List saved backtest runs and strategy stats
// @Description Returns persisted BacktestRuns and rolling StrategyStats filtered optionally by symbol, timeframe, or strategyId.
// @Tags Backtest
// @Produce json
// @Param symbol query string false "Optional symbol filter"
// @Param timeframe query string false "Optional timeframe filter"
// @Param strategyId query string false "Optional strategyId filter"
// @Param limit query integer false "Maximum runs to return (default: 50)"
// @Success 200 {object} service.BacktestRunsResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /api/backtest/runs [get]
func (a *API) BacktestRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	symbol := strings.TrimSpace(q.Get("symbol"))
	tf := strings.TrimSpace(q.Get("timeframe"))
	stratID := strings.TrimSpace(q.Get("strategyId"))
	limit := 50
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		parsed, err := strconv.Atoi(rawLim)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	resp, err := a.history.ListBacktestRuns(r.Context(), symbol, tf, stratID, limit)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			log.Printf("backtest runs database error: %v", err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to list backtest runs")
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// BotStatus godoc
// @Summary Get autonomous bot status
// @Description Returns Paper Trading engine status, equity, open positions, active regimes, and recent decisions.
// @Tags Bot
// @Produce json
// @Success 200 {object} engine.Status
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/status [get]
func (a *API) BotStatus(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	st, err := a.bot.Status(r.Context())
	if err != nil {
		log.Printf("bot status error: %v", err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to fetch bot status")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// BotStart godoc
// @Summary Start autonomous Paper Trading bot
// @Description Starts the background candle-close & live-tick Paper Trading worker with optional symbols, timeframes, and poll interval.
// @Tags Bot
// @Accept json
// @Produce json
// @Param request body engine.StartOptions false "Optional start overrides"
// @Success 200 {object} engine.Status
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/start [post]
func (a *API) BotStart(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	var opts engine.StartOptions
	if r.Body != nil {
		err := json.NewDecoder(r.Body).Decode(&opts)
		if err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
	}
	st, err := a.bot.Start(opts)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to start bot: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// BotStop godoc
// @Summary Stop autonomous Paper Trading bot
// @Description Stops the background worker without closing open positions.
// @Tags Bot
// @Produce json
// @Success 200 {object} engine.Status
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/stop [post]
func (a *API) BotStop(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	st, err := a.bot.Stop()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to stop bot: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// BotKillSwitch godoc
// @Summary Trigger emergency kill-switch
// @Description Immediately halts the bot worker, blocks new entries, and closes all open Paper Trading positions.
// @Tags Bot
// @Produce json
// @Success 200 {object} engine.KillSwitchResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/kill-switch [post]
func (a *API) BotKillSwitch(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	res, err := a.bot.KillSwitch(r.Context())
	if err != nil {
		log.Printf("bot kill-switch error: %v", err)
		writeErr(w, http.StatusInternalServerError, "failed to execute kill-switch: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// BotPredictions godoc
// @Summary List prediction journal
// @Description Returns logged trade predictions (`PENDING`, `WIN`, `LOSS`, `EXPIRED`) with MFE/MAE and ActualR.
// @Tags Bot
// @Produce json
// @Param symbol query string false "Optional symbol filter"
// @Param timeframe query string false "Optional timeframe filter"
// @Param strategyId query string false "Optional strategyId filter"
// @Param status query string false "Optional status filter (PENDING|WIN|LOSS|EXPIRED)"
// @Param limit query integer false "Maximum predictions to return (default: 100)"
// @Success 200 {object} BotPredictionsResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/predictions [get]
func (a *API) BotPredictions(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	q := r.URL.Query()
	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = parsed
	}
	items, err := a.bot.ListPredictions(
		r.Context(),
		strings.TrimSpace(q.Get("symbol")),
		strings.TrimSpace(q.Get("timeframe")),
		strings.TrimSpace(q.Get("strategyId")),
		strings.TrimSpace(q.Get("status")),
		limit,
	)
	if err != nil {
		log.Printf("bot predictions error: %v", err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to load predictions")
		return
	}
	writeJSON(w, http.StatusOK, BotPredictionsResponse{Predictions: items})
}

// BotStrategyStats godoc
// @Summary List strategy experience stats
// @Description Returns rolling StrategyStats including sample size, win rate, expectancy (R), profit factor, and auto-enable status.
// @Tags Bot
// @Produce json
// @Param symbol query string false "Optional symbol filter"
// @Param timeframe query string false "Optional timeframe filter"
// @Param strategyId query string false "Optional strategyId filter"
// @Success 200 {object} BotStrategyStatsResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/strategy-stats [get]
func (a *API) BotStrategyStats(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	q := r.URL.Query()
	items, err := a.bot.ListStrategyStats(
		r.Context(),
		strings.TrimSpace(q.Get("symbol")),
		strings.TrimSpace(q.Get("timeframe")),
		strings.TrimSpace(q.Get("strategyId")),
	)
	if err != nil {
		log.Printf("bot strategy-stats error: %v", err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to load strategy stats")
		return
	}
	writeJSON(w, http.StatusOK, BotStrategyStatsResponse{Stats: items})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, ErrorResponse{Error: msg})
}
