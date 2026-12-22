package engine

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"tradebot/internal/db"
	"tradebot/internal/market"
	"tradebot/internal/meta"
	"tradebot/internal/models"
	"tradebot/internal/notify"
	"tradebot/internal/risk"
	"tradebot/internal/validation"
)

const (
	DefaultRevalidationInterval = 7 * 24 * time.Hour
	QuarantineMinSamples        = 20
	QuarantineMaxExpectancyR    = 0.0
	DefaultRevalidationFolds    = 3
)

// LifecycleStore persists and queries strategy lifecycle state transitions.
type LifecycleStore interface {
	InsertLifecycleEvent(ctx context.Context, ev models.StrategyLifecycleEvent) (models.StrategyLifecycleEvent, error)
	ListLifecycleEvents(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]models.StrategyLifecycleEvent, error)
	GetLatestLifecycleEvent(ctx context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyLifecycleEvent, error)
}

// ValidationRunner matches *validation.Service for Walk-Forward revalidation.
type ValidationRunner interface {
	ValidateAndSave(ctx context.Context, req validation.ValidateRequest) (*validation.ValidateResponse, error)
}

type RevalidateAllResponse struct {
	StartedAt        time.Time                       `json:"startedAt"`
	FinishedAt       time.Time                       `json:"finishedAt"`
	SymbolsRefreshed int                             `json:"symbolsRefreshed"`
	ValidationsRun   int                             `json:"validationsRun"`
	ApprovedCount    int                             `json:"approvedCount"`
	Transitions      []models.StrategyLifecycleEvent `json:"transitions"`
	Errors           []string                        `json:"errors,omitempty"`
}

// LifecycleScheduler periodically refreshes cached candles, re-runs Walk-Forward validation
// across all 16 strategies, auto-quarantines degrading strategies, and records lifecycle
// transitions (PROVISIONAL -> ACTIVE -> QUARANTINED) to dbo.StrategyLifecycleEvents.
type LifecycleScheduler struct {
	engine      *Engine
	store       EngineStore
	lifecycle   LifecycleStore
	feed        HistoryFetcher
	validator   ValidationRunner
	interval    time.Duration
	riskPctPerR float64
	nowFn       func() time.Time

	mu          sync.Mutex
	runMu       sync.Mutex
	running     bool
	cancel      context.CancelFunc
	doneCh      chan struct{}
	lastRunAt   *time.Time
	lastSummary *RevalidateAllResponse
}

func NewLifecycleScheduler(
	eng *Engine,
	store EngineStore,
	lifecycle LifecycleStore,
	feed HistoryFetcher,
	validator ValidationRunner,
	interval time.Duration,
) *LifecycleScheduler {
	if interval <= 0 {
		interval = DefaultRevalidationInterval
	}
	if lifecycle == nil {
		if ls, ok := store.(LifecycleStore); ok {
			lifecycle = ls
		}
	}
	return &LifecycleScheduler{
		engine:      eng,
		store:       store,
		lifecycle:   lifecycle,
		feed:        feed,
		validator:   validator,
		interval:    interval,
		riskPctPerR: risk.DefaultConfig().RiskPerTradePct * 100.0,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

func (s *LifecycleScheduler) Start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	s.running = true
	s.cancel = cancel
	s.doneCh = doneCh
	interval := s.interval
	s.mu.Unlock()

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runCtx, runCancel := context.WithTimeout(ctx, 10*time.Minute)
				if _, err := s.RevalidateAll(runCtx); err != nil && ctx.Err() == nil {
					log.Printf("lifecycle scheduler weekly revalidation error: %v", err)
				}
				runCancel()
			}
		}
	}()
}

func (s *LifecycleScheduler) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	cancel := s.cancel
	doneCh := s.doneCh
	s.running = false
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if doneCh != nil {
		<-doneCh
	}
}

func (s *LifecycleScheduler) LastSummary() (*time.Time, *RevalidateAllResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastRunAt, s.lastSummary
}

