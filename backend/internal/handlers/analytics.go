package handlers

import (
	"context"
	"log"
	"net/http"
	"strings"

	"tradebot/internal/db"
	"tradebot/internal/engine"
	"tradebot/internal/market"
	"tradebot/internal/models"
)

type AnalyticsStore interface {
	FindSymbolByQuery(ctx context.Context, query string) (*models.Symbol, error)
	GetEdgeBreakdown(ctx context.Context, symbolID int64, symbolLabel string) (models.EdgeBreakdownResponse, error)
}

type LifecycleSchedulerRunner interface {
	RevalidateAll(ctx context.Context) (*engine.RevalidateAllResponse, error)
}

// EdgeBreakdown godoc
// @Summary Analytics edge breakdown by session, regime, and strategy
// @Description Queries resolved dbo.Predictions joined with closed dbo.Trades and groups win rate and ExpectancyR by UTC session (ASIA/LONDON/NY), market regime, and strategyId.
// @Tags Analytics
// @Produce json
// @Param symbol query string false "Optional symbol filter (e.g. SOLUSDT, GC=F)"
// @Success 200 {object} models.EdgeBreakdownResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/analytics/edge-breakdown [get]
func (a *API) EdgeBreakdown(w http.ResponseWriter, r *http.Request) {
	if a.analytics == nil {
		writeErr(w, http.StatusServiceUnavailable, "analytics store is not initialized")
		return
	}

	rawSymbol := strings.TrimSpace(r.URL.Query().Get("symbol"))
	var (
		symbolID    int64
		symbolLabel string
	)
	if rawSymbol != "" {
		res, ok := market.Resolve(rawSymbol)
		if !ok {
			writeErr(w, http.StatusBadRequest, "could not resolve symbol: "+rawSymbol)
			return
		}
		symbolLabel = res.ExchangePair
		sym, err := a.analytics.FindSymbolByQuery(r.Context(), res.ExchangePair)
		if err != nil {
			log.Printf("edge-breakdown find symbol error (%s): %v", res.ExchangePair, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to lookup symbol")
			return
		}
		if sym == nil {
			writeJSON(w, http.StatusOK, db.BuildEdgeBreakdown(symbolLabel, nil))
			return
		}
		symbolID = sym.ID
		symbolLabel = sym.ExchangePair
	}

	resp, err := a.analytics.GetEdgeBreakdown(r.Context(), symbolID, symbolLabel)
	if err != nil {
		log.Printf("edge-breakdown error (symbol=%q): %v", rawSymbol, err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to compute edge breakdown")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// BotRevalidateAll godoc
// @Summary Refresh candles and revalidate all strategies
// @Description Triggers the autonomous lifecycle scheduler on demand: refreshes cached candles for watched symbols, runs Walk-Forward validation across all 16 strategies, applies auto-quarantine rules, and logs lifecycle transitions to dbo.StrategyLifecycleEvents.
// @Tags Bot
// @Produce json
// @Success 200 {object} engine.RevalidateAllResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/revalidate-all [post]
func (a *API) BotRevalidateAll(w http.ResponseWriter, r *http.Request) {
	if a.scheduler == nil {
		writeErr(w, http.StatusServiceUnavailable, "lifecycle scheduler is not initialized")
		return
	}
	resp, err := a.scheduler.RevalidateAll(r.Context())
	if err != nil {
		log.Printf("bot revalidate-all error: %v", err)
		writeErr(w, http.StatusInternalServerError, "failed to revalidate strategies: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
