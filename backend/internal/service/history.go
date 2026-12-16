package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"tradebot/internal/backtest"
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
	ErrNotCached    = errors.New("not cached")
)

type PriceActionResponse struct {
	Symbol      models.Symbol `json:"symbol"`
	Timeframe   string        `json:"timeframe"`
	Lookback    int           `json:"lookback"`
	CandleCount int           `json:"candleCount"`
	OnlyActive  bool          `json:"onlyActive"`
	MaxZones    int           `json:"maxZones"`
	priceaction.Analysis
}

type serviceError struct {
	kind    error
	message string
	cause   error
}

func (e *serviceError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.message, e.cause)
	}
	return e.message
}

func (e *serviceError) Unwrap() []error {
	if e.cause != nil {
		return []error{e.kind, e.cause}
	}
	return []error{e.kind}
}

func newServiceError(kind error, message string, cause error) error {
	return &serviceError{kind: kind, message: message, cause: cause}
}

type HistoryStore interface {
	FindSymbolByQuery(ctx context.Context, query string) (*models.Symbol, error)
	UpsertSymbol(ctx context.Context, sym models.Symbol) (models.Symbol, error)
	CountCandles(ctx context.Context, symbolID int64, timeframe string) (int, error)
	GetCandles(ctx context.Context, symbolID int64, timeframe string) ([]models.Candle, error)
	GetDatasetMeta(ctx context.Context, symbolID int64, timeframe string) (*models.DatasetMeta, error)
	ReplaceCandles(ctx context.Context, symbolID int64, timeframe string, candles []models.Candle, source string) error
	ListCachedSymbols(ctx context.Context) ([]models.SymbolSummary, error)
	InsertBacktestRun(ctx context.Context, run models.BacktestRun) (models.BacktestRun, error)
	UpsertStrategyStat(ctx context.Context, st models.StrategyStat) (models.StrategyStat, error)
	ListBacktestRuns(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]models.BacktestRun, error)
	ListStrategyStats(ctx context.Context, symbolID int64, timeframe, strategyID string) ([]models.StrategyStat, error)
	GetDatasetPriceStats(ctx context.Context, symbolID int64) (*models.DatasetPriceStats, error)
}

type MetricsMarket interface {
	GetCryptoMetrics(ctx context.Context, exchangePair string) (*market.CoinMetrics, bool, error)
}

type FundingMarket interface {
	FetchFundingRate(ctx context.Context, exchangePair string) (float64, error)
}

type BinanceMarket interface {
	ValidatePair(ctx context.Context, pair string) (bool, error)
	FetchHistory(ctx context.Context, pair, timeframe string) ([]models.Candle, error)
}

type YahooMarket interface {
	FetchHistory(ctx context.Context, symbol, timeframe string) ([]models.Candle, error)
}

type HistoryService struct {
	store   HistoryStore
	binance BinanceMarket
	yahoo   YahooMarket
	metrics MetricsMarket
	funding FundingMarket
}

func NewHistoryService(store *db.Store, binance *market.Client, yahoo *market.YahooClient) *HistoryService {
	if yahoo == nil {
		yahoo = market.NewYahooClient()
	}
	var metricsCache market.CoinMetricsCache
	if store != nil {
		metricsCache = store
	}
	return &HistoryService{
		store:   store,
		binance: binance,
		yahoo:   yahoo,
		metrics: market.NewMetricsClient(metricsCache),
		funding: market.NewFundingClient(),
	}
}

// NewHistoryServiceWithDeps constructs a HistoryService with custom store/market implementations (used in tests).
func NewHistoryServiceWithDeps(store HistoryStore, binance BinanceMarket, yahoo YahooMarket) *HistoryService {
	return &HistoryService{
		store:   store,
		binance: binance,
		yahoo:   yahoo,
		metrics: market.NewMetricsClient(nil),
	}
}

func (s *HistoryService) SetMetricsClient(mc MetricsMarket) {
	s.metrics = mc
}

func (s *HistoryService) SetFundingClient(fc FundingMarket) {
	s.funding = fc
}

