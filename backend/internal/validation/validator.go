package validation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"tradebot/internal/backtest"
	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/market"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/strategy"
)

var (
	ErrInvalidInput = errors.New("invalid input")
	ErrUpstream     = errors.New("upstream market error")
	ErrDatabase     = errors.New("database error")
)

const (
	GateMinSharpe          = 1.5
	GateMinProfitFactor    = 1.3
	GateMinSampleSize      = 30
	GateMaxMonteCarloP95DD = 15.0

	MinValidationFolds = 3
	MaxValidationFolds = 8
)

type ValidationStatus string

const (
	StatusApproved          ValidationStatus = "APPROVED"
	StatusRejected          ValidationStatus = "REJECTED"
	StatusLivePaperRequired ValidationStatus = "LIVE_PAPER_REQUIRED"
)

type Store interface {
	FindSymbolByQuery(ctx context.Context, query string) (*models.Symbol, error)
	UpsertSymbol(ctx context.Context, sym models.Symbol) (models.Symbol, error)
	InsertValidationRun(ctx context.Context, run db.ValidationRun) (db.ValidationRun, error)
	ListValidationRuns(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error)
}

type Config struct {
	Folds                 int
	TrainRatio            float64
	MonteCarloIterations  int
	RandomSeed            int64
	InitialEquity         float64
	RiskPerTradePct       float64
	WarmupBars            int
	SlidingLookback       int
	MaxCandles            int
	MaxHoldBars           int
	MinConfidence         float64
	Cost                  backtest.CostModel
	MinSharpeRatio        float64
	MinProfitFactor       float64
	MinSampleSize         int
	MaxMonteCarloP95DDPct float64
}

func DefaultConfig(asset models.AssetClass) Config {
	return Config{
		Folds:                 3,
		TrainRatio:            0.70,
		MonteCarloIterations:  1000,
		RandomSeed:            42,
		InitialEquity:         10000.0,
		RiskPerTradePct:       0.01,
		WarmupBars:            55,
		SlidingLookback:       250,
		MaxCandles:            3000,
		MaxHoldBars:           72,
		MinConfidence:         50.0,
		Cost:                  backtest.DefaultCostModel(asset),
		MinSharpeRatio:        GateMinSharpe,
		MinProfitFactor:       GateMinProfitFactor,
		MinSampleSize:         GateMinSampleSize,
		MaxMonteCarloP95DDPct: GateMaxMonteCarloP95DD,
	}
}

type WindowMetrics struct {
	SampleSize     int     `json:"sampleSize"`
	WinCount       int     `json:"winCount"`
	LossCount      int     `json:"lossCount"`
	WinRate        float64 `json:"winRate"`
	AvgWinR        float64 `json:"avgWinR"`
	AvgLossR       float64 `json:"avgLossR"`
	ExpectancyR    float64 `json:"expectancyR"`
	ProfitFactor   float64 `json:"profitFactor"`
	SharpeRatio    float64 `json:"sharpeRatio"`
	MaxDrawdownPct float64 `json:"maxDrawdownPct"`
	MaxDrawdownR   float64 `json:"maxDrawdownR"`
	NetReturnPct   float64 `json:"netReturnPct"`
}

type FoldResult struct {
	FoldIndex   int           `json:"foldIndex"`
	TrainStart  time.Time     `json:"trainStart"`
	TrainEnd    time.Time     `json:"trainEnd"`
	TestStart   time.Time     `json:"testStart"`
	TestEnd     time.Time     `json:"testEnd"`
	TrainBars   int           `json:"trainBars"`
	TestBars    int           `json:"testBars"`
	InSample    WindowMetrics `json:"inSample"`
	OutOfSample WindowMetrics `json:"outOfSample"`
}

type MonteCarloSummary struct {
	Iterations        int     `json:"iterations"`
	P95MaxDrawdownPct float64 `json:"p95MaxDrawdownPct"`
	P50MaxDrawdownPct float64 `json:"p50MaxDrawdownPct"`
	P5NetReturnPct    float64 `json:"p5NetReturnPct"`
	P50NetReturnPct   float64 `json:"p50NetReturnPct"`
	ProfitableRunPct  float64 `json:"profitableRunPct"`
}

type ApprovalGateResult struct {
	MinSharpe          float64 `json:"minSharpe"`
	MinProfitFactor    float64 `json:"minProfitFactor"`
	MinSampleSize      int     `json:"minSampleSize"`
	MaxMonteCarloP95DD float64 `json:"maxMonteCarloP95Dd"`
	PassedSharpe       bool    `json:"passedSharpe"`
	PassedProfitFactor bool    `json:"passedProfitFactor"`
	PassedSampleSize   bool    `json:"passedSampleSize"`
	PassedMonteCarloDD bool    `json:"passedMonteCarloDd"`
}

type ExplainFA struct {
	Summary      string `json:"summary"`
	Sharpe       string `json:"sharpe"`
	ProfitFactor string `json:"profitFactor"`
	Expectancy   string `json:"expectancy"`
	MonteCarlo   string `json:"monteCarlo"`
	Verdict      string `json:"verdict"`
}

type ValidationResult struct {
	RunID                 int64              `json:"runId,omitempty"`
	Symbol                models.Symbol      `json:"symbol"`
	Timeframe             string             `json:"timeframe"`
	StrategyID            string             `json:"strategyId"`
	StrategyName          string             `json:"strategyName"`
	StrategyNameFA        string             `json:"strategyNameFa"`
	Category              string             `json:"category"`
	RequiresLiveTelemetry bool               `json:"requiresLiveTelemetry,omitempty"`
	Status                ValidationStatus   `json:"status,omitempty"`
	CandleCount           int                `json:"candleCount"`
	FoldsCount            int                `json:"foldsCount"`
	CostModel             backtest.CostModel `json:"costModel"`
	InSample              WindowMetrics      `json:"inSample"`
	OutOfSample           WindowMetrics      `json:"outOfSample"`
	Folds                 []FoldResult       `json:"folds"`
	MonteCarlo            MonteCarloSummary  `json:"monteCarlo"`
	Gate                  ApprovalGateResult `json:"gate"`
	Approved              bool               `json:"approved"`
	RejectionReasonFA     string             `json:"rejectionReasonFa"`
	ExplanationFA         string             `json:"explanationFa,omitempty"`
	ExplainFA             ExplainFA          `json:"explainFa"`
	CreatedAt             time.Time          `json:"createdAt"`
}

