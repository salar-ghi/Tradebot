package strategy

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"tradebot/internal/models"
)

type FundamentalFilter interface {
	AllowTrade(ctx context.Context, symbol models.Symbol, now time.Time) (allowed bool, reason string)
}

type DirectionalFundamentalFilter interface {
	FundamentalFilter
	AllowSignal(ctx context.Context, symbol models.Symbol, direction TradeDirection, now time.Time) (allowed bool, reason string)
}

type EconomicEvent struct {
	Title     string    `json:"title"`
	Currency  string    `json:"currency"` // e.g. "USD", "EUR"
	Impact    string    `json:"impact"`   // "HIGH", "MEDIUM", "LOW"
	EventTime time.Time `json:"eventTime"`
}

// MacroFundamentalFilter enforces non-emotional macro guardrails:
// - Forex/Gold: economic calendar blackout (30 min before to 15 min after high-impact USD/EUR/CPI/NFP/FOMC releases).
// - Crypto: BTC trend alignment (from cached BTCUSDT candles up to `now`) and optional funding-rate cap.
type MacroFundamentalFilter struct {
	Events         []EconomicEvent
	BTCCandles     []models.Candle
	MaxFundingRate float64            // e.g. 0.001 (0.10%) if > 0
	FundingRates   map[string]float64 // keyed by uppercase ExchangePair
}

func NewMacroFundamentalFilter(events []EconomicEvent, btcCandles []models.Candle) *MacroFundamentalFilter {
	sortedBTC := make([]models.Candle, len(btcCandles))
	copy(sortedBTC, btcCandles)
	sort.Slice(sortedBTC, func(i, j int) bool {
		return sortedBTC[i].OpenTime.Before(sortedBTC[j].OpenTime)
	})
	return &MacroFundamentalFilter{
		Events:       events,
		BTCCandles:   sortedBTC,
		FundingRates: map[string]float64{},
	}
}

func LoadEventsFromJSON(data []byte) ([]EconomicEvent, error) {
	var events []EconomicEvent
	if err := json.Unmarshal(data, &events); err != nil {
		return nil, err
	}
	return events, nil
}

func LoadEventsFromFile(path string) ([]EconomicEvent, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return LoadEventsFromJSON(b)
}

func (f *MacroFundamentalFilter) AllowTrade(ctx context.Context, symbol models.Symbol, now time.Time) (bool, string) {
	return f.AllowSignal(ctx, symbol, "", now)
}

func (f *MacroFundamentalFilter) AllowSignal(_ context.Context, symbol models.Symbol, direction TradeDirection, now time.Time) (bool, string) {
	nowUTC := now.UTC()

	if symbol.AssetClass == models.AssetForex {
		for _, ev := range f.Events {
			if IsHighImpactBlackout(ev, nowUTC) {
				return false, fmt.Sprintf("economic blackout (%s %s at %s)", ev.Currency, ev.Title, ev.EventTime.UTC().Format(time.RFC3339))
			}
		}
		return true, "ok"
	}

	if symbol.AssetClass == models.AssetCrypto {
		pair := strings.ToUpper(symbol.ExchangePair)
		if f.MaxFundingRate > 0 {
			if rate, ok := f.FundingRates[pair]; ok {
				if direction == DirectionLong && rate > f.MaxFundingRate {
					return false, fmt.Sprintf("funding rate %.4f%% exceeds long threshold %.4f%%", rate*100, f.MaxFundingRate*100)
				}
				if direction == DirectionShort && rate < -f.MaxFundingRate {
					return false, fmt.Sprintf("funding rate %.4f%% exceeds short threshold -%.4f%%", rate*100, f.MaxFundingRate*100)
				}
				if direction == "" && math.Abs(rate) > f.MaxFundingRate {
					return false, fmt.Sprintf("extreme funding rate %.4f%%", rate*100)
				}
			}
		}

		// Altcoin long protection when BTC is in a strong TRENDING_DOWN regime (strictly using candles <= now).
		if pair != "BTCUSDT" && len(f.BTCCandles) > 0 && (direction == DirectionLong || direction == "") {
			btcWindow := sliceUpTo(f.BTCCandles, nowUTC, 250)
			if len(btcWindow) >= 20 {
				btcRegime := ClassifyRegime(btcWindow)
				if btcRegime.Regime == RegimeTrendingDown && btcRegime.ADX >= 25 && direction == DirectionLong {
					return false, fmt.Sprintf("blocked altcoin long: BTCUSDT in strong TRENDING_DOWN (ADX=%.1f)", btcRegime.ADX)
				}
			}
		}
	}

	return true, "ok"
}

// IsHighImpactBlackout blocks entries from 30 minutes before to 15 minutes after
// high-impact USD/EUR/CPI/NFP/FOMC releases.
func IsHighImpactBlackout(ev EconomicEvent, now time.Time) bool {
	if !isTrackedHighImpact(ev) {
		return false
	}
	evUTC := ev.EventTime.UTC()
	start := evUTC.Add(-30 * time.Minute)
	end := evUTC.Add(15 * time.Minute)
	return !now.Before(start) && !now.After(end)
}

func isTrackedHighImpact(ev EconomicEvent) bool {
	if !strings.EqualFold(strings.TrimSpace(ev.Impact), "HIGH") {
		return false
	}
	ccy := strings.ToUpper(strings.TrimSpace(ev.Currency))
	if ccy == "USD" || ccy == "EUR" {
		return true
	}
	title := strings.ToUpper(ev.Title)
	for _, kw := range []string{"CPI", "NFP", "FOMC", "NON-FARM", "PAYROLL", "FED", "ECB"} {
		if strings.Contains(title, kw) {
			return true
		}
	}
	return false
}

func sliceUpTo(sorted []models.Candle, cutoff time.Time, maxBars int) []models.Candle {
	idx := sort.Search(len(sorted), func(i int) bool {
		return sorted[i].OpenTime.After(cutoff)
	})
	if idx == 0 {
		return nil
	}
	start := 0
	if maxBars > 0 && idx > maxBars {
		start = idx - maxBars
	}
	return sorted[start:idx]
}
