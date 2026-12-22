package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/market"
	"tradebot/internal/meta"
	"tradebot/internal/models"
	"tradebot/internal/notify"
	"tradebot/internal/priceaction"
	"tradebot/internal/risk"
	"tradebot/internal/strategy"
)

const (
	RollingStatsWindow       = 40
	AutoDisableMinSamples    = 20
	AutoDisableMinExpectancy = 0.15
	MaxPredictionHoldBars    = 72
	MaxPendingSetupCandles   = 12
	MaxDecisionLogs          = 30
)

var (
	DefaultWatchSymbols    = []string{"SOLUSDT", "BTCUSDT", "ETHUSDT", "GC=F", "EURUSD=X"}
	DefaultWatchTimeframes = []string{"15m", "1h"}
)

type EngineStore interface {
	TradeStore
	FindSymbolByQuery(ctx context.Context, query string) (*models.Symbol, error)
	GetCandles(ctx context.Context, symbolID int64, timeframe string) ([]models.Candle, error)
	GetDatasetMeta(ctx context.Context, symbolID int64, timeframe string) (*models.DatasetMeta, error)
	InsertPrediction(ctx context.Context, p models.Prediction) (models.Prediction, error)
	ResolvePrediction(ctx context.Context, id int64, status string, actualR, mfe, mae float64, resolvedAt time.Time) error
	ListPendingPredictions(ctx context.Context) ([]models.Prediction, error)
	ListPredictions(ctx context.Context, symbolID int64, timeframe, strategyID, status string, limit int) ([]models.Prediction, error)
	ListResolvedPredictionsWindow(ctx context.Context, symbolID int64, timeframe, strategyID, regime string, limit int) ([]models.Prediction, error)
	GetStrategyStat(ctx context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyStat, error)
	UpsertStrategyStat(ctx context.Context, st models.StrategyStat) (models.StrategyStat, error)
	ListStrategyStats(ctx context.Context, symbolID int64, timeframe, strategyID string) ([]models.StrategyStat, error)
	ListValidationRuns(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error)
}

type HistoryFetcher interface {
	GetOrDownload(ctx context.Context, query, timeframe string, forceRefresh bool) (*models.HistoryResponse, error)
}

type StartOptions struct {
	Symbols         []string `json:"symbols"`
	Timeframes      []string `json:"timeframes"`
	PollIntervalSec int      `json:"pollIntervalSec"`
}

type DecisionLog struct {
	Time       time.Time `json:"time"`
	Symbol     string    `json:"symbol"`
	Timeframe  string    `json:"timeframe"`
	StrategyID string    `json:"strategyId"`
	Action     string    `json:"action"` // "OPENED" | "SKIPPED" | "RESOLVED" | "KILL_SWITCH"
	Reason     string    `json:"reason"`
}

type Status struct {
	Running           bool              `json:"running"`
	Mode              string            `json:"mode"`
	KillSwitchActive  bool              `json:"killSwitchActive"`
	Equity            float64           `json:"equity"`
	CashEquity        float64           `json:"cashEquity"`
	UnrealizedPnL     float64           `json:"unrealizedPnl"`
	DailyPnLPct       float64           `json:"dailyPnlPct"`
	OpenPositionsCount int              `json:"openPositionsCount"`
	OpenPositions     []Position        `json:"openPositions"`
	WatchedSymbols    []string          `json:"watchedSymbols"`
	WatchedTimeframes []string          `json:"watchedTimeframes"`
	ActiveRegimes     map[string]string `json:"activeRegimes"`
	LastTickAt        *time.Time        `json:"lastTickAt,omitempty"`
	LastError         string            `json:"lastError,omitempty"`
	RecentDecisions   []DecisionLog     `json:"recentDecisions"`
}

type KillSwitchResponse struct {
	Status          Status `json:"status"`
	ClosedPositions int    `json:"closedPositions"`
}

type PredictionUpdateEvent struct {
	Event      string            `json:"event"` // "CREATED" | "RESOLVED"
	Prediction models.Prediction `json:"prediction"`
}

type excursionState struct {
	mfe float64
	mae float64
}

type reasonPayload struct {
	Reasons             []string                      `json:"reasons"`
	SignalTime          time.Time                     `json:"signalTime"`
	BlockedBy           string                        `json:"blockedBy,omitempty"`
	HTFBias             string                        `json:"htfBias,omitempty"`
	VolumeZScore        *float64                      `json:"volumeZScore,omitempty"`
	FundingRate         *float64                      `json:"fundingRate,omitempty"`
	OpenInterest        *float64                      `json:"openInterest,omitempty"`
	OrderBookImbalance  *float64                      `json:"orderBookImbalance,omitempty"`
	SpreadBps           *float64                      `json:"spreadBps,omitempty"`
	ConfidenceBreakdown *strategy.ConfidenceBreakdown `json:"confidenceBreakdown,omitempty"`
}

type FundingProvider interface {
	FetchFundingRate(ctx context.Context, exchangePair string) (float64, error)
}

// Notifier delivers optional headless alerts (e.g. Telegram).
type Notifier interface {
	NotifyTradeOpened(ctx context.Context, a notify.TradeOpenedAlert) error
	NotifyTradeClosed(ctx context.Context, a notify.TradeClosedAlert) error
	NotifyStrategyQuarantined(ctx context.Context, a notify.QuarantineAlert) error
	NotifyKillSwitch(ctx context.Context, a notify.KillSwitchAlert) error
	NotifyDailyDigest(ctx context.Context, d notify.DailyDigest) error
}

type Engine struct {
	store     EngineStore
	feed      HistoryFetcher
	broker    *PaperBroker
	riskMgr   *risk.Manager
	streamHub *market.StreamHub
	funding   FundingProvider
	dataSvc     data.DataService
	metaSel     *meta.Selector
	lifecycle   LifecycleStore
	notifier    Notifier
	riskPctPerR float64
	nowFn       func() time.Time

	mu                 sync.Mutex
	tickMu             sync.Mutex
	running            bool
	killSwitchActive   bool
	cancel             context.CancelFunc
	doneCh             chan struct{}
	watchedSymbols     []string
	watchedTimeframes  []string
	pollInterval       time.Duration
	activeRegimes      map[string]string
	lastEvaluatedBar   map[string]time.Time
	lastTickAt         *time.Time
	lastError          string
	decisions          []DecisionLog
	pendingDirty       bool
	pendingCache       []models.Prediction
	pendingExcursions  map[int64]excursionState
	predSubscribers    map[uint64]chan PredictionUpdateEvent
	nextPredSubID      uint64
	streamUnsubs       []func()
	removeTickListener func()
	lastDigestDate     string
}

func NewEngine(store EngineStore, feed HistoryFetcher, broker *PaperBroker, riskMgr *risk.Manager) *Engine {
	if broker == nil {
		broker = NewPaperBroker(store, 10000.0)
	}
	if riskMgr == nil {
		riskMgr = risk.NewManager(risk.DefaultConfig())
	}
	var ls LifecycleStore
	if cast, ok := store.(LifecycleStore); ok {
		ls = cast
	}
	return &Engine{
		store:             store,
		feed:              feed,
		broker:            broker,
		riskMgr:           riskMgr,
		funding:           market.NewFundingClient(),
		metaSel:           meta.NewSelector(store),
		lifecycle:         ls,
		riskPctPerR:       risk.DefaultConfig().RiskPerTradePct * 100.0,
		nowFn:             func() time.Time { return time.Now().UTC() },
		watchedSymbols:    append([]string(nil), DefaultWatchSymbols...),
		watchedTimeframes: append([]string(nil), DefaultWatchTimeframes...),
		pollInterval:      30 * time.Second,
		activeRegimes:     make(map[string]string),
		lastEvaluatedBar:  make(map[string]time.Time),
		decisions:         make([]DecisionLog, 0, MaxDecisionLogs),
		pendingDirty:      true,
		pendingExcursions: make(map[int64]excursionState),
		predSubscribers:   make(map[uint64]chan PredictionUpdateEvent),
	}
}

