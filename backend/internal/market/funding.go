package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultFuturesBaseURL = "https://fapi.binance.com"
	DefaultFundingTTL     = 5 * time.Minute
)

// FundingClient fetches Binance Futures perpetual funding rates (/fapi/v1/premiumIndex)
// and open interest (/fapi/v1/openInterest) with a short in-memory cache.
type FundingClient struct {
	baseURL    string
	httpClient *http.Client
	ttl        time.Duration

	mu      sync.RWMutex
	cache   map[string]cachedFunding
	oiCache map[string]cachedFunding
}

type cachedFunding struct {
	rate      float64
	fetchedAt time.Time
}

func NewFundingClient() *FundingClient {
	return NewFundingClientWithBaseURL(DefaultFuturesBaseURL, nil)
}

func NewFundingClientWithBaseURL(baseURL string, httpClient *http.Client) *FundingClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultFuturesBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Second}
	}
	return &FundingClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
		ttl:        DefaultFundingTTL,
		cache:      make(map[string]cachedFunding),
		oiCache:    make(map[string]cachedFunding),
	}
}

// FetchFundingRate queries /fapi/v1/premiumIndex?symbol=<PAIR> and returns lastFundingRate.
func (c *FundingClient) FetchFundingRate(ctx context.Context, exchangePair string) (float64, error) {
	sym := strings.ToUpper(strings.TrimSpace(exchangePair))
	if sym == "" {
		return 0, fmt.Errorf("exchangePair is required")
	}

	now := time.Now().UTC()
	c.mu.RLock()
	cached, ok := c.cache[sym]
	c.mu.RUnlock()
	if ok && now.Sub(cached.fetchedAt) < c.ttl {
		return cached.rate, nil
	}

	u, err := url.Parse(c.baseURL + "/fapi/v1/premiumIndex")
	if err != nil {
		return 0, err
	}
	q := u.Query()
	q.Set("symbol", sym)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Tradebot/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ok {
			return cached.rate, nil
		}
		return 0, fmt.Errorf("binance futures funding request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		if ok {
			return cached.rate, nil
		}
		return 0, fmt.Errorf("binance futures funding read: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if ok {
			return cached.rate, nil
		}
		return 0, fmt.Errorf("binance futures HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Symbol          string `json:"symbol"`
		LastFundingRate string `json:"lastFundingRate"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, fmt.Errorf("decode funding payload: %w", err)
	}
	rate, err := strconv.ParseFloat(strings.TrimSpace(payload.LastFundingRate), 64)
	if err != nil {
		return 0, fmt.Errorf("invalid lastFundingRate %q: %w", payload.LastFundingRate, err)
	}

	c.mu.Lock()
	c.cache[sym] = cachedFunding{rate: rate, fetchedAt: now}
	c.mu.Unlock()
	return rate, nil
}

// FetchOpenInterest queries /fapi/v1/openInterest?symbol=<PAIR> and returns openInterest, cached for 5m.
func (c *FundingClient) FetchOpenInterest(ctx context.Context, exchangePair string) (float64, error) {
	sym := strings.ToUpper(strings.TrimSpace(exchangePair))
	if sym == "" {
		return 0, fmt.Errorf("exchangePair is required")
	}

	now := time.Now().UTC()
	c.mu.RLock()
	cached, ok := c.oiCache[sym]
	c.mu.RUnlock()
	if ok && now.Sub(cached.fetchedAt) < c.ttl {
		return cached.rate, nil
	}

	u, err := url.Parse(c.baseURL + "/fapi/v1/openInterest")
	if err != nil {
		return 0, err
	}
	q := u.Query()
	q.Set("symbol", sym)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Tradebot/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ok {
			return cached.rate, nil
		}
		return 0, fmt.Errorf("binance futures openInterest request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		if ok {
			return cached.rate, nil
		}
		return 0, fmt.Errorf("binance futures openInterest read: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if ok {
			return cached.rate, nil
		}
		return 0, fmt.Errorf("binance futures openInterest HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Symbol       string `json:"symbol"`
		OpenInterest string `json:"openInterest"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, fmt.Errorf("decode openInterest payload: %w", err)
	}
	oi, err := strconv.ParseFloat(strings.TrimSpace(payload.OpenInterest), 64)
	if err != nil {
		return 0, fmt.Errorf("invalid openInterest %q: %w", payload.OpenInterest, err)
	}

	c.mu.Lock()
	if c.oiCache == nil {
		c.oiCache = make(map[string]cachedFunding)
	}
	c.oiCache[sym] = cachedFunding{rate: oi, fetchedAt: now}
	c.mu.Unlock()
	return oi, nil
}