type ValidateRequest struct {
	Symbol      string  `json:"symbol"`
	Timeframe   string  `json:"timeframe,omitempty"`
	StrategyID  string  `json:"strategyId,omitempty"`
	Folds       int     `json:"folds,omitempty"`
	SpreadBps   float64 `json:"spreadBps,omitempty"`
	FeeBps      float64 `json:"feeBps,omitempty"`
	SlippageBps float64 `json:"slippageBps,omitempty"`
}

type ValidateResponse struct {
	Symbol        models.Symbol      `json:"symbol"`
	Timeframe     string             `json:"timeframe"`
	CandleCount   int                `json:"candleCount"`
	ApprovedCount int                `json:"approvedCount"`
	Results       []ValidationResult `json:"results"`
}

type ValidationRunView struct {
	db.ValidationRun
	Result *ValidationResult `json:"result,omitempty"`
}

// Service coordinates statistical validation using DataService snapshots and persists runs to SQL Server.
type Service struct {
	data  data.DataService
	store Store
}

func NewService(dataSvc data.DataService, store Store) *Service {
	return &Service{data: dataSvc, store: store}
}

func (s *Service) ValidateAndSave(ctx context.Context, req ValidateRequest) (*ValidateResponse, error) {
	rawSym := strings.TrimSpace(req.Symbol)
	if rawSym == "" {
		return nil, fmt.Errorf("%w: symbol is required", ErrInvalidInput)
	}
	res, ok := market.Resolve(rawSym)
	if !ok {
		return nil, fmt.Errorf("%w: could not resolve symbol %q", ErrInvalidInput, rawSym)
	}

	tf := "1d"
	if rawTF := strings.TrimSpace(req.Timeframe); rawTF != "" {
		canon, valid := market.CanonicalTimeframe(rawTF)
		if !valid {
			return nil, fmt.Errorf("%w: unsupported timeframe %q; supported: %s", ErrInvalidInput, rawTF, strings.Join(market.SupportedTimeframes, ", "))
		}
		tf = canon
	}

	targets, err := resolveValidationTargets(req.StrategyID)
	if err != nil {
		return nil, err
	}

	if s.data == nil {
		return nil, fmt.Errorf("%w: data service is not initialized", ErrUpstream)
	}
	snap, err := s.data.GetSnapshot(ctx, rawSym, tf)
	if err != nil {
		return nil, classifyDataErr(err)
	}
	if snap == nil || len(snap.Candles) == 0 {
		return nil, fmt.Errorf("%w: no candles returned for %s (%s)", ErrUpstream, res.ExchangePair, tf)
	}

	sym := snap.Symbol
	if sym.ID == 0 && s.store != nil {
		if existing, fErr := s.store.FindSymbolByQuery(ctx, res.ExchangePair); fErr == nil && existing != nil {
			sym = *existing
		} else if created, uErr := s.store.UpsertSymbol(ctx, models.Symbol{
			QueryName:    res.QueryName,
			DisplayName:  res.DisplayName,
			ExchangePair: res.ExchangePair,
			AssetClass:   res.AssetClass,
		}); uErr == nil {
			sym = created
		}
	}

	cfg := DefaultConfig(sym.AssetClass)
	if req.Folds != 0 {
		cfg.Folds = boundFolds(req.Folds)
	}
	if req.SpreadBps > 0 {
		cfg.Cost.SpreadBps = req.SpreadBps
	}
	if req.FeeBps > 0 {
		cfg.Cost.FeeBps = req.FeeBps
	}
	if req.SlippageBps > 0 {
		cfg.Cost.SlippageBps = req.SlippageBps
	}

	benchmarks := benchmarkSeries{
		dxy:  snap.DXYCandles,
		btc:  snap.BTCCandles,
		eur:  snap.EURCandles,
		gold: snap.GoldCandles,
		oil:  snap.OilCandles,
	}
	results := validateTargets(ctx, sym, tf, snap.Candles, snap.HTFCandles, benchmarks, targets, cfg)
	approvedCount := 0
	for i := range results {
		if results[i].Approved {
			approvedCount++
		}
		if s.store != nil && sym.ID > 0 {
			rawJSON, mErr := json.Marshal(results[i])
			if mErr != nil {
				return nil, fmt.Errorf("%w: marshal validation result: %v", ErrDatabase, mErr)
			}
			saved, iErr := s.store.InsertValidationRun(ctx, db.ValidationRun{
				SymbolID:              sym.ID,
				ExchangePair:          sym.ExchangePair,
				Timeframe:             tf,
				StrategyID:            results[i].StrategyID,
				Folds:                 results[i].FoldsCount,
				OOSSampleSize:         results[i].OutOfSample.SampleSize,
				OOSSharpe:             results[i].OutOfSample.SharpeRatio,
				OOSProfitFactor:       results[i].OutOfSample.ProfitFactor,
				OOSExpectancyR:        results[i].OutOfSample.ExpectancyR,
				OOSWinRate:            results[i].OutOfSample.WinRate,
				OOSNetReturnPct:       results[i].OutOfSample.NetReturnPct,
				OOSMaxDrawdownPct:     results[i].OutOfSample.MaxDrawdownPct,
				MonteCarloRuns:        results[i].MonteCarlo.Iterations,
				MonteCarloP95Drawdown: results[i].MonteCarlo.P95MaxDrawdownPct,
				MonteCarloP5Return:    results[i].MonteCarlo.P5NetReturnPct,
				Approved:              results[i].Approved,
				RejectionReasonFA:     results[i].RejectionReasonFA,
				ResultJSON:            string(rawJSON),
			})
			if iErr != nil {
				return nil, fmt.Errorf("%w: persist validation run: %v", ErrDatabase, iErr)
			}
			results[i].RunID = saved.ID
			results[i].CreatedAt = saved.CreatedAt
		}
	}

	return &ValidateResponse{
		Symbol:        sym,
		Timeframe:     tf,
		CandleCount:   len(snap.Candles),
		ApprovedCount: approvedCount,
		Results:       results,
	}, nil
}

