package data

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"tradebot/internal/market"
	"tradebot/internal/models"
)

// DataSnapshot is an immutable, pre-fetched multi-source market snapshot passed to strategies
// so strategy evaluation remains pure and never performs HTTP or database calls.
type DataSnapshot struct {
	Symbol             models.Symbol          `json:"symbol"`
	Timeframe          string                 `json:"timeframe"`
	CapturedAt         time.Time              `json:"capturedAt"`
	Candles            []models.Candle        `json:"candles"`
	HTFTimeframe       string                 `json:"htfTimeframe,omitempty"`
	HTFCandles         []models.Candle        `json:"htfCandles,omitempty"`
	OrderBookImbalance *float64               `json:"orderBookImbalance,omitempty"`
	SpreadBps          *float64               `json:"spreadBps,omitempty"`
	FundingRate        *float64               `json:"fundingRate,omitempty"`
	OpenInterest       *float64               `json:"openInterest,omitempty"`
	MacroEvents        []models.EconomicEvent `json:"macroEvents,omitempty"`
	Metrics            *models.CoinMetrics    `json:"metrics,omitempty"`
	SourceErrors       map[string]string      `json:"sourceErrors,omitempty"`
}

// DataService aggregates OHLCV, order book depth, derivatives telemetry, CoinGecko metrics,
// and macro calendar events into a cached DataSnapshot.
type DataService interface {
	GetSnapshot(ctx context.Context, symbolQuery, timeframe string) (*DataSnapshot, error)
}

type CandleSource interface {
	GetOrDownload(ctx context.Context, query, timeframe string, forceRefresh bool) (*models.HistoryResponse, error)
}

type SpotDepthSource interface {
	FetchOrderBookDepth(ctx context.Context, pair string, limit int) (*market.OrderBookStats, error)
}

type DerivativesSource interface {
	FetchFundingRate(ctx context.Context, exchangePair string) (float64, error)
	FetchOpenInterest(ctx context.Context, exchangePair string) (float64, error)
}

type MetricsSource interface {
	GetCryptoMetrics(ctx context.Context, exchangePair string) (*models.CoinMetrics, bool, error)
}

type MacroCalendarSource interface {
	GetMacroEvents(ctx context.Context, now time.Time) ([]market.EconomicEvent, error)
}

type Config struct {
	SnapshotTTL    time.Duration
	OrderBookLimit int
}

func DefaultConfig() Config {
	return Config{
		SnapshotTTL:    15 * time.Second,
		OrderBookLimit: 20,
	}
}

type cachedSnapshot struct {
	snap       DataSnapshot
	capturedAt time.Time
}

type Service struct {
	candles     CandleSource
	spotDepth   SpotDepthSource
	derivatives DerivativesSource
	metrics     MetricsSource
	calendar    MacroCalendarSource
	cfg         Config
	nowFn       func() time.Time

	mu    sync.RWMutex
	cache map[string]cachedSnapshot
}

func NewService(
	candles CandleSource,
	spotDepth SpotDepthSource,
	derivatives DerivativesSource,
	metrics MetricsSource,
	calendar MacroCalendarSource,
	cfg Config,
) *Service {
	def := DefaultConfig()
	if cfg.SnapshotTTL < 0 {
		cfg.SnapshotTTL = def.SnapshotTTL
	}
	if cfg.OrderBookLimit <= 0 {
		cfg.OrderBookLimit = def.OrderBookLimit
	}
	return &Service{
		candles:     candles,
		spotDepth:   spotDepth,
		derivatives: derivatives,
		metrics:     metrics,
		calendar:    calendar,
		cfg:         cfg,
		nowFn:       func() time.Time { return time.Now().UTC() },
		cache:       make(map[string]cachedSnapshot),
	}
}