func (s *HistoryService) GetOrDownload(ctx context.Context, query, timeframe string, forceRefresh bool) (*models.HistoryResponse, error) {
	rawTF := strings.TrimSpace(timeframe)
	if rawTF == "" {
		timeframe = "1d"
	} else {
		canon, ok := market.CanonicalTimeframe(rawTF)
		if !ok {
			return nil, newServiceError(
				ErrInvalidInput,
				fmt.Sprintf("unsupported timeframe %q; supported: %s", rawTF, strings.Join(market.SupportedTimeframes, ", ")),
				nil,
			)
		}
		timeframe = canon
	}

	res, ok := market.Resolve(query)
	if !ok {
		return nil, newServiceError(
			ErrInvalidInput,
			fmt.Sprintf("could not resolve symbol %q", strings.TrimSpace(query)),
			nil,
		)
	}

	if !forceRefresh {
		sym, err := s.store.FindSymbolByQuery(ctx, res.ExchangePair)
		if err != nil {
			return nil, newServiceError(ErrDatabase, fmt.Sprintf("find symbol %s", res.ExchangePair), err)
		}
		if sym != nil {
			count, err := s.store.CountCandles(ctx, sym.ID, timeframe)
			if err != nil {
				return nil, newServiceError(ErrDatabase, fmt.Sprintf("count candles %s %s", res.ExchangePair, timeframe), err)
			}
			if count > 0 {
				candles, err := s.store.GetCandles(ctx, sym.ID, timeframe)
				if err != nil {
					return nil, newServiceError(ErrDatabase, fmt.Sprintf("get candles %s %s", res.ExchangePair, timeframe), err)
				}
				meta, err := s.store.GetDatasetMeta(ctx, sym.ID, timeframe)
				if err != nil {
					return nil, newServiceError(ErrDatabase, fmt.Sprintf("get dataset metadata %s %s", res.ExchangePair, timeframe), err)
				}
				return &models.HistoryResponse{
					Symbol:      *sym,
					Timeframe:   timeframe,
					Source:      "cache",
					CandleCount: len(candles),
					Candles:     candles,
					Meta:        meta,
				}, nil
			}
		}
	}

	var (
		candles []models.Candle
		source  string
	)
	switch res.Source {
	case market.SourceBinance:
		valid, err := s.binance.ValidatePair(ctx, res.ExchangePair)
		if err != nil {
			return nil, newServiceError(ErrUpstream, fmt.Sprintf("binance validation failed for %s", res.ExchangePair), err)
		}
		if !valid {
			return nil, newServiceError(
				ErrInvalidInput,
				fmt.Sprintf("symbol %q (%s) is not available on Binance", strings.TrimSpace(query), res.ExchangePair),
				nil,
			)
		}
		candles, err = s.binance.FetchHistory(ctx, res.ExchangePair, timeframe)
		if err != nil {
			return nil, newServiceError(ErrUpstream, fmt.Sprintf("binance download failed for %s (%s)", res.ExchangePair, timeframe), err)
		}
		source = market.SourceBinance

	case market.SourceYahoo:
		var err error
		candles, err = s.yahoo.FetchHistory(ctx, res.ExchangePair, timeframe)
		if err != nil {
			return nil, newServiceError(ErrUpstream, fmt.Sprintf("yahoo download failed for %s (%s)", res.ExchangePair, timeframe), err)
		}
		source = market.SourceYahoo

	default:
		return nil, newServiceError(ErrInvalidInput, fmt.Sprintf("unsupported market source %q", res.Source), nil)
	}

	candles = dedupeAndSortCandles(candles)
	if len(candles) == 0 {
		return nil, newServiceError(ErrUpstream, fmt.Sprintf("no candles returned for %s (%s)", res.ExchangePair, timeframe), nil)
	}

	sym, err := s.store.UpsertSymbol(ctx, models.Symbol{
		QueryName:    res.QueryName,
		DisplayName:  res.DisplayName,
		ExchangePair: res.ExchangePair,
		AssetClass:   res.AssetClass,
	})
	if err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("upsert symbol %s", res.ExchangePair), err)
	}

	if err := s.store.ReplaceCandles(ctx, sym.ID, timeframe, candles, source); err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("persist candles %s %s", res.ExchangePair, timeframe), err)
	}

	meta, err := s.store.GetDatasetMeta(ctx, sym.ID, timeframe)
	if err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("get dataset metadata %s %s", res.ExchangePair, timeframe), err)
	}

	return &models.HistoryResponse{
		Symbol:      sym,
		Timeframe:   timeframe,
		Source:      "download",
		CandleCount: len(candles),
		Candles:     candles,
		Meta:        meta,
	}, nil
}