func (e *Engine) SetFundingClient(fp FundingProvider) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.funding = fp
}

func (e *Engine) SetDataService(ds data.DataService) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dataSvc = ds
}

func (e *Engine) SetLifecycleStore(ls LifecycleStore) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lifecycle = ls
}

func (e *Engine) SetNotifier(n Notifier) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.notifier = n
}

func (e *Engine) notifyAsync(fn func(ctx context.Context, n Notifier) error) {
	e.mu.Lock()
	n := e.notifier
	e.mu.Unlock()
	if n == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := fn(ctx, n); err != nil {
			log.Printf("notifier error: %v", err)
		}
	}()
}

func (e *Engine) WatchedTargets() (symbols, timeframes []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.watchedSymbols...), append([]string(nil), e.watchedTimeframes...)
}

// AttachStreamHub wires a live StreamHub so every live market tick immediately feeds
// the Outcome Evaluator and keeps watched streams alive while the bot is running.
func (e *Engine) AttachStreamHub(hub *market.StreamHub) {
	e.mu.Lock()
	if e.removeTickListener != nil {
		e.removeTickListener()
		e.removeTickListener = nil
	}
	e.streamHub = hub
	e.mu.Unlock()

	if hub != nil {
		rem := hub.AddTickListener(func(ev market.LiveCandleEvent) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := e.ProcessLiveTick(ctx, ev); err != nil {
				log.Printf("engine live tick error (%s %s): %v", ev.Symbol, ev.Timeframe, err)
			}
		})
		e.mu.Lock()
		e.removeTickListener = rem
		e.mu.Unlock()
	}
}

// SubscribePredictions subscribes to real-time prediction creation and resolution events.
func (e *Engine) SubscribePredictions() (<-chan PredictionUpdateEvent, func()) {
	ch := make(chan PredictionUpdateEvent, 32)
	e.mu.Lock()
	e.nextPredSubID++
	id := e.nextPredSubID
	e.predSubscribers[id] = ch
	e.mu.Unlock()

	return ch, func() {
		e.mu.Lock()
		if sub, ok := e.predSubscribers[id]; ok {
			delete(e.predSubscribers, id)
			close(sub)
		}
		e.mu.Unlock()
	}
}

func (e *Engine) broadcastPrediction(ev PredictionUpdateEvent) {
	e.mu.Lock()
	for _, ch := range e.predSubscribers {
		select {
		case ch <- ev:
		default:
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
	e.mu.Unlock()
}

func (e *Engine) Start(opts StartOptions) (Status, error) {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return e.Status(context.Background())
	}

	if len(opts.Symbols) > 0 {
		cleaned := make([]string, 0, len(opts.Symbols))
		for _, s := range opts.Symbols {
			if t := strings.TrimSpace(s); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		if len(cleaned) > 0 {
			e.watchedSymbols = cleaned
		}
	}
	if len(opts.Timeframes) > 0 {
		cleanedTF := make([]string, 0, len(opts.Timeframes))
		for _, tf := range opts.Timeframes {
			if canon, ok := market.CanonicalTimeframe(tf); ok {
				cleanedTF = append(cleanedTF, canon)
			}
		}
		if len(cleanedTF) > 0 {
			e.watchedTimeframes = cleanedTF
		}
	}
	if opts.PollIntervalSec > 0 {
		e.pollInterval = time.Duration(opts.PollIntervalSec) * time.Second
	}

	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	e.cancel = cancel
	e.doneCh = doneCh
	e.running = true
	e.killSwitchActive = false
	e.lastError = ""
	if e.lastDigestDate == "" {
		e.lastDigestDate = e.nowFn().UTC().Format("2006-01-02")
	}
	interval := e.pollInterval
	symbols := append([]string(nil), e.watchedSymbols...)
	timeframes := append([]string(nil), e.watchedTimeframes...)
	hub := e.streamHub
	e.mu.Unlock()

	reconcileCtx, reconcileCancel := context.WithTimeout(context.Background(), 15*time.Second)
	if resumed, recErr := e.broker.Reconcile(reconcileCtx); recErr != nil {
		log.Printf("engine broker reconcile warning: %v", recErr)
		e.mu.Lock()
		e.lastError = fmt.Sprintf("reconcile: %v", recErr)
		e.mu.Unlock()
	} else if len(resumed) > 0 {
		e.mu.Lock()
		e.pendingDirty = true
		e.mu.Unlock()
		e.logDecision(DecisionLog{
			Time:   e.nowFn(),
			Symbol: "ALL",
			Action: "RECONCILED",
			Reason: fmt.Sprintf("resumed %d open paper position(s) from database", len(resumed)),
		})
	}
	reconcileCancel()

	if hub != nil {
		e.startWatchStreams(hub, symbols, timeframes)
	}

	go e.workerLoop(ctx, doneCh, interval)
	return e.Status(context.Background())
}

func (e *Engine) startWatchStreams(hub *market.StreamHub, symbols, timeframes []string) {
	var unsubs []func()
	for _, symQuery := range symbols {
		res, ok := market.Resolve(symQuery)
		if !ok {
			continue
		}
		for _, tf := range timeframes {
			ch, unsub, err := hub.Subscribe(res, tf)
			if err != nil {
				continue
			}
			// Drain per-subscription channel so buffer doesn't fill; ticks flow via AddTickListener.
			go func(c <-chan market.LiveCandleEvent) {
				for range c {
				}
			}(ch)
			unsubs = append(unsubs, unsub)
		}
	}
	e.mu.Lock()
	e.streamUnsubs = append(e.streamUnsubs, unsubs...)
	e.mu.Unlock()
}

func (e *Engine) stopWatchStreams() {
	e.mu.Lock()
	unsubs := e.streamUnsubs
	e.streamUnsubs = nil
	e.mu.Unlock()
	for _, u := range unsubs {
		u()
	}
}

func (e *Engine) Stop() (Status, error) {
	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		e.stopWatchStreams()
		return e.Status(context.Background())
	}
	cancel := e.cancel
	doneCh := e.doneCh
	e.running = false
	e.mu.Unlock()

	e.stopWatchStreams()
	if cancel != nil {
		cancel()
	}
	if doneCh != nil {
		<-doneCh
	}
	return e.Status(context.Background())
}

func (e *Engine) KillSwitch(ctx context.Context) (KillSwitchResponse, error) {
	e.mu.Lock()
	e.killSwitchActive = true
	cancel := e.cancel
	doneCh := e.doneCh
	wasRunning := e.running
	e.running = false
	e.mu.Unlock()

	e.stopWatchStreams()
	if wasRunning && cancel != nil {
		cancel()
	}
	if wasRunning && doneCh != nil {
		<-doneCh
	}

	e.tickMu.Lock()
	defer e.tickMu.Unlock()

	openPos, err := e.broker.GetOpenPositions(ctx)
	if err != nil {
		return KillSwitchResponse{}, err
	}

	now := e.nowFn()
	closedCount := 0
	for _, pos := range openPos {
		exitPrice := pos.CurrentPrice
		if exitPrice <= 0 {
			exitPrice = pos.EntryPrice
		}
		trade, closeErr := e.broker.ClosePosition(ctx, pos.TradeID, exitPrice, now, "KILL_SWITCH")
		if closeErr != nil {
			return KillSwitchResponse{}, closeErr
		}
		closedCount++
		if pos.PredictionID != nil {
			_ = e.store.ResolvePrediction(ctx, *pos.PredictionID, "EXPIRED", trade.PnLR, 0, 0, now)
		}
	}

	e.mu.Lock()
	e.pendingDirty = true
	e.mu.Unlock()

	e.logDecision(DecisionLog{
		Time:      now,
		Symbol:    "ALL",
		Action:    "KILL_SWITCH",
		Reason:    fmt.Sprintf("kill-switch triggered: stopped worker and closed %d open paper position(s)", closedCount),
	})

	status, err := e.Status(ctx)
	e.notifyAsync(func(nCtx context.Context, n Notifier) error {
		return n.NotifyKillSwitch(nCtx, notify.KillSwitchAlert{
			ClosedPositions: closedCount,
			Equity:          status.Equity,
		})
	})
	return KillSwitchResponse{
		Status:          status,
		ClosedPositions: closedCount,
	}, err
}

func (e *Engine) Status(ctx context.Context) (Status, error) {
	bal, err := e.broker.GetBalance(ctx)
	if err != nil {
		return Status{}, err
	}
	openPos, err := e.broker.GetOpenPositions(ctx)
	if err != nil {
		return Status{}, err
	}

	dailyPct := risk.DailyDrawdownPct(bal.Equity, bal.DailyClosedPnL, bal.UnrealizedPnL)

	e.mu.Lock()
	defer e.mu.Unlock()

	regimes := make(map[string]string, len(e.activeRegimes))
	for k, v := range e.activeRegimes {
		regimes[k] = v
	}
	decisions := make([]DecisionLog, len(e.decisions))
	copy(decisions, e.decisions)

	return Status{
		Running:            e.running,
		Mode:               "PAPER",
		KillSwitchActive:   e.killSwitchActive,
		Equity:             bal.Equity,
		CashEquity:         bal.CashEquity,
		UnrealizedPnL:      bal.UnrealizedPnL,
		DailyPnLPct:        dailyPct,
		OpenPositionsCount: len(openPos),
		OpenPositions:      openPos,
		WatchedSymbols:     append([]string(nil), e.watchedSymbols...),
		WatchedTimeframes:  append([]string(nil), e.watchedTimeframes...),
		ActiveRegimes:      regimes,
		LastTickAt:         e.lastTickAt,
		LastError:          e.lastError,
		RecentDecisions:    decisions,
	}, nil
}

func (e *Engine) workerLoop(ctx context.Context, doneCh chan struct{}, pollInterval time.Duration) {
	defer close(doneCh)

	if err := e.RunTick(ctx); err != nil && ctx.Err() == nil {
		log.Printf("engine initial tick error: %v", err)
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.RunTick(ctx); err != nil && ctx.Err() == nil {
				log.Printf("engine tick error: %v", err)
			}
			if err := e.maybeSendDailyDigest(ctx, e.nowFn()); err != nil && ctx.Err() == nil {
				log.Printf("daily digest error: %v", err)
			}
		}
	}
}

