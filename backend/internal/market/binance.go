package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"tradebot/internal/models"
)

var SupportedTimeframes = []string{"1m", "5m", "15m", "30m", "1h", "4h", "1d", "1w", "1mo"}

type Client struct {
	http *http.Client
	base string
}

func NewClient() *Client {
	return &Client{
		http: &http.Client{Timeout: 30 * time.Second},
		// data-api.binance.vision is the public market-data mirror and is more
		// reachable than api.binance.com on restricted networks.
		base: "https://data-api.binance.vision",
	}
}

func IsSupportedTimeframe(tf string) bool {
	for _, t := range SupportedTimeframes {
		if t == tf {
			return true
		}
	}
	return false
}

func (c *Client) ValidatePair(ctx context.Context, pair string) (bool, error) {
	u := c.base + "/api/v3/exchangeInfo?symbol=" + url.QueryEscape(pair)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
			return false, nil
		}
		return false, fmt.Errorf("binance exchangeInfo %s: %s", resp.Status, string(body))
	}
	var info struct {
		Symbols []struct {
			Symbol string `json:"symbol"`
			Status string `json:"status"`
		} `json:"symbols"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return false, err
	}
	for _, s := range info.Symbols {
		if s.Symbol == pair && s.Status == "TRADING" {
			return true, nil
		}
	}
	return false, nil
}

func binanceInterval(timeframe string) string {
	if timeframe == "1mo" {
		return "1M"
	}
	return timeframe
}

func (c *Client) FetchHistory(ctx context.Context, pair, timeframe string) ([]models.Candle, error) {
	if !IsSupportedTimeframe(timeframe) {
		return nil, fmt.Errorf("بازه زمانی پشتیبانی نمی‌شود: %s", timeframe)
	}
	const pageSize = 1000
	capN := MaxCandles(timeframe)
	maxPages := 250
	if capN > 0 {
		maxPages = (capN / pageSize) + 1
	}

	interval := binanceInterval(timeframe)
	all := make([]models.Candle, 0, pageSize)
	endTime := time.Now().UTC().UnixMilli()

	for page := 0; page < maxPages; page++ {
		batch, err := c.fetchKlinesPage(ctx, pair, interval, endTime, pageSize)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		for i := range batch {
			batch[i].Timeframe = timeframe
		}
		all = append(batch, all...)
		endTime = batch[0].OpenTime.UTC().UnixMilli() - 1
		if len(batch) < pageSize {
			break
		}
		if capN > 0 && len(all) >= capN {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}

	seen := make(map[int64]struct{}, len(all))
	unique := make([]models.Candle, 0, len(all))
	for _, cndl := range all {
		key := cndl.OpenTime.UnixMilli()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, cndl)
	}
	return ApplyCandleCap(timeframe, unique), nil
}

func (c *Client) fetchKlinesPage(ctx context.Context, pair, interval string, endTime int64, limit int) ([]models.Candle, error) {
	q := url.Values{}
	q.Set("symbol", pair)
	q.Set("interval", interval)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("endTime", strconv.FormatInt(endTime, 10))

	u := c.base + "/api/v3/klines?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("binance klines %s: %s", resp.Status, string(body))
	}

	var raw [][]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	out := make([]models.Candle, 0, len(raw))
	for _, row := range raw {
		if len(row) < 6 {
			continue
		}
		openMs, err := asInt64(row[0])
		if err != nil {
			continue
		}
		o, _ := asFloat(row[1])
		h, _ := asFloat(row[2])
		l, _ := asFloat(row[3])
		cl, _ := asFloat(row[4])
		v, _ := asFloat(row[5])
		out = append(out, models.Candle{
			Timeframe: interval,
			OpenTime:  time.UnixMilli(openMs).UTC(),
			Open:      o,
			High:      h,
			Low:       l,
			Close:     cl,
			Volume:    v,
		})
	}
	return out, nil
}

func asInt64(v any) (int64, error) {
	switch t := v.(type) {
	case float64:
		return int64(t), nil
	case json.Number:
		return t.Int64()
	case string:
		return strconv.ParseInt(t, 10, 64)
	default:
		return 0, fmt.Errorf("unsupported int type %T", v)
	}
}

func asFloat(v any) (float64, error) {
	switch t := v.(type) {
	case float64:
		return t, nil
	case json.Number:
		return t.Float64()
	case string:
		return strconv.ParseFloat(t, 64)
	default:
		return 0, fmt.Errorf("unsupported float type %T", v)
	}
}