func (s *Service) ListRuns(ctx context.Context, symbolQuery, timeframe, strategyID string, limit int) ([]ValidationRunView, error) {
	if s.store == nil {
		return []ValidationRunView{}, nil
	}

	var symbolID int64
	if q := strings.TrimSpace(symbolQuery); q != "" {
		res, ok := market.Resolve(q)
		if !ok {
			return nil, fmt.Errorf("%w: could not resolve symbol %q", ErrInvalidInput, q)
		}
		sym, err := s.store.FindSymbolByQuery(ctx, res.ExchangePair)
		if err != nil {
			return nil, fmt.Errorf("%w: find symbol: %v", ErrDatabase, err)
		}
		if sym == nil {
			return []ValidationRunView{}, nil
		}
		symbolID = sym.ID
	}

	tf := ""
	if rawTF := strings.TrimSpace(timeframe); rawTF != "" {
		canon, ok := market.CanonicalTimeframe(rawTF)
		if !ok {
			return nil, fmt.Errorf("%w: unsupported timeframe %q", ErrInvalidInput, rawTF)
		}
		tf = canon
	}

	runs, err := s.store.ListValidationRuns(ctx, symbolID, tf, strings.TrimSpace(strategyID), limit)
	if err != nil {
		return nil, fmt.Errorf("%w: list validation runs: %v", ErrDatabase, err)
	}

	views := make([]ValidationRunView, 0, len(runs))
	for _, r := range runs {
		view := ValidationRunView{ValidationRun: r}
		if strings.TrimSpace(r.ResultJSON) != "" {
			var decoded ValidationResult
			if uErr := json.Unmarshal([]byte(r.ResultJSON), &decoded); uErr == nil {
				decoded.RunID = r.ID
				decoded.CreatedAt = r.CreatedAt
				view.Result = &decoded
			}
		}
		views = append(views, view)
	}
	return views, nil
}

// ValidateStrategy executes deterministic walk-forward OOS + Monte Carlo validation
// cleanly over in-memory candles without hitting SQL Server or HTTP providers.
func ValidateStrategy(
	ctx context.Context,
	symbol models.Symbol,
	timeframe string,
	candles []models.Candle,
	htfCandles []models.Candle,
	strategyID string,
	cfg Config,
) (ValidationResult, error) {
	targets, err := resolveValidationTargets(strategyID)
	if err != nil {
		return ValidationResult{}, err
	}
	res := validateTargets(ctx, symbol, timeframe, candles, htfCandles, benchmarkSeries{}, targets[:1], cfg)
	return res[0], nil
}

type simTarget struct {
	id                    string
	name                  string
	nameFA                string
	category              string
	requiresLiveTelemetry bool
	plug                  strategy.PluggableStrategy
	legacy                strategy.Strategy
}

// RequiresLiveTelemetry reports whether a strategy relies on real-time non-OHLCV telemetry
// (Order Book, Funding Rate, Open Interest, On-Chain Velocity, or live Economic Calendar)
// and therefore must be graded in Paper/Live trading rather than failing OHLCV-only history.
func RequiresLiveTelemetry(strategyID string) bool {
	switch strings.ToLower(strings.TrimSpace(strategyID)) {
	case "funding_oi_sentiment", "onchain_activity_spike", "macro_news_filter":
		return true
	default:
		return false
	}
}

func resolveValidationTargets(strategyID string) ([]simTarget, error) {
	id := strings.TrimSpace(strategyID)
	if id == "" || strings.EqualFold(id, "all") {
		all := strategy.AllPluggableStrategies()
		targets := make([]simTarget, 0, len(all))
		for _, p := range all {
			targets = append(targets, simTarget{
				id:                    p.ID(),
				name:                  p.Name(),
				nameFA:                p.NameFA(),
				category:              string(p.Category()),
				requiresLiveTelemetry: RequiresLiveTelemetry(p.ID()),
				plug:                  p,
			})
		}
		return targets, nil
	}
	if p, ok := strategy.LookupPluggableStrategy(id); ok {
		return []simTarget{{
			id:                    p.ID(),
			name:                  p.Name(),
			nameFA:                p.NameFA(),
			category:              string(p.Category()),
			requiresLiveTelemetry: RequiresLiveTelemetry(p.ID()),
			plug:                  p,
		}}, nil
	}
	if l, ok := strategy.LookupStrategy(id); ok {
		return []simTarget{{
			id:                    l.ID(),
			name:                  l.ID(),
			nameFA:                l.ID(),
			category:              "legacy",
			requiresLiveTelemetry: RequiresLiveTelemetry(l.ID()),
			legacy:                l,
		}}, nil
	}
	return nil, fmt.Errorf("%w: unknown strategyId %q", ErrInvalidInput, id)
}

type foldBounds struct {
	foldIndex  int
	trainStart int
	trainEnd   int
	testStart  int
	testEnd    int
}

type benchmarkSeries struct {
	dxy  []models.Candle
	btc  []models.Candle
	eur  []models.Candle
	gold []models.Candle
	oil  []models.Candle
}

type precomputedBar struct {
	window      []models.Candle
	closedHTF   []models.Candle
	dxyCandles  []models.Candle
	btcCandles  []models.Candle
	eurCandles  []models.Candle
	goldCandles []models.Candle
	oilCandles  []models.Candle
	regimeRes   strategy.RegimeResult
	pa          priceaction.Analysis
}

func boundFolds(folds int) int {
	if folds < MinValidationFolds {
		return MinValidationFolds
	}
	if folds > MaxValidationFolds {
		return MaxValidationFolds
	}
	return folds
}