func (e *Engine) maybeSendDailyDigest(ctx context.Context, now time.Time) error {
	nowUTC := now.UTC()
	today := nowUTC.Format("2006-01-02")
	e.mu.Lock()
	last := e.lastDigestDate
	if last == "" {
		e.lastDigestDate = today
		e.mu.Unlock()
		return nil
	}
	if today == last {
		e.mu.Unlock()
		return nil
	}
	e.lastDigestDate = today
	n := e.notifier
	e.mu.Unlock()

	if n == nil {
		return nil
	}
	reportDay := nowUTC.Add(-24 * time.Hour).UTC().Truncate(24 * time.Hour)
	return e.SendDailyDigest(ctx, reportDay)
}

// SendDailyDigest computes and sends the daily 00:00 UTC performance summary for reportDayUTC.
func (e *Engine) SendDailyDigest(ctx context.Context, reportDayUTC time.Time) error {
	e.mu.Lock()
	n := e.notifier
	e.mu.Unlock()
	if n == nil {
		return nil
	}
	bal, err := e.broker.GetBalance(ctx)
	if err != nil {
		return err
	}
	openPos, err := e.broker.GetOpenPositions(ctx)
	if err != nil {
		return err
	}
	preds, err := e.store.ListPredictions(ctx, 0, "", "", "", 500)
	if err != nil {
		return err
	}

	dayStart := reportDayUTC.UTC().Truncate(24 * time.Hour)
	dayEnd := dayStart.Add(24 * time.Hour)
	wins, losses := 0, 0
	for _, p := range preds {
		if p.ResolvedAt == nil {
			continue
		}
		rt := p.ResolvedAt.UTC()
		if rt.Before(dayStart) || !rt.Before(dayEnd) {
			continue
		}
		if p.Status == "WIN" {
			wins++
		} else if p.Status == "LOSS" {
			losses++
		}
	}
	dailyPct := risk.DailyDrawdownPct(bal.Equity, bal.DailyClosedPnL, bal.UnrealizedPnL)
	return n.NotifyDailyDigest(ctx, notify.DailyDigest{
		Date:          dayStart.Format("2006-01-02"),
		Equity:        bal.Equity,
		DailyPnL:      bal.DailyClosedPnL + bal.UnrealizedPnL,
		DailyPnLPct:   dailyPct,
		ClosedTrades:  wins + losses,
		Wins:          wins,
		Losses:        losses,
		OpenPositions: len(openPos),
	})
}