func (s *LifecycleScheduler) RevalidateAll(ctx context.Context) (*RevalidateAllResponse, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	if s.validator == nil {
		return nil, fmt.Errorf("validation service is not initialized")
	}

	startedAt := s.nowFn()
	symbols := append([]string(nil), DefaultWatchSymbols...)
	timeframes := append([]string(nil), DefaultWatchTimeframes...)
	if s.engine != nil {
		ws, wtf := s.engine.WatchedTargets()
		if len(ws) > 0 {
			symbols = ws
		}
		if len(wtf) > 0 {
			timeframes = wtf
		}
	}

	resp := &RevalidateAllResponse{
		StartedAt:   startedAt,
		Transitions: make([]models.StrategyLifecycleEvent, 0),
	}

	for _, symQuery := range symbols {
		for _, tf := range timeframes {
			if ctx.Err() != nil {
				return resp, ctx.Err()
			}

			// 1. Refresh cached candles from upstream (forceRefresh=true).
			if s.feed != nil {
				if _, err := s.feed.GetOrDownload(ctx, symQuery, tf, true); err != nil {
					resp.Errors = append(resp.Errors, fmt.Sprintf("refresh %s %s: %v", symQuery, tf, err))
				} else {
					resp.SymbolsRefreshed++
				}
				if htfTF, ok := validationHigherTimeframeForScheduler(tf); ok {
					_, _ = s.feed.GetOrDownload(ctx, symQuery, htfTF, true)
				}
			}

			// 2. Run Walk-Forward validation for all 16 strategies.
			valResp, err := s.validator.ValidateAndSave(ctx, validation.ValidateRequest{
				Symbol:     symQuery,
				Timeframe:  tf,
				StrategyID: "all",
				Folds:      DefaultRevalidationFolds,
			})
			if err != nil {
				resp.Errors = append(resp.Errors, fmt.Sprintf("validate %s %s: %v", symQuery, tf, err))
				continue
			}
			if valResp == nil {
				continue
			}

			resp.ValidationsRun += len(valResp.Results)
			resp.ApprovedCount += valResp.ApprovedCount

			symID := valResp.Symbol.ID
			pair := valResp.Symbol.ExchangePair
			if pair == "" {
				if resolved, ok := market.Resolve(symQuery); ok {
					pair = resolved.ExchangePair
				}
			}
			if symID == 0 && s.store != nil && pair != "" {
				if found, fErr := s.store.FindSymbolByQuery(ctx, pair); fErr == nil && found != nil {
					symID = found.ID
				}
			}

			// 3. Evaluate lifecycle transitions & auto-quarantine rules for each strategy.
			for _, vr := range valResp.Results {
				if s.store == nil || symID == 0 {
					continue
				}
				stats, stErr := s.store.ListStrategyStats(ctx, symID, tf, vr.StrategyID)
				if stErr != nil {
					resp.Errors = append(resp.Errors, fmt.Sprintf("stats %s %s %s: %v", pair, tf, vr.StrategyID, stErr))
					continue
				}

				isLivePaper := vr.Status == validation.StatusLivePaperRequired || vr.RequiresLiveTelemetry
				valOK := vr.Approved || isLivePaper
				mcP95DD := vr.MonteCarlo.P95MaxDrawdownPct

				if len(stats) == 0 {
					if valOK {
						ev, recorded, err := s.recordTransitionIfChanged(ctx, symID, pair, tf, vr.StrategyID, "", models.LifecycleProvisional,
							fmt.Sprintf("validated (%s) with 0 live samples; starting PROVISIONAL", statusLabel(vr.Status)),
							0, 0, mcP95DD, 0)
						if err != nil {
							resp.Errors = append(resp.Errors, fmt.Sprintf("lifecycle %s %s %s: %v", pair, tf, vr.StrategyID, err))
						} else if recorded {
							resp.Transitions = append(resp.Transitions, ev)
						}
					}
					continue
				}

				for _, st := range stats {
					liveDDPct := st.MaxDrawdownR * s.riskPctPerR
					rolling20Exp, rolling20Count := s.rollingExpectancy(ctx, symID, tf, vr.StrategyID, st.Regime, QuarantineMinSamples)
					if rolling20Count == 0 {
						rolling20Exp = st.ExpectancyR
						rolling20Count = st.SampleSize
					}
					toState, reason, shouldDisable := evaluateLifecycleState(valOK, mcP95DD, st, liveDDPct, rolling20Exp, rolling20Count)
					if shouldDisable && st.IsEnabled {
						st.IsEnabled = false
						if _, uErr := s.store.UpsertStrategyStat(ctx, st); uErr != nil {
							resp.Errors = append(resp.Errors, fmt.Sprintf("quarantine upsert %s %s %s %s: %v", pair, tf, vr.StrategyID, st.Regime, uErr))
						}
					}
					if toState == "" {
						continue
					}
					ev, recorded, err := s.recordTransitionIfChanged(ctx, symID, pair, tf, vr.StrategyID, st.Regime, toState, reason, rolling20Exp, liveDDPct, mcP95DD, rolling20Count)
					if err != nil {
						resp.Errors = append(resp.Errors, fmt.Sprintf("lifecycle %s %s %s %s: %v", pair, tf, vr.StrategyID, st.Regime, err))
					} else if recorded {
						resp.Transitions = append(resp.Transitions, ev)
					}
				}
			}
		}
	}

	finishedAt := s.nowFn()
	resp.FinishedAt = finishedAt
	s.mu.Lock()
	s.lastRunAt = &finishedAt
	s.lastSummary = resp
	s.mu.Unlock()
	return resp, nil
}

