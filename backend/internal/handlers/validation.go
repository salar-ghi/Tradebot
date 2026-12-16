package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"tradebot/internal/validation"
)

type ValidationRunsResponse struct {
	Runs []validation.ValidationRunView `json:"runs"`
}

// Validate godoc
// @Summary Run statistical Walk-Forward & Monte Carlo strategy validation
// @Description Runs rolling 70/30 out-of-sample validation across >= 3 folds plus 1,000-iteration Monte Carlo simulation, applies approval gates (Sharpe > 1.5, ProfitFactor > 1.3, SampleSize >= 30, MC p95 Drawdown <= 15%), generates Persian explanations, and persists results to dbo.ValidationRuns.
// @Tags Validation
// @Accept json
// @Produce json
// @Param request body validation.ValidateRequest true "Validation request (empty strategyId or 'all' validates all 10 strategies)"
// @Success 200 {object} validation.ValidateResponse
// @Failure 400 {object} ErrorResponse
// @Failure 502 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/validate [post]
func (a *API) Validate(w http.ResponseWriter, r *http.Request) {
	if a.validator == nil {
		writeErr(w, http.StatusServiceUnavailable, "validation engine is not initialized")
		return
	}

	var req validation.ValidateRequest
	if r.Body != nil {
		err := json.NewDecoder(r.Body).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid JSON request body")
			return
		}
	}
	if strings.TrimSpace(req.Symbol) == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}

	resp, err := a.validator.ValidateAndSave(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, validation.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, validation.ErrUpstream):
			log.Printf("validation upstream error symbol=%q timeframe=%q: %v", req.Symbol, req.Timeframe, err)
			writeErr(w, http.StatusBadGateway, "upstream market error: "+err.Error())
		default:
			log.Printf("validation database/engine error symbol=%q timeframe=%q: %v", req.Symbol, req.Timeframe, err)
			writeErr(w, http.StatusInternalServerError, "failed to run or persist statistical validation")
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ValidationRuns godoc
// @Summary List saved statistical validation reports
// @Description Loads persisted Walk-Forward & Monte Carlo validation reports from dbo.ValidationRuns with full Persian explanations and OOS/Monte Carlo metrics.
// @Tags Validation
// @Produce json
// @Param symbol query string false "Optional symbol filter (e.g. SOLUSDT, GC=F)"
// @Param timeframe query string false "Optional timeframe filter (e.g. 1h, 1d)"
// @Param strategyId query string false "Optional strategyId filter"
// @Param limit query integer false "Maximum reports to return (default: 50, max: 200)"
// @Success 200 {object} ValidationRunsResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/validation/runs [get]
func (a *API) ValidationRuns(w http.ResponseWriter, r *http.Request) {
	if a.validator == nil {
		writeErr(w, http.StatusServiceUnavailable, "validation engine is not initialized")
		return
	}

	q := r.URL.Query()
	limit := 50
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		parsed, err := strconv.Atoi(rawLim)
		if err != nil || parsed <= 0 {
			writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = parsed
	}

	runs, err := a.validator.ListRuns(
		r.Context(),
		strings.TrimSpace(q.Get("symbol")),
		strings.TrimSpace(q.Get("timeframe")),
		strings.TrimSpace(q.Get("strategyId")),
		limit,
	)
	if err != nil {
		switch {
		case errors.Is(err, validation.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			log.Printf("list validation runs error: %v", err)
			writeErr(w, http.StatusInternalServerError, "database error: failed to load validation runs")
		}
		return
	}
	writeJSON(w, http.StatusOK, ValidationRunsResponse{Runs: runs})
}