// RunTick refreshes latest candles, grades pending predictions/positions, updates
// rolling StrategyStats, and evaluates strategies on newly closed candles.
func (e *Engine) RunTick(ctx context.Context) error {
	e.tickMu.Lock()
	defer e.tickMu.Unlock()

	e.mu.Lock()
	if e.killSwitchActive {
		e.mu.Unlock()
		return nil
	}
	symbols := append([]string(nil), e.watchedSymbols...)
	timeframes := append([]string(nil), e.watchedTimeframes...)
	dataSvc := e.dataSvc
	e.mu.Unlock()

	now := e.nowFn()
	snapshots := make(map[string]*data.DataSnapshot)
	btcByTF := make(map[string][]models.Candle)
	var tickErrs []string

	// 1. Ensure cache is current and build multi-source DataSnapshots.
	if dataSvc != nil {
		for _, symQuery := range symbols {
			for _, tf := range timeframes {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if e.needsCandleRefresh(ctx, symQuery, tf, now) {
					_, _ = e.feed.GetOrDownload(ctx, symQuery, tf, true)
				}
				if htfTF, reqMTF := strategy.HigherTimeframeFor(tf); reqMTF && e.needsCandleRefresh(ctx, symQuery, htfTF, now) {
					_, _ = e.feed.GetOrDownload(ctx, symQuery, htfTF, true)
				}
				snap, err := dataSvc.GetSnapshot(ctx, symQuery, tf)
				if err != nil {
					tickErrs = append(tickErrs, fmt.Sprintf("%s %s: %v", symQuery, tf, err))
					continue
				}
				if snap == nil {
					continue
				}
				if len(snap.Candles) > 0 {
					e.broker.SetMarkPrice(snap.Symbol.ExchangePair, snap.Candles[len(snap.Candles)-1].Close)
				}
				key := snap.Symbol.ExchangePair + ":" + tf
				snapshots[key] = snap
				if strings.EqualFold(snap.Symbol.ExchangePair, "BTCUSDT") {
					btcByTF[tf] = snap.Candles
				}
			}
		}
	} else {
		datasets := make(map[string]*models.HistoryResponse)
		for _, symQuery := range symbols {
			for _, tf := range timeframes {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				needsRefresh := e.needsCandleRefresh(ctx, symQuery, tf, now)
				hist, err := e.feed.GetOrDownload(ctx, symQuery, tf, needsRefresh)
				if err != nil {
					if needsRefresh {
						if cachedHist, cErr := e.feed.GetOrDownload(ctx, symQuery, tf, false); cErr == nil {
							hist = cachedHist
						}
					}
					if hist == nil {
						tickErrs = append(tickErrs, fmt.Sprintf("%s %s: %v", symQuery, tf, err))
						continue
					}
				}
				if len(hist.Candles) > 0 {
					e.broker.SetMarkPrice(hist.Symbol.ExchangePair, hist.Candles[len(hist.Candles)-1].Close)
				}
				key := hist.Symbol.ExchangePair + ":" + tf
				datasets[key] = hist
				if strings.EqualFold(hist.Symbol.ExchangePair, "BTCUSDT") {
					btcByTF[tf] = hist.Candles
				}
			}
		}
		events := loadEconomicEventsFromEnv()
		for key, hist := range datasets {
			var htfCandles []models.Candle
			htfTF, reqMTF := strategy.HigherTimeframeFor(hist.Timeframe)
			if reqMTF {
				if hHist, ok := datasets[hist.Symbol.ExchangePair+":"+htfTF]; ok {
					htfCandles = hHist.Candles
				} else if hHist, hErr := e.feed.GetOrDownload(ctx, hist.Symbol.ExchangePair, htfTF, e.needsCandleRefresh(ctx, hist.Symbol.ExchangePair, htfTF, now)); hErr == nil && hHist != nil {
					htfCandles = hHist.Candles
				} else if hCandles, cErr := e.store.GetCandles(ctx, hist.Symbol.ID, htfTF); cErr == nil && len(hCandles) > 0 {
					htfCandles = hCandles
				}
			}
			snapshots[key] = &data.DataSnapshot{
				Symbol:       hist.Symbol,
				Timeframe:    hist.Timeframe,
				CapturedAt:   now,
				Candles:      hist.Candles,
				HTFTimeframe: htfTF,
				HTFCandles:   htfCandles,
				MacroEvents:  events,
			}
		}
	}

	// Ensure BTCUSDT candles are available for crypto macro alignment even if not in custom watchlist.
	for _, tf := range timeframes {
		if _, ok := btcByTF[tf]; !ok {
			if btcSym, err := e.store.FindSymbolByQuery(ctx, "BTCUSDT"); err == nil && btcSym != nil {
				if bc, cErr := e.store.GetCandles(ctx, btcSym.ID, tf); cErr == nil && len(bc) > 0 {
					btcByTF[tf] = bc
				}
			}
		}
	}

	// 2. Grade open PENDING predictions & open PaperBroker positions and update StrategyStats.
	if err := e.gradePendingPredictions(ctx, now); err != nil {
		tickErrs = append(tickErrs, fmt.Sprintf("grade predictions: %v", err))
	}

	// 3. Evaluate strategies using pre-fetched DataSnapshots (no HTTP/DB calls inside strategy layer).
	for _, snap := range snapshots {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := e.evaluateSnapshot(ctx, snap, btcByTF[snap.Timeframe], now); err != nil {
			tickErrs = append(tickErrs, fmt.Sprintf("evaluate %s %s: %v", snap.Symbol.ExchangePair, snap.Timeframe, err))
		}
	}

	e.mu.Lock()
	t := now
	e.lastTickAt = &t
	e.lastError = strings.Join(tickErrs, "; ")
	e.mu.Unlock()

	return nil
}

func (e *Engine) needsCandleRefresh(ctx context.Context, symQuery, tf string, now time.Time) bool {
	res, ok := market.Resolve(symQuery)
	if !ok {
		return false
	}
	sym, err := e.store.FindSymbolByQuery(ctx, res.ExchangePair)
	if err != nil || sym == nil {
		return true
	}
	meta, err := e.store.GetDatasetMeta(ctx, sym.ID, tf)
	if err != nil || meta == nil || meta.LastOpenTime == nil {
		return true
	}
	dur := timeframeDuration(tf)
	return now.Sub(meta.LastOpenTime.UTC()) >= dur
}