func (s *LifecycleScheduler) rollingExpectancy(ctx context.Context, symbolID int64, timeframe, strategyID, regime string, window int) (float64, int) {
	if s.store == nil {
		return 0, 0
	}
	preds, err := s.store.ListResolvedPredictionsWindow(ctx, symbolID, timeframe, strategyID, regime, window)
	if err != nil || len(preds) == 0 {
		return 0, 0
	}
	return computeExpectancyFromPredictions(preds, window)
}

func (s *LifecycleScheduler) recordTransitionIfChanged(
	ctx context.Context,
	symbolID int64,
	pair, timeframe, strategyID, regime, toState, reason string,
	expectancyR, drawdownPct, mcP95DDPct float64,
	sampleSize int,
) (models.StrategyLifecycleEvent, bool, error) {
	if s.lifecycle == nil {
		return models.StrategyLifecycleEvent{}, false, nil
	}
	prev, err := s.lifecycle.GetLatestLifecycleEvent(ctx, symbolID, timeframe, strategyID, regime)
	if err != nil {
		return models.StrategyLifecycleEvent{}, false, err
	}
	fromState := "NONE"
	if prev != nil {
		if prev.ToState == toState {
			return models.StrategyLifecycleEvent{}, false, nil
		}
		fromState = prev.ToState
	}

	ev, err := s.lifecycle.InsertLifecycleEvent(ctx, models.StrategyLifecycleEvent{
		SymbolID:     symbolID,
		ExchangePair: pair,
		Timeframe:    timeframe,
		StrategyID:   strategyID,
		Regime:       regime,
		FromState:    fromState,
		ToState:      toState,
		Reason:       reason,
		ExpectancyR:  roundFeat4(expectancyR),
		DrawdownPct:  roundFeat4(drawdownPct),
		MCP95DDPct:   roundFeat4(mcP95DDPct),
		SampleSize:   sampleSize,
	})
	if err != nil {
		return models.StrategyLifecycleEvent{}, false, err
	}
	if s.engine != nil {
		s.engine.logDecision(DecisionLog{
			Time:       s.nowFn(),
			Symbol:     pair,
			Timeframe:  timeframe,
			StrategyID: strategyID,
			Action:     "LIFECYCLE",
			Reason:     fmt.Sprintf("%s -> %s (%s): %s", fromState, toState, regime, reason),
		})
		if toState == models.LifecycleQuarantined {
			s.engine.notifyAsync(func(nCtx context.Context, n Notifier) error {
				return n.NotifyStrategyQuarantined(nCtx, notify.QuarantineAlert{
					Symbol:     pair,
					Timeframe:  timeframe,
					StrategyID: strategyID,
					Regime:     regime,
					Reason:     reason,
				})
			})
		}
	}
	return ev, true, nil
}

