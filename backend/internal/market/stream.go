package market

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"tradebot/internal/models"
)

// LiveCandleEvent represents a live candlestick update from Binance WebSocket or Yahoo polling.
type LiveCandleEvent struct {
	Symbol    string    `json:"symbol"`
	Timeframe string    `json:"timeframe"`
	OpenTime  time.Time `json:"openTime"`
	Open      float64   `json:"open"`
	High      float64   `json:"high"`
	Low       float64   `json:"low"`
	Close     float64   `json:"close"`
	Volume    float64   `json:"volume"`
	IsClosed  bool      `json:"isClosed"`
}

// CandlePersister persists closed live candles to SQL Server.
type CandlePersister interface {
	UpsertSymbol(ctx context.Context, sym models.Symbol) (models.Symbol, error)
	UpsertCandle(ctx context.Context, symbolID int64, timeframe string, candle models.Candle, source string) error
}

// YahooLiveFetcher is satisfied by *YahooClient.
type YahooLiveFetcher interface {
	FetchLatest(ctx context.Context, symbol, timeframe string) ([]models.Candle, error)
}

type StreamConfig struct {
	YahooPollInterval time.Duration
	DialTimeout       time.Duration
	InitialBackoff    time.Duration
	MaxBackoff        time.Duration
	WSURLBuilder      func(exchangePair, binanceInterval string) []string
	NetDialContext    func(ctx context.Context, network, addr string) (net.Conn, error)
}

func DefaultStreamConfig() StreamConfig {
	return StreamConfig{
		YahooPollInterval: 20 * time.Second,
		DialTimeout:       3 * time.Second,
		InitialBackoff:    1 * time.Second,
		MaxBackoff:        20 * time.Second,
		WSURLBuilder:      defaultBinanceWSURLs,
	}
}

func defaultBinanceWSURLs(pair, interval string) []string {
	lower := strings.ToLower(pair)
	path := fmt.Sprintf("/ws/%s@kline_%s", lower, interval)
	return []string{
		"wss://stream.binance.com:9443" + path,
		"wss://data-stream.binance.vision" + path,
	}
}

type streamWorker struct {
	resolved Resolved
	tf       string
	cancel   context.CancelFunc
	done     chan struct{}
	subs     map[uint64]chan LiveCandleEvent
}

// StreamHub manages shared upstream Binance WebSocket & Yahoo polling streams,
// maintains the latest candle in memory, persists closed candles, and fans out
// LiveCandleEvent updates to SSE clients and the Bot Engine.
type StreamHub struct {
	yahoo     YahooLiveFetcher
	persister CandlePersister
	cfg       StreamConfig

	mu            sync.Mutex
	nextSubID     uint64
	streams       map[string]*streamWorker
	latest        map[string]LiveCandleEvent
	lastSavedOpen map[string]time.Time
	listeners     map[uint64]func(LiveCandleEvent)
}

func NewStreamHub(yahoo YahooLiveFetcher, persister CandlePersister, cfg StreamConfig) *StreamHub {
	def := DefaultStreamConfig()
	if cfg.YahooPollInterval <= 0 {
		cfg.YahooPollInterval = def.YahooPollInterval
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = def.DialTimeout
	}
	if cfg.InitialBackoff <= 0 {
		cfg.InitialBackoff = def.InitialBackoff
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = def.MaxBackoff
	}
	if cfg.WSURLBuilder == nil {
		cfg.WSURLBuilder = def.WSURLBuilder
	}
	return &StreamHub{
		yahoo:         yahoo,
		persister:     persister,
		cfg:           cfg,
		streams:       make(map[string]*streamWorker),
		latest:        make(map[string]LiveCandleEvent),
		lastSavedOpen: make(map[string]time.Time),
		listeners:     make(map[uint64]func(LiveCandleEvent)),
	}
}

// AddTickListener registers a callback invoked asynchronously on every live candle tick.
func (h *StreamHub) AddTickListener(fn func(LiveCandleEvent)) (remove func()) {
	h.mu.Lock()
	h.nextSubID++
	id := h.nextSubID
	h.listeners[id] = fn
	h.mu.Unlock()

	return func() {
		h.mu.Lock()
		delete(h.listeners, id)
		h.mu.Unlock()
	}
}