func (s *HistoryService) ListCached(ctx context.Context) ([]models.SymbolSummary, error) {
	items, err := s.store.ListCachedSymbols(ctx)
	if err != nil {
		return nil, newServiceError(ErrDatabase, "list cached symbols", err)
	}
	return items, nil
}

func (s *HistoryService) Search(query string) []models.SearchResult {
	return market.Search(query)
}

func (s *HistoryService) Timeframes() []string {
	return market.SupportedTimeframes
}

func (s *HistoryService) PriceAction(ctx context.Context, query, timeframe string, lookback int, opts priceaction.FilterOptions) (*PriceActionResponse, error) {
	rawTF := strings.TrimSpace(timeframe)
	if rawTF == "" {
		timeframe = "1d"
	} else {
		canon, ok := market.CanonicalTimeframe(rawTF)
		if !ok {
			return nil, newServiceError(
				ErrInvalidInput,
				fmt.Sprintf("unsupported timeframe %q; supported: %s", rawTF, strings.Join(market.SupportedTimeframes, ", ")),
				nil,
			)
		}
		timeframe = canon
	}

	if lookback <= 0 {
		return nil, newServiceError(ErrInvalidInput, "lookback must be a positive integer", nil)
	}
	if opts.MaxZones <= 0 {
		opts.MaxZones = priceaction.DefaultFilterOptions().MaxZones
	}

	res, ok := market.Resolve(query)
	if !ok {
		return nil, newServiceError(ErrInvalidInput, fmt.Sprintf("could not resolve symbol %q", strings.TrimSpace(query)), nil)
	}

	sym, err := s.store.FindSymbolByQuery(ctx, res.ExchangePair)
	if err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("find symbol %s", res.ExchangePair), err)
	}
	if sym == nil {
		return nil, newServiceError(ErrNotCached, fmt.Sprintf("symbol %s is not cached yet", res.ExchangePair), nil)
	}

	candles, err := s.store.GetCandles(ctx, sym.ID, timeframe)
	if err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("get candles %s %s", res.ExchangePair, timeframe), err)
	}
	if len(candles) == 0 {
		return nil, newServiceError(ErrNotCached, fmt.Sprintf("no cached candles for %s (%s)", res.ExchangePair, timeframe), nil)
	}

	if len(candles) > lookback {
		candles = candles[len(candles)-lookback:]
	}

	latest := candles[0]
	for _, c := range candles[1:] {
		if c.OpenTime.After(latest.OpenTime) {
			latest = c
		}
	}

	cfg := priceaction.DefaultConfig()
	cfg.MaxSRZones = 30
	cfg.MaxLiquidityLevels = 30
	rawAnalysis := priceaction.Analyze(candles, timeframe, cfg)
	analysis := priceaction.FilterAnalysis(rawAnalysis, latest.Close, opts)

	return &PriceActionResponse{
		Symbol:      *sym,
		Timeframe:   timeframe,
		Lookback:    lookback,
		CandleCount: len(candles),
		OnlyActive:  opts.OnlyActive,
		MaxZones:    opts.MaxZones,
		Analysis:    analysis,
	}, nil
}

type BacktestRequest struct {
	Symbol               string  `json:"symbol"`
	Timeframe            string  `json:"timeframe"`
	StrategyID           string  `json:"strategyId"`
	Lookback             int     `json:"lookback"`
	UseFundamentalFilter *bool   `json:"useFundamentalFilter,omitempty"`
	SpreadBps            float64 `json:"spreadBps,omitempty"`
	FeeBps               float64 `json:"feeBps,omitempty"`
	SlippageBps          float64 `json:"slippageBps,omitempty"`
}

