package engine

import (
	"math"
	"strings"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/strategy"
)

// BuildPredictionFeatures constructs a flat, ML-ready snapshot of market conditions at decision time.
func BuildPredictionFeatures(
	snap *data.DataSnapshot,
	window []models.Candle,
	closedHTF []models.Candle,
	pa priceaction.Analysis,
	regRes strategy.RegimeResult,
	fundingRate *float64,
	decisionTime time.Time,
) models.PredictionFeatures {
	ts := decisionTime.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	var rsi14 float64
	if v, ok := strategy.LatestRSI(window, 14); ok {
		rsi14 = roundFeat4(v)
	}

	var volZPtr *float64
	if v, ok := strategy.LatestVolumeZScore(window, 20); ok {
		z := roundFeat4(v)
		volZPtr = &z
	}

	htfBias := string(priceaction.DirectionNeutral)
	if len(closedHTF) >= 10 {
		htfTF := ""
		if snap != nil {
			htfTF = snap.HTFTimeframe
		}
		htf := strategy.EvaluateHTF(closedHTF, htfTF)
		if htf.Bias != "" {
			htfBias = string(htf.Bias)
		}
	} else if pa.Bias != "" {
		htfBias = string(pa.Bias)
	}

	dxyTrend := string(priceaction.DirectionNeutral)
	var btcCorrPtr *float64
	if snap != nil {
		dxyTrend = computeEMATrendLabel(snap.DXYCandles)
		if strings.EqualFold(snap.Symbol.ExchangePair, "BTCUSDT") {
			one := 1.0
			btcCorrPtr = &one
		} else if len(window) >= 21 && len(snap.BTCCandles) >= 21 {
			rA, rB := strategy.AlignedReturnPairs(window, snap.BTCCandles)
			if len(rA) >= 20 {
				m := len(rA)
				if c, ok := strategy.PearsonCorrelation(rA[m-20:m], rB[m-20:m]); ok {
					cr := roundFeat4(c)
					btcCorrPtr = &cr
				}
			}
		}
	}

	var fundingPtr *float64
	if fundingRate != nil && !math.IsNaN(*fundingRate) && !math.IsInf(*fundingRate, 0) {
		f := *fundingRate
		fundingPtr = &f
	}

	return models.PredictionFeatures{
		Regime:       string(regRes.Regime),
		ADX14:        roundFeat4(regRes.ADX),
		ATRPct:       roundFeat4(regRes.ATRPercentile),
		RSI14:        rsi14,
		VolumeZScore: volZPtr,
		HTFBias:      htfBias,
		DXYTrend:     dxyTrend,
		BTCCorr:      btcCorrPtr,
		FundingRate:  fundingPtr,
		UTCHour:      ts.Hour(),
		DayOfWeek:    int(ts.Weekday()),
		Session:      db.SessionFromUTCTime(ts),
	}
}

func computeEMATrendLabel(candles []models.Candle) string {
	n := len(candles)
	if n < 20 {
		return string(priceaction.DirectionNeutral)
	}
	lastClose := candles[n-1].Close
	ema20 := strategy.EMACloses(candles, 20)
	e20 := ema20[n-1]
	if n >= 50 {
		ema50 := strategy.EMACloses(candles, 50)
		e50 := ema50[n-1]
		if !math.IsNaN(e20) && !math.IsNaN(e50) {
			if e20 > e50 && lastClose > e20 {
				return string(priceaction.DirectionBullish)
			}
			if e20 < e50 && lastClose < e20 {
				return string(priceaction.DirectionBearish)
			}
		}
		return string(priceaction.DirectionNeutral)
	}
	// Short-window fallback (20..49 bars): compare EMA10 vs EMA20.
	ema10 := strategy.EMACloses(candles, 10)
	e10 := ema10[n-1]
	if !math.IsNaN(e10) && !math.IsNaN(e20) {
		if e10 > e20 && lastClose > e10 {
			return string(priceaction.DirectionBullish)
		}
		if e10 < e20 && lastClose < e10 {
			return string(priceaction.DirectionBearish)
		}
	}
	return string(priceaction.DirectionNeutral)
}

func roundFeat4(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}
