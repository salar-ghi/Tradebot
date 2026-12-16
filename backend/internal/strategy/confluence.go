package strategy

import (
	"fmt"
	"math"
	"time"

	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

const (
	MinTradeConfidence     = 65.0
	ElevatedLongFunding    = 0.0005 // +0.05% per 8h -> penalize LONG confidence
	MaxCrowdedLongFunding  = 0.0010 // +0.10% per 8h -> block crowded LONG entries
	MaxCrowdedShortFunding = -0.0010
)

type ConfidenceBreakdown struct {
	Total            float64 `json:"total"`
	HTFAlignment     float64 `json:"htfAlignment"`     // 0..30
	RegimeMatch      float64 `json:"regimeMatch"`      // 0..25
	PriceAction      float64 `json:"priceAction"`      // 0..25
	VolumeAndFunding float64 `json:"volumeAndFunding"` // 0..20
}

type HTFContext struct {
	Timeframe   string                `json:"timeframe"`
	Bias        priceaction.Direction `json:"bias"`
	PABias      priceaction.Direction `json:"paBias"`
	EMABias     priceaction.Direction `json:"emaBias"`
	EMA50       float64               `json:"ema50"`
	EMA200      float64               `json:"ema200"`
	SweptUpper  bool                  `json:"sweptUpper"` // recently swept EQH / PDH
	SweptLower  bool                  `json:"sweptLower"` // recently swept EQL / PDL
	SweepDetail string                `json:"sweepDetail,omitempty"`
}

type EvalContext struct {
	Symbol             models.Symbol
	Timeframe          string
	HTF                *HTFContext
	FundingRate        *float64
	HasFundingRate     bool
	OrderBookImbalance *float64
	SpreadBps          *float64
	OpenInterest       *float64
}

// HigherTimeframeFor returns the supervisory higher timeframe required for 15m/1h signals.
func HigherTimeframeFor(tf string) (string, bool) {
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

// EvaluateHTF computes higher-timeframe bias from Price Action structure + EMA(50/200)
// and detects whether the latest HTF bars swept a major liquidity pool (EQH/EQL or PDH/PDL).
func EvaluateHTF(candles []models.Candle, htfTimeframe string) HTFContext {
	ctx := HTFContext{
		Timeframe: htfTimeframe,
		Bias:      priceaction.DirectionNeutral,
		PABias:    priceaction.DirectionNeutral,
		EMABias:   priceaction.DirectionNeutral,
	}
	if len(candles) < 10 {
		return ctx
	}

	pa := priceaction.AnalyzeDefault(candles, htfTimeframe)
	ctx.PABias = pa.Bias

	ema50Series := EMACloses(candles, 50)
	ema200Series := EMACloses(candles, 200)
	n := len(candles)
	lastClose := candles[n-1].Close

	if !math.IsNaN(ema50Series[n-1]) && ema50Series[n-1] > 0 {
		ctx.EMA50 = ema50Series[n-1]
	} else {
		ema20 := EMACloses(candles, 20)
		if !math.IsNaN(ema20[n-1]) && ema20[n-1] > 0 {
			ctx.EMA50 = ema20[n-1]
		}
	}
	if !math.IsNaN(ema200Series[n-1]) && ema200Series[n-1] > 0 {
		ctx.EMA200 = ema200Series[n-1]
	}

	if ctx.EMA50 > 0 {
		if lastClose > ctx.EMA50 && (ctx.EMA200 == 0 || ctx.EMA50 >= ctx.EMA200) {
			ctx.EMABias = priceaction.DirectionBullish
		} else if lastClose < ctx.EMA50 && (ctx.EMA200 == 0 || ctx.EMA50 <= ctx.EMA200) {
			ctx.EMABias = priceaction.DirectionBearish
		}
	}

	switch {
	case ctx.PABias == ctx.EMABias && ctx.PABias != priceaction.DirectionNeutral:
		ctx.Bias = ctx.PABias
	case ctx.PABias == priceaction.DirectionNeutral && ctx.EMABias != priceaction.DirectionNeutral:
		ctx.Bias = ctx.EMABias
	case ctx.EMABias == priceaction.DirectionNeutral && ctx.PABias != priceaction.DirectionNeutral:
		ctx.Bias = ctx.PABias
	case ctx.EMA200 > 0 && ctx.EMABias != priceaction.DirectionNeutral:
		// When full 200-EMA macro trend is clear and structure recently shifted or paused, trust EMA trend.
		ctx.Bias = ctx.EMABias
	default:
		ctx.Bias = priceaction.DirectionNeutral
	}

	ctx.SweptUpper, ctx.SweptLower, ctx.SweepDetail = detectRecentHTFSweep(candles, pa)
	return ctx
}

func detectRecentHTFSweep(candles []models.Candle, pa priceaction.Analysis) (sweptUpper, sweptLower bool, detail string) {
	n := len(candles)
	if n == 0 {
		return false, false, ""
	}
	startIdx := n - 2
	if startIdx < 0 {
		startIdx = 0
	}

	for i := n - 1; i >= startIdx; i-- {
		c := candles[i]
		rng := c.High - c.Low
		upperWick := c.High - math.Max(c.Open, c.Close)
		lowerWick := math.Min(c.Open, c.Close) - c.Low

		for _, lvl := range pa.LiquidityLevels {
			formedBefore := false
			for _, ts := range lvl.Times {
				if ts.Before(c.OpenTime) {
					formedBefore = true
					break
				}
			}
			if !formedBefore {
				continue
			}
			if lvl.Type == priceaction.LiquidityEQH && c.High > lvl.Price && c.Close <= lvl.Price {
				sweptUpper = true
				detail = "HTF_EQH"
			}
			if lvl.Type == priceaction.LiquidityEQL && c.Low < lvl.Price && c.Close >= lvl.Price {
				sweptLower = true
				if detail == "" {
					detail = "HTF_EQL"
				}
			}
		}

		if pa.SessionLevels.PDH != nil {
			pdh := *pa.SessionLevels.PDH
			if c.High > pdh && c.Close <= pdh && (rng == 0 || upperWick >= 0.20*rng) {
				sweptUpper = true
				if detail == "" {
					detail = "HTF_PDH"
				}
			}
		}
		if pa.SessionLevels.PDL != nil {
			pdl := *pa.SessionLevels.PDL
			if c.Low < pdl && c.Close >= pdl && (rng == 0 || lowerWick >= 0.20*rng) {
				sweptLower = true
				if detail == "" {
					detail = "HTF_PDL"
				}
			}
		}
	}

	return sweptUpper, sweptLower, detail
}

// CheckMTFConfluence verifies whether a signal direction aligns with HTF bias or is backed
// by a recent HTF liquidity sweep (EQH/EQL or PDH/PDL).
func CheckMTFConfluence(dir TradeDirection, htf *HTFContext) (aligned bool, sweptCounter bool, allowed bool, reason string) {
	if htf == nil || htf.Bias == "" || htf.Bias == priceaction.DirectionNeutral {
		return false, false, true, "htf=neutral"
	}
	if dir == DirectionLong && htf.Bias == priceaction.DirectionBullish {
		return true, false, true, fmt.Sprintf("htf=%s_bullish_aligned", htf.Timeframe)
	}
	if dir == DirectionShort && htf.Bias == priceaction.DirectionBearish {
		return true, false, true, fmt.Sprintf("htf=%s_bearish_aligned", htf.Timeframe)
	}

	// Counter-trend against HTF bias: only allow if HTF swept opposite liquidity pool.
	if dir == DirectionShort && htf.Bias == priceaction.DirectionBullish && htf.SweptUpper {
		return false, true, true, fmt.Sprintf("htf=%s_counter_sweep(%s)", htf.Timeframe, htf.SweepDetail)
	}
	if dir == DirectionLong && htf.Bias == priceaction.DirectionBearish && htf.SweptLower {
		return false, true, true, fmt.Sprintf("htf=%s_counter_sweep(%s)", htf.Timeframe, htf.SweepDetail)
	}

	return false, false, false, fmt.Sprintf("blocked counter-trend %s against %s HTF %s bias without liquidity sweep", dir, htf.Timeframe, htf.Bias)
}

// ScoreAndValidate applies MTF confluence, Binance Futures funding-rate guardrails, and the 0-100
// structured Confidence score (HTF +30, Regime +25, PA +25, Volume/Funding +20), enforcing >= 65.
func ScoreAndValidate(
	sig *CandidateSignal,
	strat Strategy,
	candles []models.Candle,
	pa priceaction.Analysis,
	regimeRes RegimeResult,
	evalCtx EvalContext,
) (bool, string) {
	if sig == nil {
		return false, "nil signal"
	}

	// 1. MTF confluence check (+0..30).
	htfAligned, sweptCounter, allowedMTF, mtfReason := CheckMTFConfluence(sig.Direction, evalCtx.HTF)
	if !allowedMTF {
		return false, mtfReason
	}
	if evalCtx.HTF != nil {
		sig.HTFBias = string(evalCtx.HTF.Bias)
	}

	var htfScore float64
	switch {
	case htfAligned:
		htfScore = 30
	case sweptCounter:
		htfScore = 20
	case evalCtx.HTF == nil && (evalCtx.Timeframe == "1d" || evalCtx.Timeframe == "1w" || evalCtx.Timeframe == "1mo"):
		htfScore = 24
	case evalCtx.HTF == nil:
		htfScore = 18
	default:
		// HTF explicitly evaluated as neutral.
		htfScore = 16
	}

	// 2. Regime match (+0..25).
	var regimeScore float64
	if RegimeAllowed(strat, regimeRes.Regime) {
		switch regimeRes.Regime {
		case RegimeTrendingUp, RegimeTrendingDown:
			if regimeRes.ADX >= 25 {
				regimeScore = 25
			} else {
				regimeScore = 20
			}
		case RegimeRanging:
			if regimeRes.ADX == 0 || regimeRes.ADX < 20 {
				regimeScore = 25
			} else {
				regimeScore = 20
			}
		default:
			regimeScore = 18
		}
	} else if regimeRes.Regime != RegimeHighVolatility {
		regimeScore = 12
	}

	// 3. Price Action confluence (+0..25).
	paScore := 15.0
	wantPADir := priceaction.DirectionBullish
	if sig.Direction == DirectionShort {
		wantPADir = priceaction.DirectionBearish
	}
	if pa.Bias == wantPADir {
		paScore += 5.0
	}
	if sig.ExpectedRR >= 2.5 || hasZoneAndStructureConfluence(pa, wantPADir) {
		paScore += 5.0
	}
	if paScore > 25 {
		paScore = 25
	}

	// 4. Volume & Funding Rate confirmation (+0..20).
	volZ, hasVol := LatestVolumeZScore(candles, 20)
	if sig.VolumeZScore != nil {
		volZ = *sig.VolumeZScore
		hasVol = true
	} else if hasVol {
		vz := volZ
		sig.VolumeZScore = &vz
	}

	var volScore float64
	if !hasVol {
		// FX/Gold feeds frequently omit tick volume: evaluate candle body strength vs ATR.
		if len(candles) > 0 && regimeRes.ATR > 0 {
			last := candles[len(candles)-1]
			if math.Abs(last.Close-last.Open) >= 0.5*regimeRes.ATR {
				volScore = 10
			} else {
				volScore = 7
			}
		} else {
			volScore = 7
		}
	} else {
		switch {
		case volZ >= 1.5:
			volScore = 12
		case volZ >= 1.0:
			volScore = 10
		case volZ >= 0.25:
			volScore = 8
		case volZ >= -0.5:
			volScore = 6
		default:
			volScore = 3
		}
	}

	fundingScore := 8.0
	if evalCtx.Symbol.AssetClass == models.AssetCrypto {
		if evalCtx.HasFundingRate && evalCtx.FundingRate != nil {
			rate := *evalCtx.FundingRate
			rCopy := rate
			sig.FundingRate = &rCopy
			if sig.Direction == DirectionLong {
				if rate >= MaxCrowdedLongFunding {
					return false, fmt.Sprintf("crowded longs: Binance funding rate %.4f%% >= %.4f%%", rate*100, MaxCrowdedLongFunding*100)
				}
				if rate >= ElevatedLongFunding {
					fundingScore = 1.0
					sig.Reasons = append(sig.Reasons, fmt.Sprintf("funding_penalty=%.4f%%", rate*100))
				} else {
					fundingScore = 8.0
				}
			} else if sig.Direction == DirectionShort {
				if rate <= MaxCrowdedShortFunding {
					fundingScore = 2.0
				} else {
					fundingScore = 8.0
				}
			}
		} else {
			// Futures funding unavailable (e.g. local network restriction): keep neutral partial score.
			fundingScore = 6.0
		}
	}

	obDelta := 0.0
	if evalCtx.OrderBookImbalance != nil {
		imb := *evalCtx.OrderBookImbalance
		sig.Reasons = append(sig.Reasons, fmt.Sprintf("obImb=%.2f", imb))
		if sig.Direction == DirectionLong {
			if imb >= 0.15 {
				obDelta = 2.0
			} else if imb <= -0.45 {
				obDelta = -2.0
			}
		} else if sig.Direction == DirectionShort {
			if imb <= -0.15 {
				obDelta = 2.0
			} else if imb >= 0.45 {
				obDelta = -2.0
			}
		}
	}
	if evalCtx.SpreadBps != nil {
		sig.Reasons = append(sig.Reasons, fmt.Sprintf("spreadBps=%.1f", *evalCtx.SpreadBps))
	}
	if evalCtx.OpenInterest != nil {
		sig.Reasons = append(sig.Reasons, fmt.Sprintf("oi=%.0f", *evalCtx.OpenInterest))
	}

	volFundingScore := math.Max(0, math.Min(20.0, volScore+fundingScore+obDelta))
	total := math.Round((htfScore+regimeScore+paScore+volFundingScore)*10) / 10
	if total > 100 {
		total = 100
	}

	breakdown := ConfidenceBreakdown{
		Total:            total,
		HTFAlignment:     htfScore,
		RegimeMatch:      regimeScore,
		PriceAction:      paScore,
		VolumeAndFunding: volFundingScore,
	}
	sig.Confidence = total
	sig.ConfidenceBreakdown = &breakdown
	if mtfReason != "" && evalCtx.HTF != nil {
		sig.Reasons = append(sig.Reasons, mtfReason)
	}
	sig.Reasons = append(sig.Reasons, fmt.Sprintf("conf=%.0f/100", total))
	if hasVol {
		sig.Reasons = append(sig.Reasons, fmt.Sprintf("volZ=%.2f", volZ))
	}

	if total < MinTradeConfidence {
		return false, fmt.Sprintf("confidence %.1f < %.0f (htf=%.0f regime=%.0f pa=%.0f volFund=%.0f)", total, MinTradeConfidence, htfScore, regimeScore, paScore, volFundingScore)
	}
	return true, "ok"
}

func hasZoneAndStructureConfluence(pa priceaction.Analysis, dir priceaction.Direction) bool {
	hasOB, hasFVG := false, false
	for _, ob := range pa.OrderBlocks {
		if !ob.Mitigated && ob.Direction == dir {
			hasOB = true
			break
		}
	}
	for _, f := range pa.FVGs {
		if !f.Mitigated && f.Direction == dir {
			hasFVG = true
			break
		}
	}
	return (hasOB && hasFVG) || len(pa.LiquidityLevels) > 0
}

// CompletedHTFCandles filters HTF bars so only candles fully closed at or before cutoff are visible (zero lookahead).
func CompletedHTFCandles(htfCandles []models.Candle, htfDuration time.Duration, cutoff time.Time, maxBars int) []models.Candle {
	if len(htfCandles) == 0 {
		return nil
	}
	endIdx := 0
	for i, c := range htfCandles {
		barClose := c.OpenTime.UTC().Add(htfDuration)
		if !barClose.After(cutoff.UTC()) {
			endIdx = i + 1
		} else {
			break
		}
	}
	if endIdx == 0 {
		return nil
	}
	startIdx := 0
	if maxBars > 0 && endIdx > maxBars {
		startIdx = endIdx - maxBars
	}
	return htfCandles[startIdx:endIdx]
}

// TimeframeDuration maps canonical timeframe strings to their nominal duration.
func TimeframeDuration(tf string) time.Duration {
	switch tf {
	case "1m":
		return time.Minute
	case "5m":
		return 5 * time.Minute
	case "15m":
		return 15 * time.Minute
	case "30m":
		return 30 * time.Minute
	case "1h":
		return time.Hour
	case "4h":
		return 4 * time.Hour
	case "1d":
		return 24 * time.Hour
	case "1w":
		return 7 * 24 * time.Hour
	case "1mo":
		return 30 * 24 * time.Hour
	default:
		return time.Hour
	}
}