// Latest returns the most recently observed candle event in memory for key pair+timeframe.
func (h *StreamHub) Latest(exchangePair, timeframe string) (LiveCandleEvent, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ev, ok := h.latest[streamKey(exchangePair, timeframe)]
	return ev, ok
}

// Subscribe attaches to a live stream for (resolved, timeframe), starting an upstream
// Binance WebSocket or Yahoo poller if one is not already active.
func (h *StreamHub) Subscribe(resolved Resolved, timeframe string) (ch <-chan LiveCandleEvent, unsubscribe func(), err error) {
	canonTF, ok := CanonicalTimeframe(timeframe)
	if !ok {
		return nil, nil, fmt.Errorf("unsupported timeframe %q", timeframe)
	}
	key := streamKey(resolved.ExchangePair, canonTF)

	subCh := make(chan LiveCandleEvent, 64)

	h.mu.Lock()
	h.nextSubID++
	subID := h.nextSubID

	if cached, exists := h.latest[key]; exists {
		subCh <- cached
	}

	w, running := h.streams[key]
	if !running {
		ctx, cancel := context.WithCancel(context.Background())
		w = &streamWorker{
			resolved: resolved,
			tf:       canonTF,
			cancel:   cancel,
			done:     make(chan struct{}),
			subs:     make(map[uint64]chan LiveCandleEvent),
		}
		h.streams[key] = w
		w.subs[subID] = subCh
		h.mu.Unlock()
		go h.runStream(ctx, key, w)
	} else {
		w.subs[subID] = subCh
		h.mu.Unlock()
	}

	unsub := func() {
		h.mu.Lock()
		worker, exists := h.streams[key]
		if !exists {
			h.mu.Unlock()
			return
		}
		if c, ok := worker.subs[subID]; ok {
			delete(worker.subs, subID)
			close(c)
		}
		shouldStop := len(worker.subs) == 0
		if shouldStop {
			delete(h.streams, key)
		}
		h.mu.Unlock()

		if shouldStop {
			worker.cancel()
			<-worker.done
		}
	}

	return subCh, unsub, nil
}

// Close stops all active upstream streams.
func (h *StreamHub) Close() {
	h.mu.Lock()
	workers := make([]*streamWorker, 0, len(h.streams))
	for k, w := range h.streams {
		workers = append(workers, w)
		delete(h.streams, k)
	}
	h.mu.Unlock()

	for _, w := range workers {
		w.cancel()
		<-w.done
	}
}

func (h *StreamHub) runStream(ctx context.Context, key string, w *streamWorker) {
	defer close(w.done)

	switch w.resolved.Source {
	case SourceBinance:
		h.runBinanceWSLoop(ctx, key, w.resolved, w.tf)
	case SourceYahoo:
		h.runYahooPollLoop(ctx, key, w.resolved, w.tf)
	default:
		log.Printf("stream: unsupported source %q for %s", w.resolved.Source, w.resolved.ExchangePair)
	}
}

func (h *StreamHub) runBinanceWSLoop(ctx context.Context, key string, res Resolved, tf string) {
	interval := binanceInterval(tf)
	backoff := h.cfg.InitialBackoff
	preferIdx := 0

	for {
		if ctx.Err() != nil {
			return
		}

		urls := h.cfg.WSURLBuilder(res.ExchangePair, interval)
		if len(urls) == 0 {
			return
		}

		var conn *websocket.Conn
		var dialErr error
		dialer := websocket.Dialer{
			HandshakeTimeout: h.cfg.DialTimeout,
			NetDialContext:   h.cfg.NetDialContext,
		}

		for attempt := 0; attempt < len(urls); attempt++ {
			idx := (preferIdx + attempt) % len(urls)
			target := urls[idx]
			dialCtx, dialCancel := context.WithTimeout(ctx, h.cfg.DialTimeout)
			c, _, err := dialer.DialContext(dialCtx, target, nil)
			dialCancel()
			if err == nil {
				conn = c
				preferIdx = idx
				log.Printf("binance ws connected (%s %s -> %s)", res.ExchangePair, tf, target)
				break
			}
			dialErr = err
			log.Printf("binance ws dial attempt failed (%s %s -> %s): %v", res.ExchangePair, tf, target, err)
		}

		if conn == nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("binance ws dial failed (%s %s): %v; retrying in %s", res.ExchangePair, tf, dialErr, backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = nextBackoff(backoff, h.cfg.MaxBackoff)
			continue
		}

		backoff = h.cfg.InitialBackoff
		h.readBinanceWS(ctx, conn, key, res, tf)
		_ = conn.Close()

		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = nextBackoff(backoff, h.cfg.MaxBackoff)
	}
}