func (e *Engine) evaluateSnapshot(
	ctx context.Context,
	snap *data.DataSnapshot,
	btcCandles []models.Candle,
	now time.Time,
) error {
	if snap == nil {
		return nil
	}
	sym := snap.Symbol
	tf := snap.Timeframe
	dur := timeframeDuration(tf)
	closed := snap.Candles
	if len(closed) >= 2 && closed[len(closed)-1].OpenTime.UTC().Add(dur).After(now) {
		closed = closed[:len(closed)-1]
	}
	if len(closed) < 30 {
		return nil
	}

	signalBar := closed[len(closed)-1]
	key := sym.ExchangePair + ":" + tf

	e.mu.Lock()
	prevBar, seen := e.lastEvaluatedBar[key]
	fundingClient := e.funding
	e.mu.Unlock()
	if seen && !signalBar.OpenTime.After(prevBar) {
		return nil
	}

	winStart := len(closed) - 300
	if winStart < 0 {
		winStart = 0
	}
	window := closed[winStart:]

	regRes := strategy.ClassifyRegime(window)
	pa := priceaction.AnalyzeDefault(window, tf)

	closedHTF := snap.HTFCandles
	if htfTF, ok := strategy.HigherTimeframeFor(tf); ok && len(snap.HTFCandles) > 0 {
		closedHTF = strategy.CompletedHTFCandles(snap.HTFCandles, strategy.TimeframeDuration(htfTF), signalBar.OpenTime.UTC().Add(dur), 250)
	}

	fundingPtr := snap.FundingRate
	hasFunding := fundingPtr != nil
	filter := strategy.NewMacroFundamentalFilter(snap.MacroEvents, btcCandles)
	if sym.AssetClass == models.AssetCrypto && !hasFunding && fundingClient != nil {
		if rate, fErr := fundingClient.FetchFundingRate(ctx, sym.ExchangePair); fErr == nil {
			fundingPtr = &rate
			hasFunding = true
		}
	}
	if hasFunding && fundingPtr != nil {
		filter.MaxFundingRate = strategy.MaxCrowdedLongFunding
		filter.FundingRates[strings.ToUpper(sym.ExchangePair)] = *fundingPtr
	}

	e.mu.Lock()
	e.activeRegimes[key] = string(regRes.Regime)
	e.lastEvaluatedBar[key] = signalBar.OpenTime
	metaSel := e.metaSel
	e.mu.Unlock()

	if metaSel == nil {
		metaSel = meta.NewSelector(e.store)
	}

	evalSnap := *snap
	evalSnap.Candles = window
	evalSnap.HTFCandles = closedHTF
	evalSnap.FundingRate = fundingPtr
	metaDec, err := metaSel.Evaluate(ctx, &evalSnap, &pa, regRes)
	if err != nil {
		return err
	}

	features := BuildPredictionFeatures(&evalSnap, window, closedHTF, pa, regRes, fundingPtr, signalBar.OpenTime.UTC())
	featuresBytes, _ := json.Marshal(features)
	featuresJSON := string(featuresBytes)

	// Execute weighted Meta-Strategy consensus when LONG or SHORT passes statistical + regime + rolling expectancy gates.
	if metaDec.Decision == meta.DecisionLong || metaDec.Decision == meta.DecisionShort {
		winnerID := metaDec.WinningStrategyID
		dup := false
		if recent, err := e.store.ListPredictions(ctx, sym.ID, tf, winnerID, "", 1); err == nil && len(recent) > 0 {
			if parseSignalTime(recent[0]).Equal(signalBar.OpenTime.UTC()) {
				dup = true
			}
		}
		if !dup {
			dir := strategy.TradeDirection(metaDec.Decision)
			blockedBy := ""
			if allowed, reason := filter.AllowSignal(ctx, sym, dir, now); !allowed {
				blockedBy = "fundamental: " + reason
			}

			var qty float64
			if blockedBy == "" {
				bal, err := e.broker.GetBalance(ctx)
				if err != nil {
					return err
				}
				openPos, err := e.broker.GetOpenPositions(ctx)
				if err != nil {
					return err
				}
				riskPositions := make([]risk.OpenPosition, 0, len(openPos))
				for _, p := range openPos {
					var posCandles []models.Candle
					posTF := p.Timeframe
					if posTF == "" {
						posTF = tf
					}
					if c, cErr := e.store.GetCandles(ctx, p.Symbol.ID, posTF); cErr == nil && len(c) > 0 {
						posCandles = c
					}
					riskPositions = append(riskPositions, risk.OpenPosition{
						Symbol:  p.Symbol,
						Side:    p.Side,
						Candles: posCandles,
					})
				}
				rCheck := e.riskMgr.EvaluateOrder(risk.OrderCheckRequest{
					Symbol:             sym,
					Direction:          string(dir),
					EntryPrice:         metaDec.Entry,
					StopLoss:           metaDec.StopLoss,
					TakeProfit:         metaDec.TakeProfit,
					ATR:                regRes.ATR,
					ExpectedRR:         metaDec.ExpectedRR,
					Confidence:         metaDec.Confidence,
					Equity:             bal.Equity,
					DailyClosedPnL:     bal.DailyClosedPnL,
					DailyUnrealizedPnL: bal.UnrealizedPnL,
					OpenPositions:      riskPositions,
					CandidateCandles:   window,
					Now:                now,
				})
				if !rCheck.Approved {
					blockedBy = "risk: " + rCheck.Reason
				} else {
					qty = rCheck.Quantity
				}
			}

			reasonBytes, _ := json.Marshal(reasonPayload{
				Reasons:            []string{metaDec.ReasonFA},
				SignalTime:         signalBar.OpenTime.UTC(),
				BlockedBy:          blockedBy,
				FundingRate:        snap.FundingRate,
				OpenInterest:       snap.OpenInterest,
				OrderBookImbalance: snap.OrderBookImbalance,
				SpreadBps:          snap.SpreadBps,
			})
			expAt := signalBar.OpenTime.UTC().Add(time.Duration(MaxPendingSetupCandles) * dur)
			pred, err := e.store.InsertPrediction(ctx, models.Prediction{
				SymbolID:     sym.ID,
				Timeframe:    tf,
				StrategyID:   winnerID,
				Regime:       string(regRes.Regime),
				Direction:    string(dir),
				EntryPrice:   metaDec.Entry,
				StopLoss:     metaDec.StopLoss,
				TakeProfit:   metaDec.TakeProfit,
				ExpectedRR:   metaDec.ExpectedRR,
				Confidence:   metaDec.Confidence,
				ReasonJSON:   string(reasonBytes),
				FeaturesJSON: featuresJSON,
				Status:       "PENDING",
				ExpiresAt:    &expAt,
			})
			if err != nil {
				return err
			}
			pred.ExchangePair = sym.ExchangePair
			e.mu.Lock()
			e.pendingDirty = true
			e.mu.Unlock()
			e.broadcastPrediction(PredictionUpdateEvent{Event: "CREATED", Prediction: pred})

			if blockedBy == "" {
				pid := pred.ID
				_, err := e.broker.PlaceOrder(ctx, OrderRequest{
					PredictionID: &pid,
					Symbol:       sym,
					Side:         string(dir),
					Quantity:     qty,
					EntryPrice:   metaDec.Entry,
					StopLoss:     metaDec.StopLoss,
					TakeProfit:   metaDec.TakeProfit,
					OpenedAt:     now,
				})
				if err != nil {
					return err
				}
				e.notifyAsync(func(nCtx context.Context, n Notifier) error {
					return n.NotifyTradeOpened(nCtx, notify.TradeOpenedAlert{
						Symbol:     sym.ExchangePair,
						Timeframe:  tf,
						StrategyID: winnerID,
						Side:       string(dir),
						Entry:      metaDec.Entry,
						StopLoss:   metaDec.StopLoss,
						TakeProfit: metaDec.TakeProfit,
						ExpectedRR: metaDec.ExpectedRR,
						ReasonFA:   metaDec.ReasonFA,
					})
				})
				e.logDecision(DecisionLog{
					Time:       now,
					Symbol:     sym.ExchangePair,
					Timeframe:  tf,
					StrategyID: winnerID,
					Action:     "OPENED",
					Reason:     fmt.Sprintf("meta(%s) %s %s entry=%.4f sl=%.4f tp=%.4f rr=%.2f", winnerID, dir, regRes.Regime, metaDec.Entry, metaDec.StopLoss, metaDec.TakeProfit, metaDec.ExpectedRR),
				})
			} else {
				e.logDecision(DecisionLog{
					Time:       now,
					Symbol:     sym.ExchangePair,
					Timeframe:  tf,
					StrategyID: winnerID,
					Action:     "SKIPPED",
					Reason:     blockedBy,
				})
			}
		}
	}

	// Shadow-journal disabled strategy directional signals (without opening broker orders)
	// so rolling StrategyStats continue calibrating per (Symbol, Timeframe, Strategy, Regime).
	for _, sd := range metaDec.Strategies {
		if sd.Status != meta.StatusDisabled || sd.Vote == strategy.SignalNeutral || sd.ExpectedRR < 2.0 {
			continue
		}
		if recent, err := e.store.ListPredictions(ctx, sym.ID, tf, sd.StrategyID, "", 1); err == nil && len(recent) > 0 {
			if parseSignalTime(recent[0]).Equal(signalBar.OpenTime.UTC()) {
				continue
			}
		}
		reasonBytes, _ := json.Marshal(reasonPayload{
			Reasons:    []string{sd.StrategyReasonFA},
			SignalTime: signalBar.OpenTime.UTC(),
			BlockedBy:  "meta: " + sd.ReasonFA,
		})
		expAt := signalBar.OpenTime.UTC().Add(time.Duration(MaxPendingSetupCandles) * dur)
		pred, err := e.store.InsertPrediction(ctx, models.Prediction{
			SymbolID:     sym.ID,
			Timeframe:    tf,
			StrategyID:   sd.StrategyID,
			Regime:       string(regRes.Regime),
			Direction:    string(sd.Vote),
			EntryPrice:   sd.Entry,
			StopLoss:     sd.StopLoss,
			TakeProfit:   sd.TakeProfit,
			ExpectedRR:   sd.ExpectedRR,
			Confidence:   sd.RawConfidence,
			ReasonJSON:   string(reasonBytes),
			FeaturesJSON: featuresJSON,
			Status:       "PENDING",
			ExpiresAt:    &expAt,
		})
		if err != nil {
			return err
		}
		pred.ExchangePair = sym.ExchangePair
		e.mu.Lock()
		e.pendingDirty = true
		e.mu.Unlock()
		e.broadcastPrediction(PredictionUpdateEvent{Event: "CREATED", Prediction: pred})
	}

	return nil
}

