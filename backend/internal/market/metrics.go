package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"tradebot/internal/models"
)

const (
	DefaultMetricsBaseURL = "https://api.coingecko.com/api/v3"
	DefaultMetricsTTL     = 15 * time.Minute
)

// CoinMetrics aliases models.CoinMetrics for market-cap and all-time high/low metrics.
type CoinMetrics = models.CoinMetrics

// CoinMetricsCache persists CoinMetrics across server restarts so CoinGecko rate limits are respected.
type CoinMetricsCache interface {
	GetCoinMetrics(ctx context.Context, exchangePair string) (*CoinMetrics, error)
	UpsertCoinMetrics(ctx context.Context, m CoinMetrics) error
}

// MetricsClient fetches crypto market cap and ATH/ATL data from CoinGecko with a 15-minute cache.
type MetricsClient struct {
	baseURL    string
	httpClient *http.Client
	ttl        time.Duration
	store      CoinMetricsCache

	mu    sync.RWMutex
	cache map[string]CoinMetrics
}

func NewMetricsClient(store CoinMetricsCache) *MetricsClient {
	return NewMetricsClientWithBaseURL(DefaultMetricsBaseURL, store, nil)
}

func NewMetricsClientWithBaseURL(baseURL string, store CoinMetricsCache, httpClient *http.Client) *MetricsClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultMetricsBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 12 * time.Second}
	}
	return &MetricsClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
		ttl:        DefaultMetricsTTL,
		store:      store,
		cache:      make(map[string]CoinMetrics),
	}
}

var coingeckoIDByPair = map[string]string{
	"BTCUSDT":   "bitcoin",
	"BTCUSDC":   "bitcoin",
	"ETHUSDT":   "ethereum",
	"ETHUSDC":   "ethereum",
	"SOLUSDT":   "solana",
	"SOLUSDC":   "solana",
	"XRPUSDT":   "ripple",
	"DOGEUSDT":  "dogecoin",
	"ADAUSDT":   "cardano",
	"BNBUSDT":   "binancecoin",
	"AVAXUSDT":  "avalanche-2",
	"LINKUSDT":  "chainlink",
	"LTCUSDT":   "litecoin",
	"TRXUSDT":   "tron",
	"TONUSDT":   "the-open-network",
	"SUIUSDT":   "sui",
	"DOTUSDT":   "polkadot",
	"NEARUSDT":  "near",
	"ARBUSDT":   "arbitrum",
	"OPUSDT":    "optimism",
	"APTUSDT":   "aptos",
	"PEPEUSDT":  "pepe",
	"SHIBUSDT":  "shiba-inu",
	"UNIUSDT":   "uniswap",
	"ATOMUSDT":  "cosmos",
	"POLUSDT":   "polygon-ecosystem-token",
	"MATICUSDT": "matic-network",
	"FILUSDT":   "filecoin",
	"BCHUSDT":   "bitcoin-cash",
	"XLMUSDT":   "stellar",
}

func CoinGeckoIDForPair(exchangePair string) (id string, baseSymbol string) {
	upper := strings.ToUpper(strings.TrimSpace(exchangePair))
	if mapped, ok := coingeckoIDByPair[upper]; ok {
		base := trimQuoteSuffix(upper)
		return mapped, strings.ToLower(base)
	}
	return "", strings.ToLower(trimQuoteSuffix(upper))
}

func trimQuoteSuffix(pair string) string {
	for _, suffix := range []string{"USDT", "USDC", "BUSD", "FDUSD", "USD"} {
		if strings.HasSuffix(pair, suffix) && len(pair) > len(suffix) {
			return strings.TrimSuffix(pair, suffix)
		}
	}
	return pair
}

type coinGeckoMarketItem struct {
	ID                  string     `json:"id"`
	Symbol              string     `json:"symbol"`
	CurrentPrice        *float64   `json:"current_price"`
	MarketCap           *float64   `json:"market_cap"`
	MarketCapRank       *int       `json:"market_cap_rank"`
	CirculatingSupply   *float64   `json:"circulating_supply"`
	ATH                 *float64   `json:"ath"`
	ATHChangePercentage *float64   `json:"ath_change_percentage"`
	ATHDate             *time.Time `json:"ath_date"`
	ATL                 *float64   `json:"atl"`
	ATLChangePercentage *float64   `json:"atl_change_percentage"`
	ATLDate             *time.Time `json:"atl_date"`
}

