package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"tradebot/internal/engine"
	"tradebot/internal/market"
	"tradebot/internal/priceaction"
	"tradebot/internal/service"
)

type API struct {
	history *service.HistoryService
	bot     *engine.Engine
	stream  *market.StreamHub
}

func NewAPI(history *service.HistoryService) *API {
	return &API{history: history}
}

func (a *API) SetBot(bot *engine.Engine) {
	a.bot = bot
}

func (a *API) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *API) Timeframes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"timeframes": a.history.Timeframes(),
	})
}

func (a *API) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	writeJSON(w, http.StatusOK, map[string]any{
		"results": a.history.Search(q),
	})
}

func (a *API) CachedSymbols(w http.ResponseWriter, r *http.Request) {
	items, err := a.history.ListCached(r.Context())
	if err != nil {
		log.Printf("cached symbols database error: %v", err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to load cached symbols")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbols": items})
}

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
	writeJSON(w, http.StatusOK, map[string]any{"predictions": items})
}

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
	writeJSON(w, http.StatusOK, map[string]any{"stats": items})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