type BacktestResponse struct {
	Symbol      models.Symbol     `json:"symbol"`
	Timeframe   string            `json:"timeframe"`
	CandleCount int               `json:"candleCount"`
	Results     []backtest.Result `json:"results"`
}

type BacktestRunsResponse struct {
	Runs  []models.BacktestRun  `json:"runs"`
	Stats []models.StrategyStat `json:"stats"`
}

func (s *HistoryService) RunBacktest(ctx context.Context, req BacktestRequest) (*BacktestResponse, error) {
	query := strings.TrimSpace(req.Symbol)
	if query == "" {
		return nil, newServiceError(ErrInvalidInput, "symbol is required", nil)
	}
	rawTF := strings.TrimSpace(req.Timeframe)
	timeframe := "1d"
	if rawTF != "" {
		canon, ok := market.CanonicalTimeframe(rawTF)
		if !ok {
			return nil, newServiceError(
				ErrInvalidInput,
				fmt.Sprintf("unsupported timeframe %q; supported: %s", rawTF, strings.Join(market.SupportedTimeframes, ", ")),
				nil,
			)
		}
		timeframe = canon
	}

	var strategies []strategy.Strategy
	stratID := strings.TrimSpace(req.StrategyID)
	if stratID == "" || strings.EqualFold(stratID, "all") {
		strategies = strategy.AllStrategies()
	} else {
		st, ok := strategy.LookupStrategy(stratID)
		if !ok {
			return nil, newServiceError(ErrInvalidInput, fmt.Sprintf("unknown strategyId %q", stratID), nil)
		}
		strategies = []strategy.Strategy{st}
	}

	res, ok := market.Resolve(query)
	if !ok {
		return nil, newServiceError(ErrInvalidInput, fmt.Sprintf("could not resolve symbol %q", query), nil)
	}

	sym, err := s.store.FindSymbolByQuery(ctx, res.ExchangePair)
	if err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("find symbol %s", res.ExchangePair), err)
	}
	if sym == nil {
		return nil, newServiceError(ErrNotCached, fmt.Sprintf("symbol %s is not cached yet", res.ExchangePair), nil)
	}

	candles, err := s.store.GetCandles(ctx, sym.ID, timeframe)
	if err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("get candles %s %s", res.ExchangePair, timeframe), err)
	}
	if len(candles) == 0 {
		return nil, newServiceError(ErrNotCached, fmt.Sprintf("no cached candles for %s (%s)", res.ExchangePair, timeframe), nil)
	}

	if req.Lookback > 0 && len(candles) > req.Lookback {
		candles = candles[len(candles)-req.Lookback:]
	}

	var fundingRatePtr *float64
	if sym.AssetClass == models.AssetCrypto && s.funding != nil {
		if rate, fErr := s.funding.FetchFundingRate(ctx, sym.ExchangePair); fErr == nil {
			fundingRatePtr = &rate
		}
	}

	var filter strategy.FundamentalFilter
	useFilter := req.UseFundamentalFilter == nil || *req.UseFundamentalFilter
	if useFilter {
		var btcCandles []models.Candle
		if sym.AssetClass == models.AssetCrypto && !strings.EqualFold(sym.ExchangePair, "BTCUSDT") {
			if btcSym, btcErr := s.store.FindSymbolByQuery(ctx, "BTCUSDT"); btcErr == nil && btcSym != nil {
				if bc, cErr := s.store.GetCandles(ctx, btcSym.ID, timeframe); cErr == nil {
					btcCandles = bc
				}
			}
		}
		var events []strategy.EconomicEvent
		if path := strings.TrimSpace(os.Getenv("ECONOMIC_CALENDAR_PATH")); path != "" {
			if loaded, lErr := strategy.LoadEventsFromFile(path); lErr == nil {
				events = loaded
			}
		}
		macroFilter := strategy.NewMacroFundamentalFilter(events, btcCandles)
		if fundingRatePtr != nil {
			macroFilter.MaxFundingRate = strategy.MaxCrowdedLongFunding
			macroFilter.FundingRates[strings.ToUpper(sym.ExchangePair)] = *fundingRatePtr
		}
		filter = macroFilter
	}

	cfg := backtest.DefaultConfig(sym.AssetClass)
	cfg.FundingRate = fundingRatePtr
	if htfTF, ok := strategy.HigherTimeframeFor(timeframe); ok {
		if htfCandles, hErr := s.store.GetCandles(ctx, sym.ID, htfTF); hErr == nil && len(htfCandles) > 0 {
			cfg.HTFCandles = htfCandles
		}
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

	results := make([]backtest.Result, 0, len(strategies))
	for _, st := range strategies {
		bt := backtest.Run(ctx, *sym, timeframe, candles, st, filter, cfg)

		savedRun, err := s.store.InsertBacktestRun(ctx, bt.Run)
		if err != nil {
			return nil, newServiceError(ErrDatabase, fmt.Sprintf("save backtest run %s %s", sym.ExchangePair, st.ID()), err)
		}
		bt.Run = savedRun

		savedStats := make([]models.StrategyStat, 0, len(bt.Stats))
		for _, stat := range bt.Stats {
			savedStat, err := s.store.UpsertStrategyStat(ctx, stat)
			if err != nil {
				return nil, newServiceError(ErrDatabase, fmt.Sprintf("save strategy stats %s %s %s", sym.ExchangePair, st.ID(), stat.Regime), err)
			}
			savedStats = append(savedStats, savedStat)
		}
		bt.Stats = savedStats
		results = append(results, bt)
	}

	return &BacktestResponse{
		Symbol:      *sym,
		Timeframe:   timeframe,
		CandleCount: len(candles),
		Results:     results,
	}, nil
}

