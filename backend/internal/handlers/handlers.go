package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"tradebot/internal/service"
)

type API struct {
	history *service.HistoryService
}

func NewAPI(history *service.HistoryService) *API {
	return &API{history: history}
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
		writeErr(w, http.StatusInternalServerError, err.Error())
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
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
