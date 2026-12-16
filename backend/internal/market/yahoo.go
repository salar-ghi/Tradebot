package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"tradebot/internal/models"
)

type YahooClient struct {
	http *http.Client
}

func NewYahooClient() *YahooClient {
	return &YahooClient{http: &http.Client{Timeout: 45 * time.Second}}
}

func (c *YahooClient) FetchHistory(ctx context.Context, symbol, timeframe string) ([]models.Candle, error) {
	interval, rangeParam, aggregate := yahooParams(timeframe)
	candles, err := c.fetchRange(ctx, symbol, timeframe, interval, rangeParam, aggregate)
	if err != nil {
		return nil, err
	}
	return ApplyCandleCap(timeframe, candles), nil
}

// FetchLatest fetches only a compact trailing window from Yahoo Finance for live polling.
func (c *YahooClient) FetchLatest(ctx context.Context, symbol, timeframe string) ([]models.Candle, error) {
	interval, rangeParam, aggregate := yahooLiveParams(timeframe)
	return c.fetchRange(ctx, symbol, timeframe, interval, rangeParam, aggregate)
}

func (c *YahooClient) fetchRange(ctx context.Context, symbol, timeframe, interval, rangeParam string, aggregate bool) ([]models.Candle, error) {
	u := "https://query1.finance.yahoo.com/v8/finance/chart/" + url.PathEscape(symbol) +
		"?interval=" + url.QueryEscape(interval) + "&range=" + url.QueryEscape(rangeParam) + "&includePrePost=false"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")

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
		return nil, fmt.Errorf("yahoo %s: %s", resp.Status, truncate(body))
	}

	var parsed yahooChart
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Chart.Result) == 0 {
		if parsed.Chart.Error != nil && parsed.Chart.Error.Description != "" {
			return nil, fmt.Errorf("%s", parsed.Chart.Error.Description)
		}
		return nil, fmt.Errorf("yahoo returned no data for %s", symbol)
	}

	result := parsed.Chart.Result[0]
	if len(result.Indicators.Quote) == 0 {
		return nil, fmt.Errorf("yahoo returned no quotes for %s", symbol)
	}
	quote := result.Indicators.Quote[0]
	candles := make([]models.Candle, 0, len(result.Timestamp))
	for i, ts := range result.Timestamp {
		if i >= len(quote.Open) || quote.Open[i] == nil || quote.High[i] == nil || quote.Low[i] == nil || quote.Close[i] == nil {
			continue
		}
		vol := 0.0
		if i < len(quote.Volume) && quote.Volume[i] != nil {
			vol = *quote.Volume[i]
		}
		candles = append(candles, models.Candle{
			Timeframe: timeframe,
			OpenTime:  time.Unix(ts, 0).UTC(),
			Open:      *quote.Open[i],
			High:      *quote.High[i],
			Low:       *quote.Low[i],
			Close:     *quote.Close[i],
			Volume:    vol,
		})
	}
	if aggregate {
		candles = aggregate4h(candles)
	}
	return candles, nil
}

func yahooLiveParams(timeframe string) (interval, rangeParam string, aggregate4h bool) {
	switch timeframe {
	case "1m":
		return "1m", "1d", false
	case "5m":
		return "5m", "1d", false
	case "15m":
		return "15m", "5d", false
	case "30m":
		return "30m", "5d", false
	case "1h":
		return "1h", "5d", false
	case "4h":
		return "1h", "5d", true
	case "1w":
		return "1wk", "3mo", false
	case "1mo":
		return "1mo", "6mo", false
	default:
		return "1d", "5d", false
	}
}

func yahooParams(timeframe string) (interval, rangeParam string, aggregate4h bool) {
	switch timeframe {
	case "1m":
		return "1m", "7d", false
	case "5m":
		return "5m", "60d", false
	case "15m":
		return "15m", "60d", false
	case "30m":
		return "30m", "60d", false
	case "1h":
		return "1h", "2y", false
	case "4h":
		return "1h", "2y", true
	case "1w":
		return "1wk", "max", false
	case "1mo":
		return "1mo", "max", false
	default:
		return "1d", "max", false
	}
}

func aggregate4h(in []models.Candle) []models.Candle {
	if len(in) == 0 {
		return in
	}
	const bucket = int64(4 * 3600)
	out := make([]models.Candle, 0, len(in)/4+1)
	var cur *models.Candle
	var curKey int64
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
		}
	}
	for _, c := range in {
		key := c.OpenTime.Unix() / bucket * bucket
		if cur == nil || key != curKey {
			flush()
			next := c
			next.Timeframe = "4h"
			next.OpenTime = time.Unix(key, 0).UTC()
			cur = &next
			curKey = key
			continue
		}
		if c.High > cur.High {
			cur.High = c.High
		}
		if c.Low < cur.Low {
			cur.Low = c.Low
		}
		cur.Close = c.Close
		cur.Volume += c.Volume
	}
	flush()
	return out
}

func truncate(b []byte) string {
	if len(b) > 180 {
		return string(b[:180])
	}
	return string(b)
}

type yahooChart struct {
	Chart struct {
		Result []struct {
			Timestamp  []int64 `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Open   []*float64 `json:"open"`
					High   []*float64 `json:"high"`
					Low    []*float64 `json:"low"`
					Close  []*float64 `json:"close"`
					Volume []*float64 `json:"volume"`
				} `json:"quote"`
			} `json:"indicators"`
		} `json:"result"`
		Error *struct {
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}