func (e *Engine) gradePendingPredictions(ctx context.Context, now time.Time) error {
	pending, err := e.store.ListPendingPredictions(ctx)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}

	openPositions, err := e.broker.GetOpenPositions(ctx)
	if err != nil {
		return err
	}
	posByPred := make(map[int64]Position)
	for _, p := range openPositions {
		if p.PredictionID != nil {
			posByPred[*p.PredictionID] = p
		}
	}

	candleCache := make(map[string][]models.Candle)
	paCache := make(map[string]priceaction.Analysis)
	type statKey struct {
		symbolID   int64
		timeframe  string
		strategyID string
		regime     string
	}
	dirtyStats := make(map[statKey]struct{})

	for _, p := range pending {
		ck := fmt.Sprintf("%d:%s", p.SymbolID, p.Timeframe)
		candles, ok := candleCache[ck]
		if !ok {
			loaded, cErr := e.store.GetCandles(ctx, p.SymbolID, p.Timeframe)
			if cErr != nil {
				return cErr
			}
			candles = loaded
			candleCache[ck] = candles
		}

		sigTime := parseSignalTime(p)
		_, hasPos := posByPred[p.ID]
		if len(candles) == 0 {
			if !hasPos && p.ExpiresAt != nil && !now.Before(*p.ExpiresAt) {
				if err := e.store.ResolvePrediction(ctx, p.ID, "EXPIRED", 0, 0, 0, now); err != nil {
					return err
				}
				p.Status = "EXPIRED"
				z := 0.0
				p.ActualR = &z
				tRes := now
				p.ResolvedAt = &tRes
				e.mu.Lock()
				e.pendingDirty = true
				delete(e.pendingExcursions, p.ID)
				e.mu.Unlock()
				e.broadcastPrediction(PredictionUpdateEvent{Event: "RESOLVED", Prediction: p})
			}
			continue
		}

		paAnalysis, hasPA := paCache[ck]
		if !hasPA && !hasPos {
			winStart := len(candles) - 500
			if winStart < 0 {
				winStart = 0
			}
			paAnalysis = priceaction.AnalyzeDefault(candles[winStart:], p.Timeframe)
			paCache[ck] = paAnalysis
		}

		riskDist := math.Abs(p.EntryPrice - p.StopLoss)
		if riskDist <= 0 {
			continue
		}

		var (
			resolved    bool
			status      string
			exitPrice   float64
			resolvedAt  time.Time
			mfe, mae    float64
			barsElapsed int
		)
		triggered := hasPos

		for _, c := range candles {
			if !c.OpenTime.After(sigTime) {
				continue
			}
			barsElapsed++

			if !triggered {
				if hasOppositeStructureBreak(paAnalysis, p.Direction, sigTime, c.OpenTime) {
					resolved, status, exitPrice, resolvedAt = true, "EXPIRED", p.EntryPrice, c.OpenTime.UTC()
					break
				}
				if c.Low <= p.EntryPrice && p.EntryPrice <= c.High {
					triggered = true
				} else {
					if barsElapsed >= MaxPendingSetupCandles || (p.ExpiresAt != nil && !c.OpenTime.Before(*p.ExpiresAt)) {
						resolved, status, exitPrice, resolvedAt = true, "EXPIRED", p.EntryPrice, c.OpenTime.UTC()
						break
					}
					continue
				}
			}

			if p.Direction == "LONG" {
				if fav := (c.High - p.EntryPrice) / riskDist; fav > mfe {
					mfe = fav
				}
				if adv := (p.EntryPrice - c.Low) / riskDist; adv > mae {
					mae = adv
				}
				// Conservative SL-first check if both SL and TP hit on the same bar.
				if c.Low <= p.StopLoss {
					resolved, status, exitPrice, resolvedAt = true, "LOSS", p.StopLoss, c.OpenTime.UTC()
					break
				}
				if c.High >= p.TakeProfit {
					resolved, status, exitPrice, resolvedAt = true, "WIN", p.TakeProfit, c.OpenTime.UTC()
					break
				}
			} else {
				if fav := (p.EntryPrice - c.Low) / riskDist; fav > mfe {
					mfe = fav
				}
				if adv := (c.High - p.EntryPrice) / riskDist; adv > mae {
					mae = adv
				}
				if c.High >= p.StopLoss {
					resolved, status, exitPrice, resolvedAt = true, "LOSS", p.StopLoss, c.OpenTime.UTC()
					break
				}
				if c.Low <= p.TakeProfit {
					resolved, status, exitPrice, resolvedAt = true, "WIN", p.TakeProfit, c.OpenTime.UTC()
					break
				}
			}

			if barsElapsed >= MaxPredictionHoldBars {
				resolved, status, exitPrice, resolvedAt = true, "EXPIRED", c.Close, c.OpenTime.UTC()
				break
			}
		}

		if !resolved && !triggered && p.ExpiresAt != nil && !now.Before(*p.ExpiresAt) {
			resolved, status, exitPrice, resolvedAt = true, "EXPIRED", p.EntryPrice, now
		}

		if !resolved {
			continue
		}

		actualR := (exitPrice - p.EntryPrice) / riskDist
		if p.Direction == "SHORT" {
			actualR = (p.EntryPrice - exitPrice) / riskDist
		}

		if pos, hasPos := posByPred[p.ID]; hasPos {
			trade, closeErr := e.broker.ClosePosition(ctx, pos.TradeID, exitPrice, resolvedAt, status)
			if closeErr != nil {
				return closeErr
			}
			actualR = trade.PnLR
			pair := p.ExchangePair
			e.notifyAsync(func(nCtx context.Context, n Notifier) error {
				return n.NotifyTradeClosed(nCtx, notify.TradeClosedAlert{
					Symbol:     pair,
					Timeframe:  p.Timeframe,
					StrategyID: p.StrategyID,
					Side:       p.Direction,
					Status:     status,
					PnLR:       trade.PnLR,
					PnL:        trade.PnL,
				})
			})
		}

		if err := e.store.ResolvePrediction(ctx, p.ID, status, actualR, mfe, mae, resolvedAt); err != nil {
			return err
		}

		p.Status = status
		p.ActualR = &actualR
		p.MFE = &mfe
		p.MAE = &mae
		tRes := resolvedAt
		p.ResolvedAt = &tRes

		e.mu.Lock()
		e.pendingDirty = true
		delete(e.pendingExcursions, p.ID)
		e.mu.Unlock()

		e.broadcastPrediction(PredictionUpdateEvent{Event: "RESOLVED", Prediction: p})

		e.logDecision(DecisionLog{
			Time:       now,
			Symbol:     p.ExchangePair,
			Timeframe:  p.Timeframe,
			StrategyID: p.StrategyID,
			Action:     "RESOLVED",
			Reason:     fmt.Sprintf("%s %s actualR=%.2f mfe=%.2f mae=%.2f", p.Direction, status, actualR, mfe, mae),
		})

		dirtyStats[statKey{
			symbolID:   p.SymbolID,
			timeframe:  p.Timeframe,
			strategyID: p.StrategyID,
			regime:     p.Regime,
		}] = struct{}{}
	}

	for sk := range dirtyStats {
		if err := e.recalculateStrategyStat(ctx, sk.symbolID, sk.timeframe, sk.strategyID, sk.regime); err != nil {
			return err
		}
	}

	return nil
}