func (h *StreamHub) readBinanceWS(ctx context.Context, conn *websocket.Conn, key string, res Resolved, tf string) {
	doneRead := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-doneRead:
		}
	}()
	defer close(doneRead)

	firstLogged := false
	for {
		if ctx.Err() != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("binance ws read closed (%s %s): %v", res.ExchangePair, tf, err)
			}
			return
		}

		ev, ok := parseBinanceKlineEvent(msg, res.ExchangePair, tf)
		if !ok {
			snippet := string(msg)
			if len(snippet) > 160 {
				snippet = snippet[:160]
			}
			log.Printf("binance ws skipped non-kline frame (%s %s): %s", res.ExchangePair, tf, snippet)
			continue
		}
		if !firstLogged {
			firstLogged = true
			log.Printf("binance ws first kline (%s %s) close=%.4f isClosed=%v", res.ExchangePair, tf, ev.Close, ev.IsClosed)
		}
		h.emit(key, res, ev)
	}
}

func (h *StreamHub) runYahooPollLoop(ctx context.Context, key string, res Resolved, tf string) {
	var prevCandle *models.Candle

	pollOnce := func() {
		if h.yahoo == nil {
			return
		}
		reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		candles, err := h.yahoo.FetchLatest(reqCtx, res.ExchangePair, tf)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("yahoo live poll failed (%s %s): %v", res.ExchangePair, tf, err)
			}
			return
		}
		if len(candles) == 0 {
			return
		}

		latest := candles[len(candles)-1]

		// If the bar advanced since our last poll, emit the just-closed previous bar with isClosed=true.
		if prevCandle != nil && latest.OpenTime.After(prevCandle.OpenTime) {
			closedBar := *prevCandle
			if len(candles) >= 2 && candles[len(candles)-2].OpenTime.Equal(prevCandle.OpenTime) {
				closedBar = candles[len(candles)-2]
			}
			h.emit(key, res, LiveCandleEvent{
				Symbol:    res.ExchangePair,
				Timeframe: tf,
				OpenTime:  closedBar.OpenTime.UTC(),
				Open:      closedBar.Open,
				High:      closedBar.High,
				Low:       closedBar.Low,
				Close:     closedBar.Close,
				Volume:    closedBar.Volume,
				IsClosed:  true,
			})
		}

		cp := latest
		prevCandle = &cp

		h.emit(key, res, LiveCandleEvent{
			Symbol:    res.ExchangePair,
			Timeframe: tf,
			OpenTime:  latest.OpenTime.UTC(),
			Open:      latest.Open,
			High:      latest.High,
			Low:       latest.Low,
			Close:     latest.Close,
			Volume:    latest.Volume,
			IsClosed:  false,
		})
	}

	pollOnce()

	ticker := time.NewTicker(h.cfg.YahooPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pollOnce()
		}
	}
}