func normalizeValidationConfig(cfg Config, asset models.AssetClass) Config {
	def := DefaultConfig(asset)
	if cfg.Folds <= 0 {
		cfg.Folds = def.Folds
	}
	cfg.Folds = boundFolds(cfg.Folds)
	if cfg.TrainRatio <= 0.4 || cfg.TrainRatio >= 0.9 {
		cfg.TrainRatio = def.TrainRatio
	}
	if cfg.MonteCarloIterations <= 0 {
		cfg.MonteCarloIterations = def.MonteCarloIterations
	}
	if cfg.RandomSeed == 0 {
		cfg.RandomSeed = def.RandomSeed
	}
	if cfg.InitialEquity <= 0 {
		cfg.InitialEquity = def.InitialEquity
	}
	if cfg.RiskPerTradePct <= 0 || cfg.RiskPerTradePct > 0.1 {
		cfg.RiskPerTradePct = def.RiskPerTradePct
	}
	if cfg.WarmupBars <= 0 {
		cfg.WarmupBars = def.WarmupBars
	}
	if cfg.SlidingLookback <= 0 {
		cfg.SlidingLookback = def.SlidingLookback
	}
	if cfg.MaxHoldBars <= 0 {
		cfg.MaxHoldBars = def.MaxHoldBars
	}
	if cfg.MinConfidence <= 0 {
		cfg.MinConfidence = def.MinConfidence
	}
	if cfg.Cost.SpreadBps == 0 && cfg.Cost.FeeBps == 0 && cfg.Cost.SlippageBps == 0 {
		cfg.Cost = def.Cost
	}
	if cfg.MinSharpeRatio <= 0 {
		cfg.MinSharpeRatio = def.MinSharpeRatio
	}
	if cfg.MinProfitFactor <= 0 {
		cfg.MinProfitFactor = def.MinProfitFactor
	}
	if cfg.MinSampleSize <= 0 {
		cfg.MinSampleSize = def.MinSampleSize
	}
	if cfg.MaxMonteCarloP95DDPct <= 0 {
		cfg.MaxMonteCarloP95DDPct = def.MaxMonteCarloP95DDPct
	}
	return cfg
}

func buildWalkForwardFolds(n, folds int, trainRatio float64) ([]foldBounds, bool) {
	testRatio := 1.0 - trainRatio
	denom := trainRatio + float64(folds)*testRatio
	foldLen := float64(n) / denom
	trainLen := int(math.Floor(foldLen * trainRatio))
	testLen := int(math.Floor(foldLen * testRatio))
	if trainLen < 45 || testLen < 15 {
		return nil, false
	}

	out := make([]foldBounds, folds)
	for f := 0; f < folds; f++ {
		trStart := f * testLen
		trEnd := trStart + trainLen
		tsStart := trEnd
		tsEnd := tsStart + testLen
		if f == folds-1 || tsEnd > n {
			tsEnd = n
		}
		if tsEnd-tsStart < 10 {
			return nil, false
		}
		out[f] = foldBounds{
			foldIndex:  f + 1,
			trainStart: trStart,
			trainEnd:   trEnd,
			testStart:  tsStart,
			testEnd:    tsEnd,
		}
	}
	return out, true
}