// ProcessLiveTick updates mark prices and immediately evaluates open PENDING / active PAPER
// predictions against real-time ticks (checking SL/TP hits without waiting for candle close).
func (e *Engine) ProcessLiveTick(ctx context.Context, ev market.LiveCandleEvent) error {
	if ev.Close <= 0 {
		return nil
	}
	e.broker.SetMarkPrice(ev.Symbol, ev.Close)

	e.mu.Lock()
	if e.killSwitchActive {
		e.mu.Unlock()
		return nil
	}
	dirty := e.pendingDirty
	hasMatch := false
	if !dirty {
		for _, p := range e.pendingCache {
			if strings.EqualFold(p.ExchangePair, ev.Symbol) {
				hasMatch = true
				break
			}
		}
	}
	e.mu.Unlock()

	if !dirty && !hasMatch {
		return nil
	}

	e.tickMu.Lock()
	defer e.tickMu.Unlock()

	e.mu.Lock()
	dirty = e.pendingDirty
	e.mu.Unlock()

	if dirty {
		pending, err := e.store.ListPendingPredictions(ctx)
		if err != nil {
			return err
		}
		e.mu.Lock()
		e.pendingCache = pending
		e.pendingDirty = false
		e.mu.Unlock()
	}

	e.mu.Lock()
	candidates := make([]models.Prediction, 0)
	for _, p := range e.pendingCache {
		if strings.EqualFold(p.ExchangePair, ev.Symbol) {
			candidates = append(candidates, p)
		}
	}
	e.mu.Unlock()

	if len(candidates) == 0 {
		return nil
	}

	openPositions, err := e.broker.GetOpenPositions(ctx)
	if err != nil {
		return err
	}
	posByPred := make(map[int64]Position)
	for _, pos := range openPositions {
		if pos.PredictionID != nil {
			posByPred[*pos.PredictionID] = pos
		}
	}

	tickTime := e.nowFn()
	if ev.OpenTime.After(tickTime) {
		tickTime = ev.OpenTime.UTC()
	}

	for _, p := range candidates {
		sigTime := parseSignalTime(p)
		var allowTick bool
		if ev.Timeframe == p.Timeframe {
			allowTick = ev.OpenTime.After(sigTime)
		} else {
			allowTick = !ev.OpenTime.Before(sigTime.Add(timeframeDuration(p.Timeframe)))
		}
		if !allowTick {
			continue
		}

		riskDist := math.Abs(p.EntryPrice - p.StopLoss)
		if riskDist <= 0 {
			continue
		}

		e.mu.Lock()
		exc := e.pendingExcursions[p.ID]
		e.mu.Unlock()

		high := math.Max(ev.High, ev.Close)
		low := math.Min(ev.Low, ev.Close)
		if high <= 0 {
			high = ev.Close
		}
		if low <= 0 {
			low = ev.Close
		}

		var (
			resolved  bool
			status    string
			exitPrice float64
		)

		if p.Direction == "LONG" {
			if fav := (high - p.EntryPrice) / riskDist; fav > exc.mfe {
				exc.mfe = fav
			}
			if adv := (p.EntryPrice - low) / riskDist; adv > exc.mae {
				exc.mae = adv
			}
			if low <= p.StopLoss {
				resolved, status, exitPrice = true, "LOSS", p.StopLoss
			} else if high >= p.TakeProfit {
				resolved, status, exitPrice = true, "WIN", p.TakeProfit
			}
		} else {
			if fav := (p.EntryPrice - low) / riskDist; fav > exc.mfe {
				exc.mfe = fav
			}
			if adv := (high - p.EntryPrice) / riskDist; adv > exc.mae {
				exc.mae = adv
			}
			if high >= p.StopLoss {
				resolved, status, exitPrice = true, "LOSS", p.StopLoss
			} else if low <= p.TakeProfit {
				resolved, status, exitPrice = true, "WIN", p.TakeProfit
			}
		}

		e.mu.Lock()
		e.pendingExcursions[p.ID] = exc
		e.mu.Unlock()

		if !resolved {
			continue
		}

		actualR := (exitPrice - p.EntryPrice) / riskDist
		if p.Direction == "SHORT" {
			actualR = (p.EntryPrice - exitPrice) / riskDist
		}

		if pos, hasPos := posByPred[p.ID]; hasPos {
			trade, closeErr := e.broker.ClosePosition(ctx, pos.TradeID, exitPrice, tickTime, status)
			if closeErr != nil {
				return closeErr
			}
			actualR = trade.PnLR
			pair := p.ExchangePair
			e.notifyAsync(func(nCtx context.Context, n Notifier) error {
				return n.NotifyTradeClosed(nCtx, notify.TradeClosedAlert{
					Symbol:     pair,
					Timeframe:  p.Timeframe,
					StrategyID: p.StrategyID,
					Side:       p.Direction,
					Status:     status,
					PnLR:       trade.PnLR,
					PnL:        trade.PnL,
				})
			})
		}

		if err := e.store.ResolvePrediction(ctx, p.ID, status, actualR, exc.mfe, exc.mae, tickTime); err != nil {
			return err
		}

		p.Status = status
		p.ActualR = &actualR
		p.MFE = &exc.mfe
		p.MAE = &exc.mae
		tRes := tickTime
		p.ResolvedAt = &tRes

		e.mu.Lock()
		e.pendingDirty = true
		delete(e.pendingExcursions, p.ID)
		e.mu.Unlock()

		e.logDecision(DecisionLog{
			Time:       tickTime,
			Symbol:     p.ExchangePair,
			Timeframe:  p.Timeframe,
			StrategyID: p.StrategyID,
			Action:     "RESOLVED",
			Reason:     fmt.Sprintf("live %s %s actualR=%.2f mfe=%.2f mae=%.2f", p.Direction, status, actualR, exc.mfe, exc.mae),
		})

		e.broadcastPrediction(PredictionUpdateEvent{Event: "RESOLVED", Prediction: p})

		if err := e.recalculateStrategyStat(ctx, p.SymbolID, p.Timeframe, p.StrategyID, p.Regime); err != nil {
			return err
		}
	}

	return nil
}