// GetSnapshot resolves (symbolQuery, timeframe), checks the short snapshot cache, and concurrently
// aggregates all 4 data sources (Binance Spot/Futures or Yahoo Finance OHLCV, Binance Spot Depth,
// CoinGecko Metrics, and Economic Calendar Macro Events).
func (s *Service) GetSnapshot(ctx context.Context, symbolQuery, timeframe string) (*DataSnapshot, error) {
	trimmedSym := strings.TrimSpace(symbolQuery)
	if trimmedSym == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	resolved, ok := market.Resolve(trimmedSym)
	if !ok {
		return nil, fmt.Errorf("could not resolve symbol %q", trimmedSym)
	}

	tf := "1d"
	if rawTF := strings.TrimSpace(timeframe); rawTF != "" {
		canon, valid := market.CanonicalTimeframe(rawTF)
		if !valid {
			return nil, fmt.Errorf("unsupported timeframe %q", rawTF)
		}
		tf = canon
	}

	now := s.nowFn().UTC()
	cacheKey := strings.ToUpper(resolved.ExchangePair) + ":" + tf

	if s.cfg.SnapshotTTL > 0 {
		s.mu.RLock()
		hit, exists := s.cache[cacheKey]
		s.mu.RUnlock()
		if exists && now.Sub(hit.capturedAt) < s.cfg.SnapshotTTL {
			cp := cloneSnapshot(hit.snap)
			return &cp, nil
		}
	}

	if s.candles == nil {
		return nil, fmt.Errorf("candle source is not configured")
	}

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		srcErrs  = make(map[string]string)
		snap     = DataSnapshot{
			Symbol: models.Symbol{
				QueryName:    resolved.QueryName,
				DisplayName:  resolved.DisplayName,
				ExchangePair: resolved.ExchangePair,
				AssetClass:   resolved.AssetClass,
			},
			Timeframe:  tf,
			CapturedAt: now,
		}
		primaryErr error
	)

	recordErr := func(source string, err error) {
		if err == nil {
			return
		}
		mu.Lock()
		srcErrs[source] = err.Error()
		mu.Unlock()
	}

	// 1a. Primary OHLCV (Binance Spot or Yahoo Finance via cache-first HistoryService).
	wg.Add(1)
	go func() {
		defer wg.Done()
		hist, err := s.candles.GetOrDownload(ctx, resolved.ExchangePair, tf, false)
		if err != nil {
			mu.Lock()
			primaryErr = err
			mu.Unlock()
			return
		}
		if hist != nil {
			mu.Lock()
			snap.Symbol = hist.Symbol
			snap.Candles = append([]models.Candle(nil), hist.Candles...)
			mu.Unlock()
		}
	}()

	// 1b. Supervisory HTF OHLCV when timeframe maps cleanly (e.g. 15m -> 4h, 1h -> 1d).
	if htfTF, hasHTF := higherTimeframeFor(tf); hasHTF {
		snap.HTFTimeframe = htfTF
		wg.Add(1)
		go func() {
			defer wg.Done()
			hist, err := s.candles.GetOrDownload(ctx, resolved.ExchangePair, htfTF, false)
			if err != nil {
				recordErr("htf_candles", err)
				return
			}
			if hist != nil {
				mu.Lock()
				snap.HTFCandles = append([]models.Candle(nil), hist.Candles...)
				mu.Unlock()
			}
		}()
	}

	// 2 & 3. Crypto-specific Spot Depth, Futures Funding + Open Interest, and CoinGecko Metrics.
	if resolved.AssetClass == models.AssetCrypto {
		if s.spotDepth != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ob, err := s.spotDepth.FetchOrderBookDepth(ctx, resolved.ExchangePair, s.cfg.OrderBookLimit)
				if err != nil {
					recordErr("order_book", err)
					return
				}
				if ob != nil {
					imb := ob.Imbalance
					sp := ob.SpreadBps
					mu.Lock()
					snap.OrderBookImbalance = &imb
					snap.SpreadBps = &sp
					mu.Unlock()
				}
			}()
		}

		if s.derivatives != nil {
			wg.Add(2)
			go func() {
				defer wg.Done()
				rate, err := s.derivatives.FetchFundingRate(ctx, resolved.ExchangePair)
				if err != nil {
					recordErr("funding_rate", err)
					return
				}
				rCopy := rate
				mu.Lock()
				snap.FundingRate = &rCopy
				mu.Unlock()
			}()
			go func() {
				defer wg.Done()
				oi, err := s.derivatives.FetchOpenInterest(ctx, resolved.ExchangePair)
				if err != nil {
					recordErr("open_interest", err)
					return
				}
				oiCopy := oi
				mu.Lock()
				snap.OpenInterest = &oiCopy
				mu.Unlock()
			}()
		}

		if s.metrics != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				cm, _, err := s.metrics.GetCryptoMetrics(ctx, resolved.ExchangePair)
				if err != nil {
					recordErr("coingecko", err)
					return
				}
				if cm != nil {
					cp := *cm
					mu.Lock()
					snap.Metrics = &cp
					mu.Unlock()
				}
			}()
		}
	}

	// 4. Economic Calendar / Macro Events.
	if s.calendar != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ev, err := s.calendar.GetMacroEvents(ctx, now)
			if err != nil {
				recordErr("macro_calendar", err)
				return
			}
			mu.Lock()
			snap.MacroEvents = append([]models.EconomicEvent(nil), ev...)
			mu.Unlock()
		}()
	}

	wg.Wait()

	if primaryErr != nil {
		return nil, fmt.Errorf("snapshot candles (%s %s): %w", resolved.ExchangePair, tf, primaryErr)
	}
	if len(srcErrs) > 0 {
		snap.SourceErrors = srcErrs
	}

	if s.cfg.SnapshotTTL > 0 {
		s.mu.Lock()
		s.cache[cacheKey] = cachedSnapshot{
			snap:       cloneSnapshot(snap),
			capturedAt: now,
		}
		s.mu.Unlock()
	}

	return &snap, nil
}

func cloneSnapshot(in DataSnapshot) DataSnapshot {
	out := in
	if in.Candles != nil {
		out.Candles = append([]models.Candle(nil), in.Candles...)
	}
	if in.HTFCandles != nil {
		out.HTFCandles = append([]models.Candle(nil), in.HTFCandles...)
	}
	if in.MacroEvents != nil {
		out.MacroEvents = append([]models.EconomicEvent(nil), in.MacroEvents...)
	}
	if in.Metrics != nil {
		cp := *in.Metrics
		out.Metrics = &cp
	}
	if in.SourceErrors != nil {
		out.SourceErrors = make(map[string]string, len(in.SourceErrors))
		for k, v := range in.SourceErrors {
			out.SourceErrors[k] = v
		}
	}
	return out
}

func higherTimeframeFor(tf string) (string, bool) {
	switch tf {
	case "15m":
		return "4h", true
	case "1h":
		return "1d", true
	case "30m":
		return "4h", false
	case "5m":
		return "1h", false
	default:
		return "", false
	}
}