func (h *StreamHub) emit(key string, res Resolved, ev LiveCandleEvent) {
	shouldPersist := false

	h.mu.Lock()
	h.latest[key] = ev
	if ev.IsClosed {
		if lastSaved, ok := h.lastSavedOpen[key]; !ok || !lastSaved.Equal(ev.OpenTime) {
			h.lastSavedOpen[key] = ev.OpenTime
			shouldPersist = true
		}
	}
	if w, ok := h.streams[key]; ok {
		for _, ch := range w.subs {
			select {
			case ch <- ev:
			default:
				// Drop oldest unread event to keep live stream non-blocking for slow consumers.
				select {
				case <-ch:
				default:
				}
				select {
				case ch <- ev:
				default:
				}
			}
		}
	}
	listeners := make([]func(LiveCandleEvent), 0, len(h.listeners))
	for _, fn := range h.listeners {
		listeners = append(listeners, fn)
	}
	h.mu.Unlock()

	if shouldPersist && h.persister != nil {
		go h.persistClosedCandle(res, ev)
	}

	for _, fn := range listeners {
		fn(ev)
	}
}

func (h *StreamHub) persistClosedCandle(res Resolved, ev LiveCandleEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sym, err := h.persister.UpsertSymbol(ctx, models.Symbol{
		QueryName:    res.QueryName,
		DisplayName:  res.DisplayName,
		ExchangePair: res.ExchangePair,
		AssetClass:   res.AssetClass,
	})
	if err != nil {
		log.Printf("stream persist symbol (%s): %v", res.ExchangePair, err)
		return
	}

	err = h.persister.UpsertCandle(ctx, sym.ID, ev.Timeframe, models.Candle{
		SymbolID:  sym.ID,
		Timeframe: ev.Timeframe,
		OpenTime:  ev.OpenTime.UTC(),
		Open:      ev.Open,
		High:      ev.High,
		Low:       ev.Low,
		Close:     ev.Close,
		Volume:    ev.Volume,
	}, res.Source)
	if err != nil {
		log.Printf("stream persist candle (%s %s): %v", res.ExchangePair, ev.Timeframe, err)
	}
}

func parseBinanceKlineEvent(raw []byte, fallbackPair, tf string) (LiveCandleEvent, bool) {
	// Use case-sensitive maps instead of a struct because Binance's kline object includes
	// both lowercase and uppercase sibling keys ("l" vs numeric "L", "t" vs "T", "v" vs "V"),
	// which would collide under Go encoding/json's case-insensitive fallback matching.
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return LiveCandleEvent{}, false
	}
	kRaw, ok := top["k"]
	if !ok {
		return LiveCandleEvent{}, false
	}
	var k map[string]json.RawMessage
	if err := json.Unmarshal(kRaw, &k); err != nil {
		return LiveCandleEvent{}, false
	}

	var openMs int64
	if b, ok := k["t"]; !ok || json.Unmarshal(b, &openMs) != nil || openMs == 0 {
		return LiveCandleEvent{}, false
	}

	parseQuoteFloat := func(key string) (float64, bool) {
		b, ok := k[key]
		if !ok {
			return 0, false
		}
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return 0, false
		}
		val, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		return val, true
	}

	o, okO := parseQuoteFloat("o")
	h, okH := parseQuoteFloat("h")
	l, okL := parseQuoteFloat("l")
	c, okC := parseQuoteFloat("c")
	v, okV := parseQuoteFloat("v")
	if !okO || !okH || !okL || !okC || !okV {
		return LiveCandleEvent{}, false
	}

	var closed bool
	if b, ok := k["x"]; ok {
		if err := json.Unmarshal(b, &closed); err != nil {
			return LiveCandleEvent{}, false
		}
	}

	var sym string
	if b, ok := top["s"]; ok {
		_ = json.Unmarshal(b, &sym)
	}
	if sym == "" {
		if b, ok := k["s"]; ok {
			_ = json.Unmarshal(b, &sym)
		}
	}
	if sym == "" {
		sym = fallbackPair
	}

	return LiveCandleEvent{
		Symbol:    sym,
		Timeframe: tf,
		OpenTime:  time.UnixMilli(openMs).UTC(),
		Open:      o,
		High:      h,
		Low:       l,
		Close:     c,
		Volume:    v,
		IsClosed:  closed,
	}, true
}

func streamKey(exchangePair, tf string) string {
	return strings.ToUpper(exchangePair) + ":" + tf
}

func nextBackoff(cur, max time.Duration) time.Duration {
	next := cur * 2
	if next > max {
		return max
	}
	return next
}