func (s *HistoryService) ListBacktestRuns(ctx context.Context, symbolQuery, timeframe, strategyID string, limit int) (*BacktestRunsResponse, error) {
	var symbolID int64
	if q := strings.TrimSpace(symbolQuery); q != "" {
		if res, ok := market.Resolve(q); ok {
			sym, err := s.store.FindSymbolByQuery(ctx, res.ExchangePair)
			if err != nil {
				return nil, newServiceError(ErrDatabase, fmt.Sprintf("find symbol %s", res.ExchangePair), err)
			}
			if sym == nil {
				return &BacktestRunsResponse{Runs: []models.BacktestRun{}, Stats: []models.StrategyStat{}}, nil
			}
			symbolID = sym.ID
		}
	}

	tf := ""
	if rawTF := strings.TrimSpace(timeframe); rawTF != "" {
		canon, ok := market.CanonicalTimeframe(rawTF)
		if !ok {
			return nil, newServiceError(ErrInvalidInput, fmt.Sprintf("unsupported timeframe %q", rawTF), nil)
		}
		tf = canon
	}

	stratID := strings.TrimSpace(strategyID)
	runs, err := s.store.ListBacktestRuns(ctx, symbolID, tf, stratID, limit)
	if err != nil {
		return nil, newServiceError(ErrDatabase, "list backtest runs", err)
	}
	stats, err := s.store.ListStrategyStats(ctx, symbolID, tf, stratID)
	if err != nil {
		return nil, newServiceError(ErrDatabase, "list strategy stats", err)
	}
	return &BacktestRunsResponse{
		Runs:  runs,
		Stats: stats,
	}, nil
}