// GetCryptoMetrics returns CoinGecko metrics for a crypto exchange pair (e.g. SOLUSDT).
// Results are cached in memory and optionally in SQL Server for 15 minutes.
func (m *MetricsClient) GetCryptoMetrics(ctx context.Context, exchangePair string) (metrics *CoinMetrics, fromCache bool, err error) {
	key := strings.ToUpper(strings.TrimSpace(exchangePair))
	if key == "" {
		return nil, false, fmt.Errorf("exchangePair is required")
	}

	now := time.Now().UTC()

	// 1. In-memory cache check
	m.mu.RLock()
	cached, ok := m.cache[key]
	m.mu.RUnlock()
	if ok && now.Sub(cached.FetchedAt) < m.ttl {
		cp := cached
		return &cp, true, nil
	}

	// 2. Persistent SQL Server cache check
	var staleFallback *CoinMetrics
	if m.store != nil {
		if dbCached, dbErr := m.store.GetCoinMetrics(ctx, key); dbErr == nil && dbCached != nil {
			if now.Sub(dbCached.FetchedAt) < m.ttl {
				m.mu.Lock()
				m.cache[key] = *dbCached
				m.mu.Unlock()
				cp := *dbCached
				return &cp, true, nil
			}
			cp := *dbCached
			staleFallback = &cp
		}
	}
	if ok && staleFallback == nil {
		cp := cached
		staleFallback = &cp
	}

	// 3. Query CoinGecko public API
	fresh, fetchErr := m.fetchFromCoinGecko(ctx, key)
	if fetchErr != nil {
		if staleFallback != nil {
			return staleFallback, true, nil
		}
		return nil, false, fetchErr
	}

	m.mu.Lock()
	m.cache[key] = *fresh
	m.mu.Unlock()

	if m.store != nil {
		_ = m.store.UpsertCoinMetrics(ctx, *fresh)
	}

	cp := *fresh
	return &cp, false, nil
}

func (m *MetricsClient) fetchFromCoinGecko(ctx context.Context, exchangePair string) (*CoinMetrics, error) {
	coinID, baseSym := CoinGeckoIDForPair(exchangePair)
	if coinID == "" && baseSym == "" {
		return nil, fmt.Errorf("no CoinGecko identifier for %s", exchangePair)
	}

	u, err := url.Parse(m.baseURL + "/coins/markets")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("vs_currency", "usd")
	if coinID != "" {
		q.Set("ids", coinID)
	} else {
		q.Set("symbols", baseSym)
		q.Set("order", "market_cap_desc")
		q.Set("per_page", "10")
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Tradebot/1.0")

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("coingecko request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("coingecko read: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("coingecko HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var items []coinGeckoMarketItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("coingecko decode: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("coingecko returned no market data for %s", exchangePair)
	}

	picked := pickBestCoinGeckoItem(items, coinID, baseSym)
	now := time.Now().UTC()

	return &CoinMetrics{
		ExchangePair:      exchangePair,
		CoinGeckoID:       picked.ID,
		Currency:          "usd",
		CurrentPrice:      picked.CurrentPrice,
		MarketCap:         picked.MarketCap,
		MarketCapRank:     picked.MarketCapRank,
		CirculatingSupply: picked.CirculatingSupply,
		ATH:               picked.ATH,
		ATHChangePct:      picked.ATHChangePercentage,
		ATHDate:           picked.ATHDate,
		ATL:               picked.ATL,
		ATLChangePct:      picked.ATLChangePercentage,
		ATLDate:           picked.ATLDate,
		FetchedAt:         now,
	}, nil
}

func pickBestCoinGeckoItem(items []coinGeckoMarketItem, expectedID, baseSym string) coinGeckoMarketItem {
	if expectedID != "" {
		for _, it := range items {
			if strings.EqualFold(it.ID, expectedID) {
				return it
			}
		}
	}
	var symMatches []coinGeckoMarketItem
	for _, it := range items {
		if strings.EqualFold(it.Symbol, baseSym) {
			symMatches = append(symMatches, it)
		}
	}
	if len(symMatches) > 0 {
		sort.SliceStable(symMatches, func(i, j int) bool {
			mi := 0.0
			mj := 0.0
			if symMatches[i].MarketCap != nil {
				mi = *symMatches[i].MarketCap
			}
			if symMatches[j].MarketCap != nil {
				mj = *symMatches[j].MarketCap
			}
			return mi > mj
		})
		return symMatches[0]
	}
	return items[0]
}
