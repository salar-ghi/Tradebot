package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tradebot/internal/engine"
	"tradebot/internal/market"
)

func (a *API) SetStreamHub(hub *market.StreamHub) {
	a.stream = hub
}

// Stream godoc
// @Summary Stream live candle ticks and matching prediction events (SSE)
// @Description Opens a text/event-stream feed emitting LiveCandleEvent JSON messages from Binance WebSocket or Yahoo polling.
// @Tags Stream
// @Produce text/event-stream
// @Param symbol query string true "Symbol query or exchange pair (e.g. SOLUSDT, GC=F)"
// @Param timeframe query string false "Candle interval (default: 1d)"
// @Success 200 {object} market.LiveCandleEvent
// @Failure 400 {object} ErrorResponse
// @Failure 503 {object} ErrorResponse
// @Router /api/stream [get]
func (a *API) Stream(w http.ResponseWriter, r *http.Request) {
	if a.stream == nil {
		writeErr(w, http.StatusServiceUnavailable, "live stream is not initialized")
		return
	}

	rawSym := strings.TrimSpace(r.URL.Query().Get("symbol"))
	if rawSym == "" {
		writeErr(w, http.StatusBadRequest, "symbol is required")
		return
	}
	res, ok := market.Resolve(rawSym)
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("could not resolve symbol %q", rawSym))
		return
	}

	rawTF := strings.TrimSpace(r.URL.Query().Get("timeframe"))
	tf := "1d"
	if rawTF != "" {
		canon, valid := market.CanonicalTimeframe(rawTF)
		if !valid {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("unsupported timeframe %q", rawTF))
			return
		}
		tf = canon
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	candleCh, unsubCandles, err := a.stream.Subscribe(res, tf)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	defer unsubCandles()

	var (
		predCh    <-chan engine.PredictionUpdateEvent
		unsubPred func()
	)
	if a.bot != nil {
		predCh, unsubPred = a.bot.SubscribePredictions()
		defer unsubPred()
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, open := <-candleCh:
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		case pev, open := <-predCh:
			if !open {
				predCh = nil
				continue
			}
			if !strings.EqualFold(pev.Prediction.ExchangePair, res.ExchangePair) {
				continue
			}
			b, err := json.Marshal(pev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: prediction\ndata: %s\n\n", b)
			flusher.Flush()
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// BotStream godoc
// @Summary Stream real-time bot prediction updates (SSE)
// @Description Opens a text/event-stream feed emitting PredictionUpdateEvent payloads as predictions are created or resolved.
// @Tags Stream
// @Produce text/event-stream
// @Success 200 {object} engine.PredictionUpdateEvent
// @Failure 503 {object} ErrorResponse
// @Router /api/bot/stream [get]
func (a *API) BotStream(w http.ResponseWriter, r *http.Request) {
	if a.bot == nil {
		writeErr(w, http.StatusServiceUnavailable, "bot engine is not initialized")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	predCh, unsub := a.bot.SubscribePredictions()
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case pev, open := <-predCh:
			if !open {
				return
			}
			b, err := json.Marshal(pev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: prediction\ndata: %s\n\n", b)
			flusher.Flush()
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}