type AssetMetricsResponse struct {
	Symbol             models.Symbol `json:"symbol"`
	Currency           string        `json:"currency"`
	Source             string        `json:"source"`
	Cached             bool          `json:"cached"`
	CoinGeckoID        string        `json:"coinGeckoId,omitempty"`
	CurrentPrice       *float64      `json:"currentPrice,omitempty"`
	MarketCap          *float64      `json:"marketCap,omitempty"`
	MarketCapRank      *int          `json:"marketCapRank,omitempty"`
	CirculatingSupply  *float64      `json:"circulatingSupply,omitempty"`
	ATH                *float64      `json:"ath,omitempty"`
	ATHChangePct       *float64      `json:"athChangePercentage,omitempty"`
	ATHDate            *time.Time    `json:"athDate,omitempty"`
	ATL                *float64      `json:"atl,omitempty"`
	ATLChangePct       *float64      `json:"atlChangePercentage,omitempty"`
	ATLDate            *time.Time    `json:"atlDate,omitempty"`
	DatasetHigh        *float64      `json:"datasetHigh,omitempty"`
	DatasetLow         *float64      `json:"datasetLow,omitempty"`
	DatasetCandleCount int           `json:"datasetCandleCount"`
	FetchedAt          *time.Time    `json:"fetchedAt,omitempty"`
	MetricsWarning     string        `json:"metricsWarning,omitempty"`
}

func (s *HistoryService) GetAssetMetrics(ctx context.Context, query string) (*AssetMetricsResponse, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, newServiceError(ErrInvalidInput, "symbol is required", nil)
	}
	res, ok := market.Resolve(trimmed)
	if !ok {
		return nil, newServiceError(ErrInvalidInput, fmt.Sprintf("could not resolve symbol %q", trimmed), nil)
	}

	symModel := models.Symbol{
		QueryName:    res.QueryName,
		DisplayName:  res.DisplayName,
		ExchangePair: res.ExchangePair,
		AssetClass:   res.AssetClass,
	}
	stats := &models.DatasetPriceStats{}

	if sym, err := s.store.FindSymbolByQuery(ctx, res.ExchangePair); err != nil {
		return nil, newServiceError(ErrDatabase, fmt.Sprintf("find symbol %s", res.ExchangePair), err)
	} else if sym != nil {
		symModel = *sym
		if ds, err := s.store.GetDatasetPriceStats(ctx, sym.ID); err != nil {
			return nil, newServiceError(ErrDatabase, fmt.Sprintf("dataset stats %s", res.ExchangePair), err)
		} else if ds != nil {
			stats = ds
		}
	}

	out := &AssetMetricsResponse{
		Symbol:             symModel,
		Currency:           "usd",
		Source:             "candles",
		CurrentPrice:       stats.LatestClose,
		DatasetHigh:        stats.High,
		DatasetLow:         stats.Low,
		DatasetCandleCount: stats.CandleCount,
	}

	if res.AssetClass == models.AssetCrypto && s.metrics != nil {
		cm, fromCache, err := s.metrics.GetCryptoMetrics(ctx, res.ExchangePair)
		if err != nil {
			out.MetricsWarning = err.Error()
		} else if cm != nil {
			out.CoinGeckoID = cm.CoinGeckoID
			out.Cached = fromCache
			out.MarketCap = cm.MarketCap
			out.MarketCapRank = cm.MarketCapRank
			out.CirculatingSupply = cm.CirculatingSupply
			out.ATH = cm.ATH
			out.ATHChangePct = cm.ATHChangePct
			out.ATHDate = cm.ATHDate
			out.ATL = cm.ATL
			out.ATLChangePct = cm.ATLChangePct
			out.ATLDate = cm.ATLDate
			fetched := cm.FetchedAt
			out.FetchedAt = &fetched
			if cm.CurrentPrice != nil {
				out.CurrentPrice = cm.CurrentPrice
			}
			if stats.CandleCount > 0 {
				out.Source = "coingecko+candles"
			} else {
				out.Source = "coingecko"
			}
		}
	}

	return out, nil
}

func dedupeAndSortCandles(in []models.Candle) []models.Candle {
	if len(in) == 0 {
		return nil
	}
	byTime := make(map[int64]models.Candle, len(in))
	for _, c := range in {
		byTime[c.OpenTime.UTC().UnixMilli()] = c
	}
	out := make([]models.Candle, 0, len(byTime))
	for _, c := range byTime {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].OpenTime.Before(out[j].OpenTime)
	})
	return out
}