func (e *Engine) recalculateStrategyStat(ctx context.Context, symbolID int64, timeframe, strategyID, regime string) error {
	preds, err := e.store.ListResolvedPredictionsWindow(ctx, symbolID, timeframe, strategyID, regime, RollingStatsWindow)
	if err != nil {
		return err
	}
	if len(preds) == 0 {
		return nil
	}

	// Process oldest-to-newest for drawdown calculation.
	sort.Slice(preds, func(i, j int) bool {
		ti, tj := preds[i].CreatedAt, preds[j].CreatedAt
		if preds[i].ResolvedAt != nil {
			ti = *preds[i].ResolvedAt
		}
		if preds[j].ResolvedAt != nil {
			tj = *preds[j].ResolvedAt
		}
		if ti.Equal(tj) {
			return preds[i].ID < preds[j].ID
		}
		return ti.Before(tj)
	})

	var (
		wins, losses              int
		sumWinR, sumAbsLossR      float64
		cumR, peakR, maxDrawdownR float64
	)

	for _, p := range preds {
		if p.Status == "EXPIRED" && (p.ActualR == nil || *p.ActualR == 0) {
			continue
		}
		r := 0.0
		if p.ActualR != nil {
			r = *p.ActualR
		}
		if r > 0 {
			wins++
			sumWinR += r
		} else {
			losses++
			sumAbsLossR += math.Abs(r)
		}
		cumR += r
		if cumR > peakR {
			peakR = cumR
		}
		if dd := peakR - cumR; dd > maxDrawdownR {
			maxDrawdownR = dd
		}
	}

	n := wins + losses
	if n == 0 {
		return nil
	}
	pWin := float64(wins) / float64(n)
	pLoss := float64(losses) / float64(n)
	avgWinR := 0.0
	if wins > 0 {
		avgWinR = sumWinR / float64(wins)
	}
	avgLossR := 0.0
	if losses > 0 {
		avgLossR = sumAbsLossR / float64(losses)
	}
	expectancyR := pWin*avgWinR - pLoss*avgLossR

	pf := 0.0
	if sumAbsLossR > 0 {
		pf = sumWinR / sumAbsLossR
	} else if sumWinR > 0 {
		pf = 99.99
	}

	enabled := true
	if n >= AutoDisableMinSamples && expectancyR < AutoDisableMinExpectancy {
		enabled = false
	}

	// Evaluate live auto-quarantine rules against latest ValidationRun MC P95 Drawdown
	// and rolling 20-trade ExpectancyR < 0.0.
	rolling20Exp, rolling20Count := computeExpectancyFromPredictions(preds, QuarantineMinSamples)
	liveDDPct := maxDrawdownR * e.riskPctPerR
	var latestVal *db.ValidationRun
	if runs, rErr := e.store.ListValidationRuns(ctx, symbolID, timeframe, strategyID, 1); rErr == nil && len(runs) > 0 {
		vr := runs[0]
		latestVal = &vr
	}
	mcP95DD := 0.0
	valOK := true
	if latestVal != nil {
		mcP95DD = latestVal.MonteCarloP95Drawdown
		valOK = latestVal.Approved || isLivePaperValidationRun(latestVal)
	}

	stat := models.StrategyStat{
		SymbolID:     symbolID,
		Timeframe:    timeframe,
		StrategyID:   strategyID,
		Regime:       regime,
		SampleSize:   n,
		WinRate:      pWin,
		AvgWinR:      avgWinR,
		AvgLossR:     avgLossR,
		ExpectancyR:  expectancyR,
		ProfitFactor: pf,
		MaxDrawdownR: maxDrawdownR,
		IsEnabled:    enabled,
	}

	toState, lcReason, shouldQuarantine := evaluateLifecycleState(valOK, mcP95DD, stat, liveDDPct, rolling20Exp, rolling20Count)
	if shouldQuarantine {
		stat.IsEnabled = false
	}

	if _, err = e.store.UpsertStrategyStat(ctx, stat); err != nil {
		return err
	}

	e.mu.Lock()
	ls := e.lifecycle
	e.mu.Unlock()
	if ls != nil && toState != "" {
		prev, pErr := ls.GetLatestLifecycleEvent(ctx, symbolID, timeframe, strategyID, regime)
		if pErr == nil && (prev == nil || prev.ToState != toState) {
			fromState := "NONE"
			if prev != nil {
				fromState = prev.ToState
			}
			_, _ = ls.InsertLifecycleEvent(ctx, models.StrategyLifecycleEvent{
				SymbolID:    symbolID,
				Timeframe:   timeframe,
				StrategyID:  strategyID,
				Regime:      regime,
				FromState:   fromState,
				ToState:     toState,
				Reason:      lcReason,
				ExpectancyR: roundFeat4(rolling20Exp),
				DrawdownPct: roundFeat4(liveDDPct),
				MCP95DDPct:  roundFeat4(mcP95DD),
				SampleSize:  rolling20Count,
			})
			e.logDecision(DecisionLog{
				Time:       e.nowFn(),
				Timeframe:  timeframe,
				StrategyID: strategyID,
				Action:     "LIFECYCLE",
				Reason:     fmt.Sprintf("%s -> %s (%s): %s", fromState, toState, regime, lcReason),
			})
			if toState == models.LifecycleQuarantined {
				e.notifyAsync(func(nCtx context.Context, n Notifier) error {
					return n.NotifyStrategyQuarantined(nCtx, notify.QuarantineAlert{
						Timeframe:  timeframe,
						StrategyID: strategyID,
						Regime:     regime,
						Reason:     lcReason,
					})
				})
			}
		}
	}
	return nil
}

func (e *Engine) ListPredictions(ctx context.Context, symbolQuery, timeframe, strategyID, status string, limit int) ([]models.Prediction, error) {
	var symbolID int64
	if q := strings.TrimSpace(symbolQuery); q != "" {
		if res, ok := market.Resolve(q); ok {
			sym, err := e.store.FindSymbolByQuery(ctx, res.ExchangePair)
			if err != nil {
				return nil, err
			}
			if sym == nil {
				return []models.Prediction{}, nil
			}
			symbolID = sym.ID
		}
	}
	return e.store.ListPredictions(ctx, symbolID, timeframe, strategyID, status, limit)
}

func (e *Engine) ListStrategyStats(ctx context.Context, symbolQuery, timeframe, strategyID string) ([]models.StrategyStat, error) {
	var symbolID int64
	if q := strings.TrimSpace(symbolQuery); q != "" {
		if res, ok := market.Resolve(q); ok {
			sym, err := e.store.FindSymbolByQuery(ctx, res.ExchangePair)
			if err != nil {
				return nil, err
			}
			if sym == nil {
				return []models.StrategyStat{}, nil
			}
			symbolID = sym.ID
		}
	}
	return e.store.ListStrategyStats(ctx, symbolID, timeframe, strategyID)
}

func (e *Engine) logDecision(d DecisionLog) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.decisions = append([]DecisionLog{d}, e.decisions...)
	if len(e.decisions) > MaxDecisionLogs {
		e.decisions = e.decisions[:MaxDecisionLogs]
	}
}

func parseSignalTime(p models.Prediction) time.Time {
	var payload reasonPayload
	if p.ReasonJSON != "" && json.Unmarshal([]byte(p.ReasonJSON), &payload) == nil && !payload.SignalTime.IsZero() {
		return payload.SignalTime.UTC()
	}
	return p.CreatedAt.UTC()
}

func timeframeDuration(tf string) time.Duration {
	return strategy.TimeframeDuration(tf)
}

func hasOppositeStructureBreak(pa priceaction.Analysis, direction string, sigTime, barTime time.Time) bool {
	opp := priceaction.DirectionBearish
	if strings.EqualFold(direction, "SHORT") {
		opp = priceaction.DirectionBullish
	}
	for _, ev := range pa.StructureEvents {
		if ev.Direction == opp && ev.Time.After(sigTime) && !ev.Time.After(barTime) {
			return true
		}
	}
	return false
}

func loadEconomicEventsFromEnv() []strategy.EconomicEvent {
	path := strings.TrimSpace(os.Getenv("ECONOMIC_CALENDAR_PATH"))
	if path == "" {
		return nil
	}
	events, err := strategy.LoadEventsFromFile(path)
	if err != nil {
		return nil
	}
	return events
}
