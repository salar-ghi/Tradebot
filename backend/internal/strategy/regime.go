package strategy

import (
	"math"

	"tradebot/internal/models"
)

type Regime string

const (
	RegimeTrendingUp     Regime = "TRENDING_UP"
	RegimeTrendingDown   Regime = "TRENDING_DOWN"
	RegimeRanging        Regime = "RANGING"
	RegimeHighVolatility Regime = "HIGH_VOLATILITY"
)

type RegimeResult struct {
	Regime        Regime  `json:"regime"`
	ADX           float64 `json:"adx"`
	PlusDI        float64 `json:"plusDi"`
	MinusDI       float64 `json:"minusDi"`
	EMA50         float64 `json:"ema50"`
	EMA200        float64 `json:"ema200"`
	EMA50Slope    float64 `json:"ema50Slope"`
	ATR           float64 `json:"atr"`
	ATRPercentile float64 `json:"atrPercentile"`
}

// ClassifyRegime classifies the latest candle window into TRENDING_UP, TRENDING_DOWN,
// RANGING, or HIGH_VOLATILITY using ADX(14), EMA(50/200) slope, and ATR(14) percentile.
func ClassifyRegime(candles []models.Candle) RegimeResult {
	res := RegimeResult{Regime: RegimeRanging}
	n := len(candles)
	if n < 20 {
		return res
	}

	atrSeries := ATRSeries(candles, 14)
	latestATR := atrSeries[n-1]
	if !math.IsNaN(latestATR) {
		res.ATR = latestATR
		res.ATRPercentile = trailingPercentile(atrSeries, 100)
	}

	adx, plusDI, minusDI, adxOK := LatestADX(candles, 14)
	if adxOK {
		res.ADX = adx
		res.PlusDI = plusDI
		res.MinusDI = minusDI
	}

	ema50 := EMACloses(candles, 50)
	ema200 := EMACloses(candles, 200)
	lastClose := candles[n-1].Close

	if !math.IsNaN(ema50[n-1]) && ema50[n-1] != 0 {
		res.EMA50 = ema50[n-1]
		lookIdx := n - 6
		if lookIdx < 0 {
			lookIdx = 0
		}
		if !math.IsNaN(ema50[lookIdx]) && ema50[lookIdx] != 0 {
			res.EMA50Slope = (ema50[n-1] - ema50[lookIdx]) / ema50[lookIdx]
		}
	} else {
		// Short-window fallback using EMA(20) so 20-49 bar datasets still have slope context.
		ema20 := EMACloses(candles, 20)
		if !math.IsNaN(ema20[n-1]) && ema20[n-1] != 0 {
			res.EMA50 = ema20[n-1]
			lookIdx := n - 6
			if lookIdx < 0 {
				lookIdx = 0
			}
			if !math.IsNaN(ema20[lookIdx]) && ema20[lookIdx] != 0 {
				res.EMA50Slope = (ema20[n-1] - ema20[lookIdx]) / ema20[lookIdx]
			}
		}
	}

	if !math.IsNaN(ema200[n-1]) {
		res.EMA200 = ema200[n-1]
	}

	lastRange := candles[n-1].High - candles[n-1].Low
	if res.ATRPercentile >= 90 && (!adxOK || adx < 25 || math.Abs(plusDI-minusDI) < 10 || (res.ATR > 0 && lastRange > 2.2*res.ATR)) {
		res.Regime = RegimeHighVolatility
		return res
	}

	hasEMA200 := res.EMA200 > 0
	if adxOK && adx >= 20 {
		upAligned := res.EMA50 > 0 && lastClose > res.EMA50 && res.EMA50Slope > 0 && plusDI > minusDI
		if upAligned && (!hasEMA200 || res.EMA50 >= res.EMA200 || adx >= 25) {
			res.Regime = RegimeTrendingUp
			return res
		}
		downAligned := res.EMA50 > 0 && lastClose < res.EMA50 && res.EMA50Slope < 0 && minusDI > plusDI
		if downAligned && (!hasEMA200 || res.EMA50 <= res.EMA200 || adx >= 25) {
			res.Regime = RegimeTrendingDown
			return res
		}
	}

	res.Regime = RegimeRanging
	return res
}

func trailingPercentile(series []float64, window int) float64 {
	n := len(series)
	if n == 0 || math.IsNaN(series[n-1]) {
		return 0
	}
	curr := series[n-1]
	start := n - window
	if start < 0 {
		start = 0
	}
	total := 0
	le := 0
	for i := start; i < n; i++ {
		if math.IsNaN(series[i]) {
			continue
		}
		total++
		if series[i] <= curr {
			le++
		}
	}
	if total == 0 {
		return 0
	}
	return 100.0 * float64(le) / float64(total)
}