// evaluateLifecycleState computes the target lifecycle state and whether StrategyStat.IsEnabled must be forced false.
func evaluateLifecycleState(
	valApprovedOrLive bool,
	mcP95DDPct float64,
	st models.StrategyStat,
	liveDrawdownPct float64,
	rolling20ExpR float64,
	rolling20Count int,
) (toState, reason string, shouldDisable bool) {
	if mcP95DDPct > 0 && liveDrawdownPct > mcP95DDPct {
		return models.LifecycleQuarantined,
			fmt.Sprintf("auto-quarantine: live rolling drawdown %.2f%% exceeded validated MonteCarloP95Drawdown %.2f%%", liveDrawdownPct, mcP95DDPct),
			true
	}
	if rolling20Count >= QuarantineMinSamples && rolling20ExpR < QuarantineMaxExpectancyR {
		return models.LifecycleQuarantined,
			fmt.Sprintf("auto-quarantine: rolling %d-trade ExpectancyR %.2fR < 0.00R", rolling20Count, rolling20ExpR),
			true
	}
	if !valApprovedOrLive {
		return models.LifecycleQuarantined,
			"auto-quarantine: failed Walk-Forward statistical validation gate",
			true
	}
	if st.SampleSize >= meta.MinStatsSampleSize && st.ExpectancyR >= meta.MinRollingExpectancyR && st.IsEnabled {
		return models.LifecycleActive,
			fmt.Sprintf("promoted ACTIVE: %d live samples with ExpectancyR %.2fR >= %.2fR and drawdown %.2f%% within MC P95 %.2f%%", st.SampleSize, st.ExpectancyR, meta.MinRollingExpectancyR, liveDrawdownPct, mcP95DDPct),
			false
	}
	if st.SampleSize < meta.MinStatsSampleSize {
		return models.LifecycleProvisional,
			fmt.Sprintf("PROVISIONAL: %d/%d resolved samples collected; awaiting threshold confirmation", st.SampleSize, meta.MinStatsSampleSize),
			false
	}
	return "", "", false
}

// computeExpectancyFromPredictions computes ExpectancyR over up to the latest `maxTrades`
// resolved non-zero-expired predictions in `preds`.
func computeExpectancyFromPredictions(preds []models.Prediction, maxTrades int) (expectancyR float64, count int) {
	// Ensure newest-first when slicing the trailing `maxTrades`.
	ordered := make([]models.Prediction, 0, len(preds))
	for _, p := range preds {
		if p.Status == "EXPIRED" && (p.ActualR == nil || *p.ActualR == 0) {
			continue
		}
		ordered = append(ordered, p)
	}
	if len(ordered) == 0 {
		return 0, 0
	}
	if maxTrades > 0 && len(ordered) > maxTrades {
		// Sort oldest-to-newest and take the last maxTrades.
		sortPredsChronological(ordered)
		ordered = ordered[len(ordered)-maxTrades:]
	}

	var sumR float64
	for _, p := range ordered {
		if p.ActualR != nil {
			sumR += *p.ActualR
		}
	}
	count = len(ordered)
	return sumR / float64(count), count
}

func sortPredsChronological(preds []models.Prediction) {
	for i := 0; i < len(preds); i++ {
		for j := i + 1; j < len(preds); j++ {
			ti, tj := predSortTime(preds[i]), predSortTime(preds[j])
			if tj.Before(ti) || (tj.Equal(ti) && preds[j].ID < preds[i].ID) {
				preds[i], preds[j] = preds[j], preds[i]
			}
		}
	}
}

func predSortTime(p models.Prediction) time.Time {
	if p.ResolvedAt != nil {
		return *p.ResolvedAt
	}
	return p.CreatedAt
}

func isLivePaperValidationRun(r *db.ValidationRun) bool {
	if r == nil {
		return false
	}
	return strings.Contains(r.ResultJSON, "\"LIVE_PAPER_REQUIRED\"")
}

func statusLabel(st validation.ValidationStatus) string {
	if st == "" {
		return "UNKNOWN"
	}
	return string(st)
}

func validationHigherTimeframeForScheduler(tf string) (string, bool) {
	switch tf {
	case "5m":
		return "1h", true
	case "15m", "30m":
		return "4h", true
	case "1h":
		return "1d", true
	case "4h":
		return "1w", true
	case "1d":
		return "1mo", true
	default:
		return "", false
	}
}
