package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"tradebot/internal/data"
	"tradebot/internal/market"
	"tradebot/internal/meta"
	"tradebot/internal/priceaction"
	"tradebot/internal/service"
	"tradebot/internal/strategy"
)

// MetaDecision godoc
// @Summary Evaluate Meta-Strategy edge consensus decision
// @Description Combines current Market Regime, latest Statistical Validation (dbo.ValidationRuns), and rolling StrategyStats expectancy (>= 0.15R) in the active regime to compute weighted LONG/SHORT/NO_TRADE consensus across all 10 pluggable strategies.
// @Tags Meta
// @Produce json
// @Param symbol query string true "Symbol query or exchange pair (e.g. SOLUSDT, GC=F, EURUSD=X)"
// @Param timeframe query string false "Candle interval (default: 1d)"
// @Success 200 {object} meta.ConsensusDecision
// @Failure 400 {object} ErrorResponse
// @Failure 502 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/meta/decision [get]
func (a *API) MetaDecision(w http.ResponseWriter, r *http.Request) {
	rawSym := strings.TrimSpace(r.URL.Query().Get("symbol"))
	if rawSym == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}
	if _, ok := market.Resolve(rawSym); !ok {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("could not resolve symbol %q", rawSym))
		return
	}

	rawTF := strings.TrimSpace(r.URL.Query().Get("timeframe"))
	tf := "1d"
	if rawTF != "" {
		canon, ok := market.CanonicalTimeframe(rawTF)
		if !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("unsupported timeframe %q", rawTF))
			return
		}
		tf = canon
	}

	ds := a.data
	if ds == nil && a.history != nil {
		ds = data.NewService(a.history, nil, nil, nil, nil, data.DefaultConfig())
	}
	if ds == nil {
		writeErr(w, http.StatusServiceUnavailable, "analysis data service is not initialized")
		return
	}

	snap, err := ds.GetSnapshot(r.Context(), rawSym, tf)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, service.ErrUpstream):
			log.Printf("meta decision upstream error symbol=%q timeframe=%q: %v", rawSym, tf, err)
			writeErr(w, http.StatusBadGateway, "upstream market error: "+err.Error())
		default:
			log.Printf("meta decision data error symbol=%q timeframe=%q: %v", rawSym, tf, err)
			writeErr(w, http.StatusInternalServerError, "failed to load market snapshot for meta-strategy decision")
		}
		return
	}
	if snap == nil || len(snap.Candles) == 0 {
		writeErr(w, http.StatusBadGateway, "no candles available for meta-strategy evaluation")
		return
	}

	const maxEvalBars = 500
	window := snap.Candles
	if len(window) > maxEvalBars {
		window = window[len(window)-maxEvalBars:]
	}
	evalSnap := *snap
	evalSnap.Candles = window

	regRes := strategy.ClassifyRegime(window)
	pa := priceaction.AnalyzeDefault(window, tf)

	sel := a.meta
	if sel == nil {
		sel = meta.NewSelector(nil)
	}
	dec, err := sel.Evaluate(r.Context(), &evalSnap, &pa, regRes)
	if err != nil {
		log.Printf("meta decision evaluation error symbol=%q timeframe=%q: %v", rawSym, tf, err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to evaluate meta-strategy decision")
		return
	}
	writeJSON(w, http.StatusOK, dec)
}
