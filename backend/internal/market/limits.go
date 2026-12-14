package market

import "tradebot/internal/models"

// MaxCandles is how many of the most recent candles we persist.
// Zero means the full history, with no cap.
func MaxCandles(timeframe string) int {
	switch timeframe {
	case "1d", "1w", "1mo":
		return 0
	case "1h", "4h":
		return 20000
	default:
		return 10000
	}
}

func ApplyCandleCap(timeframe string, candles []models.Candle) []models.Candle {
	max := MaxCandles(timeframe)
	if max <= 0 || len(candles) <= max {
		return candles
	}
	return candles[len(candles)-max:]
}
