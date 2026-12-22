package data

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"tradebot/internal/market"
	"tradebot/internal/models"
)

// DataSnapshot is an immutable, pre-fetched multi-source market snapshot passed to strategies
// so strategy evaluation remains pure and never performs HTTP or database calls.
type DataSnapshot struct {
	Symbol               models.Symbol          `json:"symbol"`
	Timeframe            string                 `json:"timeframe"`
	CapturedAt           time.Time              `json:"capturedAt"`
	Candles              []models.Candle        `json:"candles"`
	HTFTimeframe         string                 `json:"htfTimeframe,omitempty"`
	HTFCandles           []models.Candle        `json:"htfCandles,omitempty"`
	DXYCandles           []models.Candle        `json:"dxyCandles,omitempty"`
	BTCCandles           []models.Candle        `json:"btcCandles,omitempty"`
	EURCandles           []models.Candle        `json:"eurCandles,omitempty"`
	GoldCandles          []models.Candle        `json:"goldCandles,omitempty"`
	OilCandles           []models.Candle        `json:"oilCandles,omitempty"`
	OrderBookImbalance   *float64               `json:"orderBookImbalance,omitempty"`
	SpreadBps            *float64               `json:"spreadBps,omitempty"`
	FundingRate          *float64               `json:"fundingRate,omitempty"`
	OpenInterest         *float64               `json:"openInterest,omitempty"`
	Volume24hUSD         *float64               `json:"volume24hUsd,omitempty"`
	VolumeMarketCapRatio *float64               `json:"volumeMarketCapRatio,omitempty"`
	MacroEvents          []models.EconomicEvent `json:"macroEvents,omitempty"`
	Metrics              *models.CoinMetrics    `json:"metrics,omitempty"`
	SourceErrors         map[string]string      `json:"sourceErrors,omitempty"`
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

type YahooDirectSource interface {
	FetchHistory(ctx context.Context, symbol, timeframe string) ([]models.Candle, error)
}

type CoinVolumeSource interface {
	FetchCoinVolume24hUSD(ctx context.Context, coinGeckoID string) (float64, error)
}

type Config struct {
	SnapshotTTL    time.Duration
	BenchmarkTTL   time.Duration
	OrderBookLimit int
}

func DefaultConfig() Config {
	return Config{
		SnapshotTTL:    15 * time.Second,
		BenchmarkTTL:   15 * time.Minute,
		OrderBookLimit: 20,
	}
}

type cachedSnapshot struct {
	snap       DataSnapshot
	capturedAt time.Time
}

type cachedCandles struct {
	candles   []models.Candle
	fetchedAt time.Time
}

type cachedScalar struct {
	value     float64
	fetchedAt time.Time
}

type Service struct {
	candles     CandleSource
	spotDepth   SpotDepthSource
	derivatives DerivativesSource
	metrics     MetricsSource
	calendar    MacroCalendarSource
	yahoo       YahooDirectSource
	coinVol     CoinVolumeSource
	cfg         Config
	nowFn       func() time.Time

	mu             sync.RWMutex
	cache          map[string]cachedSnapshot
	benchmarkCache map[string]cachedCandles
	volCache       map[string]cachedScalar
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
	if cfg.BenchmarkTTL <= 0 {
		cfg.BenchmarkTTL = def.BenchmarkTTL
	}
	if cfg.OrderBookLimit <= 0 {
		cfg.OrderBookLimit = def.OrderBookLimit
	}
	return &Service{
		candles:        candles,
		spotDepth:      spotDepth,
		derivatives:    derivatives,
		metrics:        metrics,
		calendar:       calendar,
		yahoo:          market.NewYahooClient(),
		coinVol:        &httpCoinVolumeClient{http: &http.Client{Timeout: 6 * time.Second}},
		cfg:            cfg,
		nowFn:          func() time.Time { return time.Now().UTC() },
		cache:          make(map[string]cachedSnapshot),
		benchmarkCache: make(map[string]cachedCandles),
		volCache:       make(map[string]cachedScalar),
	}
}

func (s *Service) SetYahooSource(y YahooDirectSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.yahoo = y
}

func (s *Service) SetCoinVolumeSource(v CoinVolumeSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.coinVol = v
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

	// 5. Cross-asset benchmarks & CoinGecko 24h volume (with caching).
	upperPair := strings.ToUpper(resolved.ExchangePair)
	wg.Add(1)
	go func() {
		defer wg.Done()
		dxy, err := s.fetchCachedYahooCandles(ctx, "DX-Y.NYB", tf, now)
		if err != nil {
			recordErr("dxy", err)
			return
		}
		mu.Lock()
		snap.DXYCandles = dxy
		mu.Unlock()
	}()
	if resolved.AssetClass == models.AssetForex {
		if upperPair != "EURUSD=X" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				eur, err := s.fetchCachedBenchmarkCandles(ctx, "EURUSD=X", tf, now)
				if err != nil {
					recordErr("eur_benchmark", err)
					return
				}
				mu.Lock()
				snap.EURCandles = eur
				mu.Unlock()
			}()
		}
	} else if resolved.AssetClass == models.AssetCrypto {
		if upperPair != "BTCUSDT" {
			wg.Add(1)
			go func() {
				defer wg.Done()
				btc, err := s.fetchCachedBenchmarkCandles(ctx, "BTCUSDT", tf, now)
				if err != nil {
					recordErr("btc_benchmark", err)
					return
				}
				mu.Lock()
				snap.BTCCandles = btc
				mu.Unlock()
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			vol24, vErr := s.fetchCachedCoinVolume24h(ctx, upperPair, now)
			if vErr != nil {
				recordErr("coingecko_volume", vErr)
				return
			}
			vCopy := vol24
			mu.Lock()
			snap.Volume24hUSD = &vCopy
			mu.Unlock()
		}()
	}

	if upperPair != "GC=F" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gold, err := s.fetchCachedBenchmarkCandles(ctx, "GC=F", tf, now)
			if err != nil {
				recordErr("gold_benchmark", err)
				return
			}
			mu.Lock()
			snap.GoldCandles = gold
			mu.Unlock()
		}()
	}
	if upperPair != "CL=F" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			oil, err := s.fetchCachedBenchmarkCandles(ctx, "CL=F", tf, now)
			if err != nil {
				recordErr("oil_benchmark", err)
				return
			}
			mu.Lock()
			snap.OilCandles = oil
			mu.Unlock()
		}()
	}

	wg.Wait()

	if primaryErr != nil {
		return nil, fmt.Errorf("snapshot candles (%s %s): %w", resolved.ExchangePair, tf, primaryErr)
	}

	// Avoid self-refetching when the target asset itself is one of the benchmark proxies.
	switch upperPair {
	case "BTCUSDT":
		snap.BTCCandles = append([]models.Candle(nil), snap.Candles...)
	case "EURUSD=X":
		snap.EURCandles = append([]models.Candle(nil), snap.Candles...)
	case "GC=F":
		snap.GoldCandles = append([]models.Candle(nil), snap.Candles...)
	case "CL=F":
		snap.OilCandles = append([]models.Candle(nil), snap.Candles...)
	}

	if resolved.AssetClass == models.AssetCrypto {
		if snap.Volume24hUSD == nil {
			if derived := estimate24hDollarVolume(snap.Candles); derived > 0 {
				snap.Volume24hUSD = &derived
			}
		}
		if snap.Volume24hUSD != nil && snap.Metrics != nil && snap.Metrics.MarketCap != nil && *snap.Metrics.MarketCap > 0 {
			ratio := *snap.Volume24hUSD / *snap.Metrics.MarketCap
			snap.VolumeMarketCapRatio = &ratio
		}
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
	if in.DXYCandles != nil {
		out.DXYCandles = append([]models.Candle(nil), in.DXYCandles...)
	}
	if in.BTCCandles != nil {
		out.BTCCandles = append([]models.Candle(nil), in.BTCCandles...)
	}
	if in.EURCandles != nil {
		out.EURCandles = append([]models.Candle(nil), in.EURCandles...)
	}
	if in.GoldCandles != nil {
		out.GoldCandles = append([]models.Candle(nil), in.GoldCandles...)
	}
	if in.OilCandles != nil {
		out.OilCandles = append([]models.Candle(nil), in.OilCandles...)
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

func (s *Service) fetchCachedYahooCandles(ctx context.Context, symbol, tf string, now time.Time) ([]models.Candle, error) {
	key := "yahoo:" + strings.ToUpper(symbol) + ":" + tf
	s.mu.RLock()
	cached, ok := s.benchmarkCache[key]
	yahooSrc := s.yahoo
	ttl := s.cfg.BenchmarkTTL
	s.mu.RUnlock()

	if ok && now.Sub(cached.fetchedAt) < ttl && len(cached.candles) > 0 {
		return append([]models.Candle(nil), cached.candles...), nil
	}
	if yahooSrc == nil {
		return nil, fmt.Errorf("yahoo source is not configured")
	}
	bars, err := yahooSrc.FetchHistory(ctx, symbol, tf)
	if err != nil {
		if ok && len(cached.candles) > 0 {
			return append([]models.Candle(nil), cached.candles...), nil
		}
		return nil, err
	}
	s.mu.Lock()
	s.benchmarkCache[key] = cachedCandles{
		candles:   append([]models.Candle(nil), bars...),
		fetchedAt: now,
	}
	s.mu.Unlock()
	return bars, nil
}

func (s *Service) fetchCachedBenchmarkCandles(ctx context.Context, pair, tf string, now time.Time) ([]models.Candle, error) {
	key := "bench:" + strings.ToUpper(pair) + ":" + tf
	s.mu.RLock()
	cached, ok := s.benchmarkCache[key]
	candleSrc := s.candles
	ttl := s.cfg.BenchmarkTTL
	s.mu.RUnlock()

	if ok && now.Sub(cached.fetchedAt) < ttl && len(cached.candles) > 0 {
		return append([]models.Candle(nil), cached.candles...), nil
	}
	if candleSrc == nil {
		return nil, fmt.Errorf("candle source is not configured")
	}
	hist, err := candleSrc.GetOrDownload(ctx, pair, tf, false)
	if err != nil || hist == nil || len(hist.Candles) == 0 {
		if ok && len(cached.candles) > 0 {
			return append([]models.Candle(nil), cached.candles...), nil
		}
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("no benchmark candles returned for %s", pair)
	}
	s.mu.Lock()
	s.benchmarkCache[key] = cachedCandles{
		candles:   append([]models.Candle(nil), hist.Candles...),
		fetchedAt: now,
	}
	s.mu.Unlock()
	return hist.Candles, nil
}

func (s *Service) fetchCachedCoinVolume24h(ctx context.Context, pair string, now time.Time) (float64, error) {
	cgID, _ := market.CoinGeckoIDForPair(pair)
	if cgID == "" {
		return 0, fmt.Errorf("no CoinGecko mapping for %s", pair)
	}
	s.mu.RLock()
	cached, ok := s.volCache[cgID]
	src := s.coinVol
	ttl := s.cfg.BenchmarkTTL
	s.mu.RUnlock()

	if ok && now.Sub(cached.fetchedAt) < ttl && cached.value > 0 {
		return cached.value, nil
	}
	if src == nil {
		return 0, fmt.Errorf("coingecko volume client unavailable")
	}
	vol, err := src.FetchCoinVolume24hUSD(ctx, cgID)
	if err != nil {
		if ok && cached.value > 0 {
			return cached.value, nil
		}
		return 0, err
	}
	s.mu.Lock()
	s.volCache[cgID] = cachedScalar{value: vol, fetchedAt: now}
	s.mu.Unlock()
	return vol, nil
}

func estimate24hDollarVolume(candles []models.Candle) float64 {
	n := len(candles)
	if n == 0 {
		return 0
	}
	cutoff := candles[n-1].OpenTime.Add(-24 * time.Hour)
	sum := 0.0
	for i := n - 1; i >= 0; i-- {
		if candles[i].OpenTime.Before(cutoff) {
			break
		}
		if candles[i].Volume > 0 && candles[i].Close > 0 {
			sum += candles[i].Volume * candles[i].Close
		}
	}
	return sum
}

type httpCoinVolumeClient struct {
	http *http.Client
}

func (c *httpCoinVolumeClient) FetchCoinVolume24hUSD(ctx context.Context, coinGeckoID string) (float64, error) {
	u := market.DefaultMetricsBaseURL + "/coins/markets?vs_currency=usd&ids=" + url.QueryEscape(coinGeckoID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Tradebot/1.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("coingecko markets status %s", resp.Status)
	}
	var items []struct {
		TotalVolume *float64 `json:"total_volume"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return 0, err
	}
	if len(items) == 0 || items[0].TotalVolume == nil || *items[0].TotalVolume <= 0 {
		return 0, fmt.Errorf("missing total_volume for %s", coinGeckoID)
	}
	return *items[0].TotalVolume, nil
}

func higherTimeframeFor(tf string) (string, bool) {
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