func validationHigherTimeframeFor(tf string) (string, bool) {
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

func sliceCandlesUpTo(ordered []models.Candle, cutoff time.Time, maxBars int) []models.Candle {
	if len(ordered) == 0 {
		return nil
	}
	cut := cutoff.UTC()
	idx := sort.Search(len(ordered), func(i int) bool {
		return ordered[i].OpenTime.UTC().After(cut)
	})
	if idx == 0 {
		return nil
	}
	start := 0
	if maxBars > 0 && idx > maxBars {
		start = idx - maxBars
	}
	return ordered[start:idx]
}

func validateTargets(
	ctx context.Context,
	symbol models.Symbol,
	timeframe string,
	candles []models.Candle,
	htfCandles []models.Candle,
	benchmarks benchmarkSeries,
	targets []simTarget,
	cfg Config,
) []ValidationResult {
	cfg = normalizeValidationConfig(cfg, symbol.AssetClass)
	ordered := sortedCandlesCopy(candles)
	if cfg.MaxCandles > 0 && len(ordered) > cfg.MaxCandles {
		ordered = ordered[len(ordered)-cfg.MaxCandles:]
	}
	orderedHTF := sortedCandlesCopy(htfCandles)
	orderedDXY := sortedCandlesCopy(benchmarks.dxy)
	orderedBTC := sortedCandlesCopy(benchmarks.btc)
	orderedEUR := sortedCandlesCopy(benchmarks.eur)
	orderedGold := sortedCandlesCopy(benchmarks.gold)
	orderedOil := sortedCandlesCopy(benchmarks.oil)
	htfTF, hasHTF := validationHigherTimeframeFor(timeframe)
	tfDur := strategy.TimeframeDuration(timeframe)
	htfDur := strategy.TimeframeDuration(htfTF)

	folds, enoughData := buildWalkForwardFolds(len(ordered), cfg.Folds, cfg.TrainRatio)
	now := time.Now().UTC()

	if !enoughData {
		results := make([]ValidationResult, 0, len(targets))
		for _, target := range targets {
			if target.requiresLiveTelemetry {
				results = append(results, buildLivePaperRequiredResult(symbol, timeframe, target, len(ordered), cfg.Folds, cfg, now))
				continue
			}
			rej := fmt.Sprintf("تعداد کندل‌های تاریخی (%d) برای اجرای %d فولد Walk-Forward (۷۰٪ آموزش / ۳۰٪ آزمون) کافی نیست.", len(ordered), cfg.Folds)
			res := buildRejectedResult(symbol, timeframe, target, len(ordered), cfg, rej, now)
			results = append(results, res)
		}
		return results
	}

	// Precompute bar contexts once per signal index across all targets (zero lookahead).
	barCache := make(map[int]*precomputedBar, len(ordered))
	getBarCtx := func(idx int) *precomputedBar {
		if cached, ok := barCache[idx]; ok {
			return cached
		}
		winStart := idx + 1 - cfg.SlidingLookback
		if winStart < 0 {
			winStart = 0
		}
		window := ordered[winStart : idx+1]
		barTime := ordered[idx].OpenTime.UTC()
		var closedHTF []models.Candle
		if hasHTF && len(orderedHTF) > 0 {
			cutoff := barTime.Add(tfDur)
			closedHTF = strategy.CompletedHTFCandles(orderedHTF, htfDur, cutoff, 250)
		}
		regRes := strategy.ClassifyRegime(window)
		pa := priceaction.AnalyzeDefault(window, timeframe)
		bc := &precomputedBar{
			window:      window,
			closedHTF:   closedHTF,
			dxyCandles:  sliceCandlesUpTo(orderedDXY, barTime, cfg.SlidingLookback),
			btcCandles:  sliceCandlesUpTo(orderedBTC, barTime, cfg.SlidingLookback),
			eurCandles:  sliceCandlesUpTo(orderedEUR, barTime, cfg.SlidingLookback),
			goldCandles: sliceCandlesUpTo(orderedGold, barTime, cfg.SlidingLookback),
			oilCandles:  sliceCandlesUpTo(orderedOil, barTime, cfg.SlidingLookback),
			regimeRes:   regRes,
			pa:          pa,
		}
		barCache[idx] = bc
		return bc
	}

	results := make([]ValidationResult, 0, len(targets))
	for _, target := range targets {
		results = append(results, evaluateSingleTarget(
			ctx, symbol, timeframe, htfTF, ordered, folds, getBarCtx, target, cfg, now,
		))
	}
	return results
}

func evaluateSingleTarget(
	ctx context.Context,
	symbol models.Symbol,
	timeframe, htfTF string,
	ordered []models.Candle,
	folds []foldBounds,
	getBarCtx func(idx int) *precomputedBar,
	target simTarget,
	cfg Config,
	now time.Time,
) ValidationResult {
	if target.requiresLiveTelemetry {
		return buildLivePaperRequiredResult(symbol, timeframe, target, len(ordered), len(folds), cfg, now)
	}
	var (
		foldResults []FoldResult
		allISTrades []models.Trade
		allOOSTrades []models.Trade
		totalISDur  time.Duration
		totalOOSDur time.Duration
	)

	isEquity := cfg.InitialEquity
	oosEquity := cfg.InitialEquity

	for _, fb := range folds {
		isStartSignal := fb.trainStart + cfg.WarmupBars
		if isStartSignal < fb.trainStart+20 {
			isStartSignal = fb.trainStart + 20
		}
		isTrades, foldISEndEq := simulateSegment(
			ctx, symbol, timeframe, htfTF, ordered, isStartSignal, fb.trainEnd, cfg.InitialEquity, getBarCtx, target, cfg,
		)
		isSpan := ordered[fb.trainEnd-1].OpenTime.Sub(ordered[fb.trainStart].OpenTime)
		totalISDur += isSpan

		// Step IS running equity proportionally and append trades for combined IS reporting.
		isMetrics := computeWindowMetrics(isTrades, cfg.InitialEquity, foldISEndEq, isSpan)
		isEquity *= (foldISEndEq / cfg.InitialEquity)
		allISTrades = append(allISTrades, isTrades...)

		// OOS signal index begins right at testStart (entries at testStart+1 .. testEnd-1 strictly unseen).
		oosTrades, foldOOSEndEq := simulateSegment(
			ctx, symbol, timeframe, htfTF, ordered, fb.testStart, fb.testEnd, oosEquity, getBarCtx, target, cfg,
		)
		oosSpan := ordered[fb.testEnd-1].OpenTime.Sub(ordered[fb.testStart].OpenTime)
		totalOOSDur += oosSpan

		oosMetrics := computeWindowMetrics(oosTrades, oosEquity, foldOOSEndEq, oosSpan)
		oosEquity = foldOOSEndEq
		allOOSTrades = append(allOOSTrades, oosTrades...)

		foldResults = append(foldResults, FoldResult{
			FoldIndex:   fb.foldIndex,
			TrainStart:  ordered[fb.trainStart].OpenTime.UTC(),
			TrainEnd:    ordered[fb.trainEnd-1].OpenTime.UTC(),
			TestStart:   ordered[fb.testStart].OpenTime.UTC(),
			TestEnd:     ordered[fb.testEnd-1].OpenTime.UTC(),
			TrainBars:   fb.trainEnd - fb.trainStart,
			TestBars:    fb.testEnd - fb.testStart,
			InSample:    isMetrics,
			OutOfSample: oosMetrics,
		})
	}

	combinedIS := computeWindowMetrics(allISTrades, cfg.InitialEquity, isEquity, totalISDur)
	combinedOOS := computeWindowMetrics(allOOSTrades, cfg.InitialEquity, oosEquity, totalOOSDur)
	mc := RunMonteCarlo(allOOSTrades, cfg.RiskPerTradePct, cfg.MonteCarloIterations, cfg.RandomSeed)

	gate := ApprovalGateResult{
		MinSharpe:          cfg.MinSharpeRatio,
		MinProfitFactor:    cfg.MinProfitFactor,
		MinSampleSize:      cfg.MinSampleSize,
		MaxMonteCarloP95DD: cfg.MaxMonteCarloP95DDPct,
		PassedSharpe:       combinedOOS.SharpeRatio > cfg.MinSharpeRatio,
		PassedProfitFactor: combinedOOS.ProfitFactor > cfg.MinProfitFactor,
		PassedSampleSize:   combinedOOS.SampleSize >= cfg.MinSampleSize,
		PassedMonteCarloDD: combinedOOS.SampleSize > 0 && mc.P95MaxDrawdownPct <= cfg.MaxMonteCarloP95DDPct,
	}

	approved, rejReason := evaluateGate(gate, combinedOOS, mc)
	explain := buildExplainFA(target, len(folds), combinedOOS, mc, approved, rejReason, cfg)
	status := StatusRejected
	if approved {
		status = StatusApproved
	}

	return ValidationResult{
		Symbol:                symbol,
		Timeframe:             timeframe,
		StrategyID:            target.id,
		StrategyName:          target.name,
		StrategyNameFA:        target.nameFA,
		Category:              target.category,
		RequiresLiveTelemetry: target.requiresLiveTelemetry,
		Status:                status,
		CandleCount:           len(ordered),
		FoldsCount:            len(folds),
		CostModel:             cfg.Cost,
		InSample:              combinedIS,
		OutOfSample:           combinedOOS,
		Folds:                 foldResults,
		MonteCarlo:            mc,
		Gate:                  gate,
		Approved:              approved,
		RejectionReasonFA:     rejReason,
		ExplanationFA:         explain.Verdict,
		ExplainFA:             explain,
		CreatedAt:             now,
	}
}

func simulateSegment(
	ctx context.Context,
	symbol models.Symbol,
	timeframe, htfTF string,
	ordered []models.Candle,
	signalStart, segEnd int,
	initialEquity float64,
	getBarCtx func(idx int) *precomputedBar,
	target simTarget,
	cfg Config,
) ([]models.Trade, float64) {
	if signalStart >= segEnd-1 {
		return nil, initialEquity
	}

	halfSpreadRate := (cfg.Cost.SpreadBps / 2.0) / 10000.0
	slipRate := cfg.Cost.SlippageBps / 10000.0
	feeRate := cfg.Cost.FeeBps / 10000.0
	adverseRate := halfSpreadRate + slipRate

	equity := initialEquity
	trades := make([]models.Trade, 0)

	i := signalStart
	for i < segEnd-1 {
		if ctx.Err() != nil {
			break
		}

		bc := getBarCtx(i)
		dir, sl, tp, ok := evalTargetAt(symbol, timeframe, htfTF, ordered[i].OpenTime, bc, target, cfg)
		if !ok {
			i++
			continue
		}

		entryIdx := i + 1
		rawEntry := ordered[entryIdx].Open
		var actualEntry float64
		if dir == strategy.DirectionLong {
			actualEntry = rawEntry * (1.0 + adverseRate)
			if actualEntry <= sl || tp <= actualEntry {
				i++
				continue
			}
		} else {
			actualEntry = rawEntry * (1.0 - adverseRate)
			if actualEntry >= sl || tp >= actualEntry {
				i++
				continue
			}
		}

		nominalRisk := math.Abs(actualEntry - sl)
		if nominalRisk <= 0 {
			i++
			continue
		}
		riskDollars := equity * cfg.RiskPerTradePct
		if riskDollars <= 0 {
			break
		}
		qty := riskDollars / nominalRisk

		maxBar := segEnd - 1
		if cfg.MaxHoldBars > 0 && entryIdx+cfg.MaxHoldBars < maxBar {
			maxBar = entryIdx + cfg.MaxHoldBars
		}

		exitIdx := maxBar
		rawExit := ordered[maxBar].Close
		mfe, mae := 0.0, 0.0

		for j := entryIdx; j <= maxBar; j++ {
			bar := ordered[j]
			if dir == strategy.DirectionLong {
				mfe = math.Max(mfe, (bar.High-actualEntry)/nominalRisk)
				mae = math.Max(mae, (actualEntry-bar.Low)/nominalRisk)
				if bar.Low <= sl {
					exitIdx = j
					rawExit = sl
					break
				}
				if bar.High >= tp {
					exitIdx = j
					rawExit = tp
					break
				}
			} else {
				mfe = math.Max(mfe, (actualEntry-bar.Low)/nominalRisk)
				mae = math.Max(mae, (bar.High-actualEntry)/nominalRisk)
				if bar.High >= sl {
					exitIdx = j
					rawExit = sl
					break
				}
				if bar.Low <= tp {
					exitIdx = j
					rawExit = tp
					break
				}
			}
		}

		var actualExit, grossPnL float64
		if dir == strategy.DirectionLong {
			actualExit = rawExit * (1.0 - adverseRate)
			grossPnL = qty * (actualExit - actualEntry)
		} else {
			actualExit = rawExit * (1.0 + adverseRate)
			grossPnL = qty * (actualEntry - actualExit)
		}

		fees := qty * (actualEntry + actualExit) * feeRate
		slipCost := qty * (math.Abs(actualEntry-rawEntry) + math.Abs(rawExit-actualExit))
		netPnL := grossPnL - fees
		pnlR := netPnL / riskDollars
		equity += netPnL

		trades = append(trades, models.Trade{
			Mode:       "VALIDATION",
			SymbolID:   symbol.ID,
			Side:       string(dir),
			Quantity:   qty,
			EntryPrice: actualEntry,
			ExitPrice:  actualExit,
			Fees:       fees,
			Slippage:   slipCost,
			PnL:        netPnL,
			PnLR:       pnlR,
			OpenedAt:   ordered[entryIdx].OpenTime.UTC(),
			ClosedAt:   ordered[exitIdx].OpenTime.UTC(),
			Regime:     string(bc.regimeRes.Regime),
			MFE:        mfe,
			MAE:        mae,
		})

		i = exitIdx + 1
	}

	return trades, equity
}

func evalTargetAt(
	symbol models.Symbol,
	timeframe, htfTF string,
	barTime time.Time,
	bc *precomputedBar,
	target simTarget,
	cfg Config,
) (dir strategy.TradeDirection, sl, tp float64, ok bool) {
	if target.plug != nil {
		if !strategy.PluggableRegimeAllowed(target.plug, bc.regimeRes.Regime) {
			return "", 0, 0, false
		}
		snap := data.DataSnapshot{
			Symbol:       symbol,
			Timeframe:    timeframe,
			CapturedAt:   barTime.UTC(),
			Candles:      bc.window,
			HTFTimeframe: htfTF,
			HTFCandles:   bc.closedHTF,
			DXYCandles:   bc.dxyCandles,
			BTCCandles:   bc.btcCandles,
			EURCandles:   bc.eurCandles,
			GoldCandles:  bc.goldCandles,
			OilCandles:   bc.oilCandles,
		}
		vote := target.plug.Evaluate(&snap, &bc.pa, bc.regimeRes.Regime)
		if vote.Signal == strategy.SignalNeutral || vote.Confidence < cfg.MinConfidence {
			return "", 0, 0, false
		}
		if vote.StopLoss <= 0 || vote.TakeProfit <= 0 {
			return "", 0, 0, false
		}
		if vote.Signal == strategy.SignalLong {
			return strategy.DirectionLong, vote.StopLoss, vote.TakeProfit, true
		}
		return strategy.DirectionShort, vote.StopLoss, vote.TakeProfit, true
	}

	if target.legacy != nil {
		if !strategy.RegimeAllowed(target.legacy, bc.regimeRes.Regime) {
			return "", 0, 0, false
		}
		sig := target.legacy.Evaluate(bc.window, bc.pa, bc.regimeRes.Regime)
		if sig == nil || sig.Confidence < strategy.MinTradeConfidence {
			return "", 0, 0, false
		}
		return sig.Direction, sig.StopLoss, sig.TakeProfit, true
	}
	return "", 0, 0, false
}

func computeWindowMetrics(trades []models.Trade, initialEq, finalEq float64, span time.Duration) WindowMetrics {
	bt := backtest.ComputeMetrics(trades, initialEq, finalEq)
	sharpe := computeAnnualizedSharpe(trades, span)
	return WindowMetrics{
		SampleSize:     bt.TotalTrades,
		WinCount:       bt.WinCount,
		LossCount:      bt.LossCount,
		WinRate:        round4(bt.WinRate),
		AvgWinR:        round4(bt.AvgWinR),
		AvgLossR:       round4(bt.AvgLossR),
		ExpectancyR:    round4(bt.ExpectancyR),
		ProfitFactor:   round4(bt.ProfitFactor),
		SharpeRatio:    round4(sharpe),
		MaxDrawdownPct: round4(bt.MaxDrawdownPct),
		MaxDrawdownR:   round4(bt.MaxDrawdownR),
		NetReturnPct:   round4(bt.NetPnLPct),
	}
}

func computeAnnualizedSharpe(trades []models.Trade, span time.Duration) float64 {
	n := len(trades)
	if n < 2 {
		return 0
	}
	returns := make([]float64, n)
	var sum float64
	for i, t := range trades {
		returns[i] = t.PnLR
		sum += t.PnLR
	}
	mean := sum / float64(n)

	var sqDiff float64
	for _, r := range returns {
		d := r - mean
		sqDiff += d * d
	}
	stdDev := math.Sqrt(sqDiff / float64(n-1))

	years := math.Max(span.Hours()/(24.0*365.25), 1.0/365.25)
	tradesPerYear := float64(n) / years
	if tradesPerYear < 12.0 {
		tradesPerYear = 12.0
	}
	if tradesPerYear > 252.0 {
		tradesPerYear = 252.0
	}

	if stdDev <= 1e-12 {
		if mean > 0 {
			return 5.0
		}
		return 0
	}
	return (mean / stdDev) * math.Sqrt(tradesPerYear)
}

// RunMonteCarlo performs `iterations` Fisher-Yates shuffles of trade PnL-R returns to estimate
// the 95th-percentile maximum drawdown and 5th-percentile cumulative net return.
func RunMonteCarlo(trades []models.Trade, riskPerTradePct float64, iterations int, seed int64) MonteCarloSummary {
	if iterations <= 0 {
		iterations = 1000
	}
	if len(trades) == 0 {
		return MonteCarloSummary{Iterations: iterations}
	}
	if riskPerTradePct <= 0 {
		riskPerTradePct = 0.01
	}

	baseReturns := make([]float64, len(trades))
	for i, t := range trades {
		r := t.PnLR * riskPerTradePct
		if r < -0.95 {
			r = -0.95
		}
		baseReturns[i] = r
	}

	rng := rand.New(rand.NewSource(seed))
	work := make([]float64, len(baseReturns))
	dds := make([]float64, iterations)
	rets := make([]float64, iterations)
	profitable := 0

	for iter := 0; iter < iterations; iter++ {
		copy(work, baseReturns)
		rng.Shuffle(len(work), func(i, j int) {
			work[i], work[j] = work[j], work[i]
		})

		eq := 1.0
		peak := 1.0
		maxDD := 0.0
		for _, r := range work {
			eq *= 1.0 + r
			if eq > peak {
				peak = eq
			}
			if peak > 0 {
				dd := (peak - eq) / peak * 100.0
				if dd > maxDD {
					maxDD = dd
				}
			}
		}
		netRet := (eq - 1.0) * 100.0
		dds[iter] = maxDD
		rets[iter] = netRet
		if netRet > 0 {
			profitable++
		}
	}

	sort.Float64s(dds)
	sort.Float64s(rets)

	return MonteCarloSummary{
		Iterations:        iterations,
		P95MaxDrawdownPct: round4(percentileSorted(dds, 0.95)),
		P50MaxDrawdownPct: round4(percentileSorted(dds, 0.50)),
		P5NetReturnPct:    round4(percentileSorted(rets, 0.05)),
		P50NetReturnPct:   round4(percentileSorted(rets, 0.50)),
		ProfitableRunPct:  round4(float64(profitable) / float64(iterations) * 100.0),
	}
}

func percentileSorted(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if q <= 0 {
		return sorted[0]
	}
	if q >= 1 {
		return sorted[n-1]
	}
	pos := q * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	w := pos - float64(lo)
	return sorted[lo]*(1-w) + sorted[hi]*w
}

func evaluateGate(gate ApprovalGateResult, oos WindowMetrics, mc MonteCarloSummary) (bool, string) {
	var reasons []string
	if !gate.PassedSampleSize {
		reasons = append(reasons, fmt.Sprintf("تعداد معاملات خارج از نمونه (%d) کمتر از حداقل استاندارد (%d معامله) است", oos.SampleSize, gate.MinSampleSize))
	}
	if !gate.PassedSharpe {
		reasons = append(reasons, fmt.Sprintf("نسبت شارپ خارج از نمونه (%.2f) بالاتر از آستانه %.2f نیست", oos.SharpeRatio, gate.MinSharpe))
	}
	if !gate.PassedProfitFactor {
		reasons = append(reasons, fmt.Sprintf("ضریب سودآوری خارج از نمونه (%.2f) بالاتر از آستانه %.2f نیست", oos.ProfitFactor, gate.MinProfitFactor))
	}
	if oos.SampleSize > 0 && !gate.PassedMonteCarloDD {
		reasons = append(reasons, fmt.Sprintf("حداکثر افت سرمایه صدک ۹۵ مونت‌کارلو (%.2f%%) بیشتر از سقف مجاز %.0f%% است", mc.P95MaxDrawdownPct, gate.MaxMonteCarloP95DD))
	}
	if len(reasons) == 0 {
		return true, ""
	}
	return false, strings.Join(reasons, "؛ ")
}

func buildExplainFA(
	target simTarget,
	folds int,
	oos WindowMetrics,
	mc MonteCarloSummary,
	approved bool,
	rejReason string,
	cfg Config,
) ExplainFA {
	title := target.nameFA
	if title == "" {
		title = target.id
	}

	verdict := fmt.Sprintf("تایید شده: استراتژی «%s» تمام شروط سخت‌گیرانه اعتبارسنجی آماری را پاس کرده و مجوز معامله دارد.", title)
	if !approved {
		verdict = fmt.Sprintf("رد شده: استراتژی «%s» مجوز معامله دریافت نکرد (%s).", title, rejReason)
	}

	return ExplainFA{
		Summary: fmt.Sprintf(
			"استراتژی «%s» طی %d فولد متوالی Walk-Forward (۷۰٪ آموزش / ۳۰٪ آزمون واقعی خارج از نمونه) با لحاظ اسپرد، کارمزد و اسلیپیج ارزیابی شد و %d معامله خارج از نمونه ثبت کرد (نرخ برد %.1f%%).",
			title, folds, oos.SampleSize, oos.WinRate*100.0,
		),
		Sharpe: fmt.Sprintf(
			"نسبت شارپ (Sharpe = %.2f): بازده به ازای هر واحد ریسک و نوسان را می‌سنجد؛ برای تایید باید بالای %.1f باشد.",
			oos.SharpeRatio, cfg.MinSharpeRatio,
		),
		ProfitFactor: fmt.Sprintf(
			"ضریب سودآوری (Profit Factor = %.2f): نسبت مجموع سودهای ناخالص به مجموع ضررهاست؛ مقدار بالای %.1f نشانه برتری آماری است.",
			oos.ProfitFactor, cfg.MinProfitFactor,
		),
		Expectancy: fmt.Sprintf(
			"امید ریاضی (Expectancy = %.2f R): یعنی به‌طور میانگین در هر معامله (پس از کسر هزینه‌ها) %.2f برابر ریسک اولیه (R) سود یا زیان ایجاد شده است.",
			oos.ExpectancyR, oos.ExpectancyR,
		),
		MonteCarlo: fmt.Sprintf(
			"شبیه‌سازی مونت‌کارلو (%d تکرار): با جابه‌جایی تصادفی ترتیب معاملات، در ۹۵٪ سناریوها حداکثر افت سرمایه از %.2f%% فراتر نرفته (سقف مجاز %.0f%%) و بدترین بازده کف (صدک ۵٪) برابر %.2f%% بوده است.",
			mc.Iterations, mc.P95MaxDrawdownPct, cfg.MaxMonteCarloP95DDPct, mc.P5NetReturnPct,
		),
		Verdict: verdict,
	}
}

func buildRejectedResult(
	symbol models.Symbol,
	timeframe string,
	target simTarget,
	candleCount int,
	cfg Config,
	reasonFA string,
	now time.Time,
) ValidationResult {
	gate := ApprovalGateResult{
		MinSharpe:          cfg.MinSharpeRatio,
		MinProfitFactor:    cfg.MinProfitFactor,
		MinSampleSize:      cfg.MinSampleSize,
		MaxMonteCarloP95DD: cfg.MaxMonteCarloP95DDPct,
	}
	mc := MonteCarloSummary{Iterations: cfg.MonteCarloIterations}
	explain := buildExplainFA(target, cfg.Folds, WindowMetrics{}, mc, false, reasonFA, cfg)
	return ValidationResult{
		Symbol:                symbol,
		Timeframe:             timeframe,
		StrategyID:            target.id,
		StrategyName:          target.name,
		StrategyNameFA:        target.nameFA,
		Category:              target.category,
		RequiresLiveTelemetry: target.requiresLiveTelemetry,
		Status:                StatusRejected,
		CandleCount:           candleCount,
		FoldsCount:            cfg.Folds,
		CostModel:             cfg.Cost,
		Folds:                 []FoldResult{},
		MonteCarlo:            mc,
		Gate:                  gate,
		Approved:              false,
		RejectionReasonFA:     reasonFA,
		ExplanationFA:         explain.Verdict,
		ExplainFA:             explain,
		CreatedAt:             now,
	}
}

func buildLivePaperRequiredResult(
	symbol models.Symbol,
	timeframe string,
	target simTarget,
	candleCount int,
	foldsCount int,
	cfg Config,
	now time.Time,
) ValidationResult {
	title := target.nameFA
	if title == "" {
		title = target.id
	}
	explanation := fmt.Sprintf(
		"نیاز به تله‌متری زنده و معامله آزمایشی (LIVE_PAPER_REQUIRED): استراتژی «%s» به داده‌های لحظه‌ای غیر-OHLCV (مانند دفتر سفارش، نرخ فاندینگ، قراردادهای باز، سرعت گردش آن‌چین یا تقویم اقتصادی زنده) وابسته است و با تاریخچه صرفاً کندلی به‌صورت مصنوعی با خطای oosSampleSize=0 رد نمی‌شود؛ ارزیابی این استراتژی از طریق ثبت عملکرد زنده/آزمایشی انجام می‌شود.",
		title,
	)
	gate := ApprovalGateResult{
		MinSharpe:          cfg.MinSharpeRatio,
		MinProfitFactor:    cfg.MinProfitFactor,
		MinSampleSize:      cfg.MinSampleSize,
		MaxMonteCarloP95DD: cfg.MaxMonteCarloP95DDPct,
	}
	mc := MonteCarloSummary{Iterations: 0}
	explain := ExplainFA{
		Summary:      explanation,
		Sharpe:       "نسبت شارپ (Sharpe): در تاریخچه صرفاً کندلی محاسبه نمی‌شود و نیازمند ثبت معاملات زنده/آزمایشی (Paper Trading) است.",
		ProfitFactor: "ضریب سودآوری (Profit Factor): پس از جمع‌آوری داده‌های واقعی در محیط Paper Trading محاسبه و رصد می‌شود.",
		Expectancy:   "امید ریاضی (Expectancy): پس از ثبت ۱۰ معامله واقعی/آزمایشی با تله‌متری کامل در جدول StrategyStats ارزیابی می‌شود.",
		MonteCarlo:   "شبیه‌سازی مونت‌کارلو: به‌دلیل نیاز به تله‌متری لحظه‌ای غیرقابل بازتولید در OHLCV، آزمون تصادفی بر مبنای کندل تاریخچه اجرا نشد.",
		Verdict:      explanation,
	}
	return ValidationResult{
		Symbol:                symbol,
		Timeframe:             timeframe,
		StrategyID:            target.id,
		StrategyName:          target.name,
		StrategyNameFA:        target.nameFA,
		Category:              target.category,
		RequiresLiveTelemetry: true,
		Status:                StatusLivePaperRequired,
		CandleCount:           candleCount,
		FoldsCount:            foldsCount,
		CostModel:             cfg.Cost,
		Folds:                 []FoldResult{},
		MonteCarlo:            mc,
		Gate:                  gate,
		Approved:              false,
		RejectionReasonFA:     "",
		ExplanationFA:         explanation,
		ExplainFA:             explain,
		CreatedAt:             now,
	}
}

func sortedCandlesCopy(in []models.Candle) []models.Candle {
	out := make([]models.Candle, len(in))
	copy(out, in)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].OpenTime.Before(out[j].OpenTime)
	})
	return out
}

func classifyDataErr(err error) error {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "is required"), strings.Contains(msg, "unsupported"), strings.Contains(msg, "could not resolve"):
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	case strings.Contains(msg, "database"):
		return fmt.Errorf("%w: %v", ErrDatabase, err)
	default:
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
}

func round4(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}
