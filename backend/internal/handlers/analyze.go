package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/market"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/service"
	"tradebot/internal/strategy"
)

type SnapshotSummary struct {
	CapturedAt         time.Time              `json:"capturedAt"`
	CandleCount        int                    `json:"candleCount"`
	LatestOpenTime     *time.Time             `json:"latestOpenTime,omitempty"`
	LatestClose        *float64               `json:"latestClose,omitempty"`
	HTFTimeframe       string                 `json:"htfTimeframe,omitempty"`
	HTFCandleCount     int                    `json:"htfCandleCount"`
	OrderBookImbalance *float64               `json:"orderBookImbalance,omitempty"`
	SpreadBps          *float64               `json:"spreadBps,omitempty"`
	FundingRate        *float64               `json:"fundingRate,omitempty"`
	OpenInterest       *float64               `json:"openInterest,omitempty"`
	MacroEventsCount   int                    `json:"macroEventsCount"`
	MacroEvents        []models.EconomicEvent `json:"macroEvents,omitempty"`
	Metrics            *models.CoinMetrics    `json:"metrics,omitempty"`
	SourceErrors       map[string]string      `json:"sourceErrors,omitempty"`
}

type AnalyzeResponse struct {
	Symbol          models.Symbol                                        `json:"symbol"`
	Timeframe       string                                               `json:"timeframe"`
	Regime          strategy.RegimeResult                                `json:"regime"`
	PriceActionBias priceaction.Direction                                `json:"priceActionBias"`
	Snapshot        SnapshotSummary                                      `json:"snapshot"`
	Consensus       strategy.VoteConsensus                               `json:"consensus"`
	Votes           []strategy.StrategyVote                              `json:"votes"`
	Categories      map[strategy.StrategyCategory][]strategy.StrategyVote `json:"categories"`
}

// Analyze godoc
// @Summary Multi-strategy signal analysis
// @Description Aggregates DataSnapshot (OHLCV, HTF, Order Book, Derivatives, Metrics, Macro Calendar), Price Action, Market Regime, and evaluates all 10 pluggable strategies grouped by category.
// @Tags Analysis
// @Produce json
// @Param symbol query string true "Symbol query or exchange pair (e.g. SOLUSDT, BTCUSDT, GC=F, EURUSD=X)"
// @Param timeframe query string false "Candle interval (default: 1d)"
// @Success 200 {object} AnalyzeResponse
// @Failure 400 {object} ErrorResponse
// @Failure 502 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/analyze [get]
func (a *API) Analyze(w http.ResponseWriter, r *http.Request) {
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
			log.Printf("analyze upstream error symbol=%q timeframe=%q: %v", rawSym, tf, err)
			writeErr(w, http.StatusBadGateway, "upstream market error: "+err.Error())
		default:
			log.Printf("analyze error symbol=%q timeframe=%q: %v", rawSym, tf, err)
			writeErr(w, http.StatusInternalServerError, "failed to load market snapshot for analysis")
		}
		return
	}
	if snap == nil || len(snap.Candles) == 0 {
		writeErr(w, http.StatusBadGateway, "no candles available for analysis")
		return
	}

	const maxEvalBars = 500
	window := snap.Candles
	if len(window) > maxEvalBars {
		window = window[len(window)-maxEvalBars:]
	}

	evalSnap := *snap
	evalSnap.Candles = window

	regimeRes := strategy.ClassifyRegime(window)
	pa := priceaction.AnalyzeDefault(window, tf)
	multi := strategy.EvaluateAll(&evalSnap, &pa, regimeRes)

	last := snap.Candles[len(snap.Candles)-1]
	lastOpen := last.OpenTime
	lastClose := last.Close

	summary := SnapshotSummary{
		CapturedAt:         snap.CapturedAt,
		CandleCount:        len(snap.Candles),
		LatestOpenTime:     &lastOpen,
		LatestClose:        &lastClose,
		HTFTimeframe:       snap.HTFTimeframe,
		HTFCandleCount:     len(snap.HTFCandles),
		OrderBookImbalance: snap.OrderBookImbalance,
		SpreadBps:          snap.SpreadBps,
		FundingRate:        snap.FundingRate,
		OpenInterest:       snap.OpenInterest,
		MacroEventsCount:   len(snap.MacroEvents),
		MacroEvents:        snap.MacroEvents,
		Metrics:            snap.Metrics,
		SourceErrors:       snap.SourceErrors,
	}

	writeJSON(w, http.StatusOK, AnalyzeResponse{
		Symbol:          snap.Symbol,
		Timeframe:       tf,
		Regime:          multi.Regime,
		PriceActionBias: pa.Bias,
		Snapshot:        summary,
		Consensus:       multi.Consensus,
		Votes:           multi.Votes,
		Categories:      multi.Categories,
	})
}
