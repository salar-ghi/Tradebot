package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tradebot/internal/db"
	"tradebot/internal/engine"
	"tradebot/internal/market"
	"tradebot/internal/models"
)

type AnalyticsStore interface {
	FindSymbolByQuery(ctx context.Context, query string) (*models.Symbol, error)
	GetEdgeBreakdown(ctx context.Context, symbolID int64, symbolLabel string) (models.EdgeBreakdownResponse, error)
	ListLifecycleEvents(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]models.StrategyLifecycleEvent, error)
	ListResolvedPredictionsForExport(ctx context.Context, symbolID int64) ([]models.Prediction, error)
}

type LifecycleSchedulerRunner interface {
	RevalidateAll(ctx context.Context) (*engine.RevalidateAllResponse, error)
}

type LifecycleEventsResponse struct {
	Events []models.StrategyLifecycleEvent `json:"events"`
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

// BotLifecycleEvents godoc
// @Summary List strategy lifecycle transition events
// @Description Returns recent lifecycle transitions (PROVISIONAL -> ACTIVE -> QUARANTINED) logged by the scheduler and auto-quarantine rules.
// @Tags Bot
// @Produce json
// @Param symbol query string false "Optional symbol filter"
// @Param timeframe query string false "Optional timeframe filter"
// @Param strategyId query string false "Optional strategyId filter"
// @Param limit query integer false "Maximum events to return (default: 50)"
// @Success 200 {object} LifecycleEventsResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/lifecycle-events [get]
func (a *API) BotLifecycleEvents(w http.ResponseWriter, r *http.Request) {
	if a.analytics == nil {
		writeErr(w, http.StatusServiceUnavailable, "analytics store is not initialized")
		return
	}
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = parsed
	}
	var symbolID int64
	if rawSym := strings.TrimSpace(q.Get("symbol")); rawSym != "" {
		res, ok := market.Resolve(rawSym)
		if !ok {
			writeErr(w, http.StatusBadRequest, "could not resolve symbol: "+rawSym)
			return
		}
		sym, err := a.analytics.FindSymbolByQuery(r.Context(), res.ExchangePair)
		if err != nil {
			log.Printf("lifecycle-events find symbol error (%s): %v", res.ExchangePair, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to lookup symbol")
			return
		}
		if sym == nil {
			writeJSON(w, http.StatusOK, LifecycleEventsResponse{Events: []models.StrategyLifecycleEvent{}})
			return
		}
		symbolID = sym.ID
	}

	events, err := a.analytics.ListLifecycleEvents(
		r.Context(),
		symbolID,
		strings.TrimSpace(q.Get("timeframe")),
		strings.TrimSpace(q.Get("strategyId")),
		limit,
	)
	if err != nil {
		log.Printf("lifecycle-events error: %v", err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to load lifecycle events")
		return
	}
	writeJSON(w, http.StatusOK, LifecycleEventsResponse{Events: events})
}

// ExportFeaturesCSV godoc
// @Summary Export ML feature dataset CSV
// @Description Exports resolved dbo.Predictions (flattened FeaturesJSON + target label 1 for WIN, 0 for LOSS) as a UTF-8 CSV ready for Meta-Labeling models (e.g. LightGBM).
// @Tags Analytics
// @Produce text/csv
// @Param symbol query string false "Optional symbol filter"
// @Success 200 {file} file
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/analytics/export-features.csv [get]
func (a *API) ExportFeaturesCSV(w http.ResponseWriter, r *http.Request) {
	if a.analytics == nil {
		writeErr(w, http.StatusServiceUnavailable, "analytics store is not initialized")
		return
	}

	rawSymbol := strings.TrimSpace(r.URL.Query().Get("symbol"))
	var symbolID int64
	if rawSymbol != "" {
		res, ok := market.Resolve(rawSymbol)
		if !ok {
			writeErr(w, http.StatusBadRequest, "could not resolve symbol: "+rawSymbol)
			return
		}
		sym, err := a.analytics.FindSymbolByQuery(r.Context(), res.ExchangePair)
		if err != nil {
			log.Printf("export-features find symbol error (%s): %v", res.ExchangePair, err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to lookup symbol")
			return
		}
		if sym == nil {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="tradebot-features.csv"`)
			_ = WriteFeaturesCSV(w, nil)
			return
		}
		symbolID = sym.ID
	}

	preds, err := a.analytics.ListResolvedPredictionsForExport(r.Context(), symbolID)
	if err != nil {
		log.Printf("export-features query error (symbol=%q): %v", rawSymbol, err)
		writeErr(w, http.StatusInternalServerError, "database error: failed to export features CSV")
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tradebot-features.csv"`)
	if err := WriteFeaturesCSV(w, preds); err != nil {
		log.Printf("export-features write csv error: %v", err)
	}
}

var csvFeatureHeader = []string{
	"predictionId", "symbol", "timeframe", "strategyId", "direction",
	"entryPrice", "stopLoss", "takeProfit", "expectedRR", "confidence",
	"regime", "adx14", "atrPct", "rsi14", "volumeZScore",
	"htfBias", "dxyTrend", "btcCorr", "fundingRate",
	"utcHour", "dayOfWeek", "session",
	"status", "actualR", "mfe", "mae", "createdAt", "resolvedAt", "target",
}

// WriteFeaturesCSV writes flattened prediction features and binary Meta-Labeling target (1=WIN, 0=LOSS).
func WriteFeaturesCSV(w io.Writer, preds []models.Prediction) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(csvFeatureHeader); err != nil {
		return err
	}

	fmtOptFloat := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', -1, 64)
	}
	fmtFloat := func(v float64) string {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}

	for _, p := range preds {
		var target string
		switch strings.ToUpper(strings.TrimSpace(p.Status)) {
		case "WIN":
			target = "1"
		case "LOSS":
			target = "0"
		default:
			continue
		}

		feat := models.PredictionFeatures{
			Regime:    p.Regime,
			UTCHour:   p.CreatedAt.UTC().Hour(),
			DayOfWeek: int(p.CreatedAt.UTC().Weekday()),
			Session:   db.SessionFromUTCTime(p.CreatedAt),
		}
		if raw := strings.TrimSpace(p.FeaturesJSON); raw != "" && raw != "{}" {
			var parsed models.PredictionFeatures
			if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
				if parsed.Regime == "" {
					parsed.Regime = feat.Regime
				}
				if parsed.Session == "" {
					parsed.Session = feat.Session
				}
				if parsed.UTCHour == 0 && parsed.DayOfWeek == 0 && !strings.Contains(raw, `"utcHour"`) {
					parsed.UTCHour = feat.UTCHour
					parsed.DayOfWeek = feat.DayOfWeek
				}
				feat = parsed
			}
		}

		resolvedAt := ""
		if p.ResolvedAt != nil {
			resolvedAt = p.ResolvedAt.UTC().Format(time.RFC3339)
		}

		row := []string{
			strconv.FormatInt(p.ID, 10),
			p.ExchangePair,
			p.Timeframe,
			p.StrategyID,
			p.Direction,
			fmtFloat(p.EntryPrice),
			fmtFloat(p.StopLoss),
			fmtFloat(p.TakeProfit),
			fmtFloat(p.ExpectedRR),
			fmtFloat(p.Confidence),
			feat.Regime,
			fmtFloat(feat.ADX14),
			fmtFloat(feat.ATRPct),
			fmtFloat(feat.RSI14),
			fmtOptFloat(feat.VolumeZScore),
			feat.HTFBias,
			feat.DXYTrend,
			fmtOptFloat(feat.BTCCorr),
			fmtOptFloat(feat.FundingRate),
			strconv.Itoa(feat.UTCHour),
			strconv.Itoa(feat.DayOfWeek),
			feat.Session,
			p.Status,
			fmtOptFloat(p.ActualR),
			fmtOptFloat(p.MFE),
			fmtOptFloat(p.MAE),
			p.CreatedAt.UTC().Format(time.RFC3339),
			resolvedAt,
			target,
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}

	cw.Flush()
	return cw.Error()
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
