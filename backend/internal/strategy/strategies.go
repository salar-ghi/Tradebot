package strategy

import (
	"fmt"
	"math"
	"time"

	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

type TradeDirection string

const (
	DirectionLong  TradeDirection = "LONG"
	DirectionShort TradeDirection = "SHORT"
)

type CandidateSignal struct {
	StrategyID          string               `json:"strategyId"`
	Regime              Regime               `json:"regime"`
	Direction           TradeDirection       `json:"direction"`
	EntryPrice          float64              `json:"entryPrice"`
	StopLoss            float64              `json:"stopLoss"`
	TakeProfit          float64              `json:"takeProfit"`
	ExpectedRR          float64              `json:"expectedRR"`
	Confidence          float64              `json:"confidence"`
	ConfidenceBreakdown *ConfidenceBreakdown `json:"confidenceBreakdown,omitempty"`
	HTFBias             string               `json:"htfBias,omitempty"`
	VolumeZScore        *float64             `json:"volumeZScore,omitempty"`
	FundingRate         *float64             `json:"fundingRate,omitempty"`
	Reasons             []string             `json:"reasons"`
	SignalTime          time.Time            `json:"signalTime"`
}

type Strategy interface {
	ID() string
	AllowedRegimes() []Regime
	Evaluate(candles []models.Candle, pa priceaction.Analysis, regime Regime) *CandidateSignal
}

func AllStrategies() []Strategy {
	return []Strategy{
		&TrendOBFVGStrategy{},
		&LiquiditySweepStrategy{},
		&BreakoutRetestStrategy{},
	}
}

func LookupStrategy(id string) (Strategy, bool) {
	for _, s := range AllStrategies() {
		if s.ID() == id {
			return s, true
		}
	}
	return nil, false
}

func RegimeAllowed(s Strategy, regime Regime) bool {
	for _, r := range s.AllowedRegimes() {
		if r == regime {
			return true
		}
	}
	return false
}

// 1. Trend OB/FVG Pullback Strategy
type TrendOBFVGStrategy struct{}

func (s *TrendOBFVGStrategy) ID() string { return "trend_ob_fvg" }

func (s *TrendOBFVGStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown}
}

func (s *TrendOBFVGStrategy) Evaluate(candles []models.Candle, pa priceaction.Analysis, regime Regime) *CandidateSignal {
	if !RegimeAllowed(s, regime) || len(candles) < 20 {
		return nil
	}
	last := candles[len(candles)-1]
	atr := effectiveATR(candles, pa)
	if atr <= 0 {
		return nil
	}
	buf := 0.25 * atr
	mid := (last.High + last.Low) / 2.0

	if regime == RegimeTrendingUp {
		if !hasRecentBOS(pa, priceaction.DirectionBullish) && pa.Bias != priceaction.DirectionBullish {
			return nil
		}
		if last.Close <= last.Open && last.Close < mid {
			return nil
		}
		top, bottom, label, ok := findActiveBullishZone(pa, last)
		if !ok {
			return nil
		}
		if last.Low > top || last.Close < bottom {
			return nil
		}
		entry := last.Close
		sl := bottom - buf
		risk := entry - sl
		if risk < 0.1*atr {
			return nil
		}
		tp := entry + 2.5*risk
		if target := nearestLiquidityTarget(pa, entry, DirectionLong, risk, 2.5); target > tp {
			tp = target
		}
		rr := (tp - entry) / risk
		if rr < 2.5-1e-9 {
			return nil
		}
		return &CandidateSignal{
			StrategyID: s.ID(),
			Regime:     regime,
			Direction:  DirectionLong,
			EntryPrice: entry,
			StopLoss:   sl,
			TakeProfit: tp,
			ExpectedRR: rr,
			Confidence: 76.0,
			Reasons:    []string{"regime=TRENDING_UP", "aligned=bullish_BOS", fmt.Sprintf("pullback=%s", label)},
			SignalTime: last.OpenTime,
		}
	}

	// TRENDING_DOWN
	if !hasRecentBOS(pa, priceaction.DirectionBearish) && pa.Bias != priceaction.DirectionBearish {
		return nil
	}
	if last.Close >= last.Open && last.Close > mid {
		return nil
	}
	top, bottom, label, ok := findActiveBearishZone(pa, last)
	if !ok {
		return nil
	}
	if last.High < bottom || last.Close > top {
		return nil
	}
	entry := last.Close
	sl := top + buf
	risk := sl - entry
	if risk < 0.1*atr {
		return nil
	}
	tp := entry - 2.5*risk
	if target := nearestLiquidityTarget(pa, entry, DirectionShort, risk, 2.5); target > 0 && target < tp {
		tp = target
	}
	rr := (entry - tp) / risk
	if rr < 2.5-1e-9 {
		return nil
	}
	return &CandidateSignal{
		StrategyID: s.ID(),
		Regime:     regime,
		Direction:  DirectionShort,
		EntryPrice: entry,
		StopLoss:   sl,
		TakeProfit: tp,
		ExpectedRR: rr,
		Confidence: 76.0,
		Reasons:    []string{"regime=TRENDING_DOWN", "aligned=bearish_BOS", fmt.Sprintf("pullback=%s", label)},
		SignalTime: last.OpenTime,
	}
}

// 2. Liquidity Sweep Reversal Strategy
type LiquiditySweepStrategy struct{}

func (s *LiquiditySweepStrategy) ID() string { return "liquidity_sweep_reversal" }

func (s *LiquiditySweepStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeRanging}
}

func (s *LiquiditySweepStrategy) Evaluate(candles []models.Candle, pa priceaction.Analysis, regime Regime) *CandidateSignal {
	if len(candles) < 20 {
		return nil
	}
	// Allowed in RANGING, or when key S/R + liquidity levels exist in non-high-volatility environments.
	if regime != RegimeRanging && (regime == RegimeHighVolatility || len(pa.SRZones) < 2) {
		return nil
	}
	last := candles[len(candles)-1]
	atr := effectiveATR(candles, pa)
	if atr <= 0 {
		return nil
	}
	barRange := last.High - last.Low
	if barRange <= 0 {
		return nil
	}
	buf := 0.2 * atr

	// Check Bearish sweep above EQH / PDH / key resistance
	upperLevels := collectUpperLevels(pa, last.OpenTime)
	lowerTargets := collectLowerLevels(pa, last.OpenTime)
	upperWick := last.High - math.Max(last.Open, last.Close)

	for _, lvl := range upperLevels {
		if last.High > lvl.price && last.Close < lvl.price && (upperWick >= 0.30*barRange || last.Close < last.Open) {
			entry := last.Close
			sl := last.High + buf
			risk := sl - entry
			if risk < 0.1*atr {
				continue
			}
			tp := pickOppositeTarget(lowerTargets, entry, risk, DirectionShort, 2.0)
			if tp <= 0 {
				continue
			}
			rr := (entry - tp) / risk
			if rr < 2.0-1e-9 {
				continue
			}
			return &CandidateSignal{
				StrategyID: s.ID(),
				Regime:     regime,
				Direction:  DirectionShort,
				EntryPrice: entry,
				StopLoss:   sl,
				TakeProfit: tp,
				ExpectedRR: rr,
				Confidence: 72.0,
				Reasons:    []string{fmt.Sprintf("swept=%s", lvl.label), "reclaimed_inside_range", "rejection_wick"},
				SignalTime: last.OpenTime,
			}
		}
	}

	// Check Bullish sweep below EQL / PDL / key support
	lowerLevels := collectLowerLevels(pa, last.OpenTime)
	upperTargets := collectUpperLevels(pa, last.OpenTime)
	lowerWick := math.Min(last.Open, last.Close) - last.Low

	for _, lvl := range lowerLevels {
		if last.Low < lvl.price && last.Close > lvl.price && (lowerWick >= 0.30*barRange || last.Close > last.Open) {
			entry := last.Close
			sl := last.Low - buf
			risk := entry - sl
			if risk < 0.1*atr {
				continue
			}
			tp := pickOppositeTarget(upperTargets, entry, risk, DirectionLong, 2.0)
			if tp <= 0 {
				continue
			}
			rr := (tp - entry) / risk
			if rr < 2.0-1e-9 {
				continue
			}
			return &CandidateSignal{
				StrategyID: s.ID(),
				Regime:     regime,
				Direction:  DirectionLong,
				EntryPrice: entry,
				StopLoss:   sl,
				TakeProfit: tp,
				ExpectedRR: rr,
				Confidence: 72.0,
				Reasons:    []string{fmt.Sprintf("swept=%s", lvl.label), "reclaimed_inside_range", "rejection_wick"},
				SignalTime: last.OpenTime,
			}
		}
	}

	return nil
}

// 3. Breakout + Retest Strategy
type BreakoutRetestStrategy struct{}

func (s *BreakoutRetestStrategy) ID() string { return "breakout_retest" }

func (s *BreakoutRetestStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging}
}

func (s *BreakoutRetestStrategy) Evaluate(candles []models.Candle, pa priceaction.Analysis, regime Regime) *CandidateSignal {
	if !RegimeAllowed(s, regime) || len(candles) < 25 || len(pa.StructureEvents) == 0 {
		return nil
	}
	n := len(candles)
	last := candles[n-1]
	atr := effectiveATR(candles, pa)
	if atr <= 0 {
		return nil
	}
	retestTol := 0.45 * atr

	// Check recent BOS events in [n-13, n-2] so there is a BOS bar followed by a retest on `last`.
	for i := len(pa.StructureEvents) - 1; i >= 0; i-- {
		ev := pa.StructureEvents[i]
		if ev.Type != priceaction.StructureBOS {
			continue
		}
		if ev.Index < n-13 || ev.Index >= n-1 {
			continue
		}

		bosVolZ, hasVol, okVol := checkBreakoutVolumeZScore(candles, ev.Index, atr)
		if !okVol {
			continue
		}
		var vzPtr *float64
		if hasVol {
			vCopy := bosVolZ
			vzPtr = &vCopy
		}

		level := ev.Price
		if srLvl, ok := nearestSRLevel(pa.SRZones, ev.Price, atr); ok {
			level = srLvl
		}

		if ev.Direction == priceaction.DirectionBullish {
			if last.Low <= level+retestTol && last.Low >= level-1.5*retestTol && last.Close > level && last.Close >= last.Open {
				retestLow := recentMinLow(candles, ev.Index+1, n-1)
				entry := last.Close
				sl := math.Min(retestLow, level) - 0.3*atr
				risk := entry - sl
				if risk < 0.1*atr {
					continue
				}
				tp := entry + 2.0*risk
				return &CandidateSignal{
					StrategyID:   s.ID(),
					Regime:       regime,
					Direction:    DirectionLong,
					EntryPrice:   entry,
					StopLoss:     sl,
					TakeProfit:   tp,
					ExpectedRR:   2.0,
					Confidence:   74.0,
					VolumeZScore: vzPtr,
					Reasons:      []string{"confirmed_bullish_BOS", "volume_z_confirmed", "sr_retest"},
					SignalTime:   last.OpenTime,
				}
			}
		} else if ev.Direction == priceaction.DirectionBearish {
			if last.High >= level-retestTol && last.High <= level+1.5*retestTol && last.Close < level && last.Close <= last.Open {
				retestHigh := recentMaxHigh(candles, ev.Index+1, n-1)
				entry := last.Close
				sl := math.Max(retestHigh, level) + 0.3*atr
				risk := sl - entry
				if risk < 0.1*atr {
					continue
				}
				tp := entry - 2.0*risk
				if tp <= 0 {
					continue
				}
				return &CandidateSignal{
					StrategyID:   s.ID(),
					Regime:       regime,
					Direction:    DirectionShort,
					EntryPrice:   entry,
					StopLoss:     sl,
					TakeProfit:   tp,
					ExpectedRR:   2.0,
					Confidence:   74.0,
					VolumeZScore: vzPtr,
					Reasons:      []string{"confirmed_bearish_BOS", "volume_z_confirmed", "sr_retest"},
					SignalTime:   last.OpenTime,
				}
			}
		}
	}

	return nil
}

// --- helpers ---

func effectiveATR(candles []models.Candle, pa priceaction.Analysis) float64 {
	if pa.ATR > 0 {
		return pa.ATR
	}
	if v, ok := ATR(candles, 14); ok && v > 0 {
		return v
	}
	last := candles[len(candles)-1]
	return math.Max(last.High-last.Low, last.Close*0.001)
}

func hasRecentBOS(pa priceaction.Analysis, dir priceaction.Direction) bool {
	for i := len(pa.StructureEvents) - 1; i >= 0; i-- {
		ev := pa.StructureEvents[i]
		if ev.Type == priceaction.StructureBOS {
			return ev.Direction == dir
		}
	}
	return false
}

func isActiveOnBar(mitigated bool, endTime *time.Time, barTime time.Time) bool {
	return !mitigated || (endTime != nil && endTime.Equal(barTime))
}

func findActiveBullishZone(pa priceaction.Analysis, last models.Candle) (top, bottom float64, label string, ok bool) {
	for i := len(pa.OrderBlocks) - 1; i >= 0; i-- {
		ob := pa.OrderBlocks[i]
		if ob.Direction != priceaction.DirectionBullish || !ob.StartTime.Before(last.OpenTime) {
			continue
		}
		if isActiveOnBar(ob.Mitigated, ob.EndTime, last.OpenTime) && last.Low <= ob.Top && last.Close >= ob.Bottom {
			return ob.Top, ob.Bottom, "bullish_OB", true
		}
	}
	for i := len(pa.FVGs) - 1; i >= 0; i-- {
		f := pa.FVGs[i]
		if f.Direction != priceaction.DirectionBullish || !f.StartTime.Before(last.OpenTime) {
			continue
		}
		if isActiveOnBar(f.Mitigated, f.EndTime, last.OpenTime) && last.Low <= f.Top && last.Close >= f.Bottom {
			return f.Top, f.Bottom, "bullish_FVG", true
		}
	}
	return 0, 0, "", false
}

func findActiveBearishZone(pa priceaction.Analysis, last models.Candle) (top, bottom float64, label string, ok bool) {
	for i := len(pa.OrderBlocks) - 1; i >= 0; i-- {
		ob := pa.OrderBlocks[i]
		if ob.Direction != priceaction.DirectionBearish || !ob.StartTime.Before(last.OpenTime) {
			continue
		}
		if isActiveOnBar(ob.Mitigated, ob.EndTime, last.OpenTime) && last.High >= ob.Bottom && last.Close <= ob.Top {
			return ob.Top, ob.Bottom, "bearish_OB", true
		}
	}
	for i := len(pa.FVGs) - 1; i >= 0; i-- {
		f := pa.FVGs[i]
		if f.Direction != priceaction.DirectionBearish || !f.StartTime.Before(last.OpenTime) {
			continue
		}
		if isActiveOnBar(f.Mitigated, f.EndTime, last.OpenTime) && last.High >= f.Bottom && last.Close <= f.Top {
			return f.Top, f.Bottom, "bearish_FVG", true
		}
	}
	return 0, 0, "", false
}

func nearestLiquidityTarget(pa priceaction.Analysis, entry float64, dir TradeDirection, risk, minRR float64) float64 {
	best := 0.0
	if dir == DirectionLong {
		minTarget := entry + minRR*risk
		for _, l := range pa.LiquidityLevels {
			if l.Type == priceaction.LiquidityEQH && !l.Swept && l.Price >= minTarget {
				if best == 0 || l.Price < best {
					best = l.Price
				}
			}
		}
		if pa.SessionLevels.PDH != nil && *pa.SessionLevels.PDH >= minTarget {
			if best == 0 || *pa.SessionLevels.PDH < best {
				best = *pa.SessionLevels.PDH
			}
		}
		return best
	}

	maxTarget := entry - minRR*risk
	for _, l := range pa.LiquidityLevels {
		if l.Type == priceaction.LiquidityEQL && !l.Swept && l.Price <= maxTarget && l.Price > 0 {
			if best == 0 || l.Price > best {
				best = l.Price
			}
		}
	}
	if pa.SessionLevels.PDL != nil && *pa.SessionLevels.PDL <= maxTarget && *pa.SessionLevels.PDL > 0 {
		if best == 0 || *pa.SessionLevels.PDL > best {
			best = *pa.SessionLevels.PDL
		}
	}
	return best
}

type namedLevel struct {
	label string
	price float64
}

func collectUpperLevels(pa priceaction.Analysis, barTime time.Time) []namedLevel {
	out := make([]namedLevel, 0, 8)
	for _, l := range pa.LiquidityLevels {
		if l.Type != priceaction.LiquidityEQH {
			continue
		}
		// Only consider EQH formed strictly before this candle.
		priorTouch := false
		for _, t := range l.Times {
			if t.Before(barTime) {
				priorTouch = true
				break
			}
		}
		if priorTouch {
			out = append(out, namedLevel{label: "EQH", price: l.Price})
		}
	}
	if pa.SessionLevels.PDH != nil {
		out = append(out, namedLevel{label: "PDH", price: *pa.SessionLevels.PDH})
	}
	for _, sr := range pa.SRZones {
		if sr.Kind == "resistance" && sr.LastTouch.Before(barTime) {
			out = append(out, namedLevel{label: "RES", price: sr.Price})
		}
	}
	return out
}

func collectLowerLevels(pa priceaction.Analysis, barTime time.Time) []namedLevel {
	out := make([]namedLevel, 0, 8)
	for _, l := range pa.LiquidityLevels {
		if l.Type != priceaction.LiquidityEQL {
			continue
		}
		priorTouch := false
		for _, t := range l.Times {
			if t.Before(barTime) {
				priorTouch = true
				break
			}
		}
		if priorTouch {
			out = append(out, namedLevel{label: "EQL", price: l.Price})
		}
	}
	if pa.SessionLevels.PDL != nil {
		out = append(out, namedLevel{label: "PDL", price: *pa.SessionLevels.PDL})
	}
	for _, sr := range pa.SRZones {
		if sr.Kind == "support" && sr.LastTouch.Before(barTime) {
			out = append(out, namedLevel{label: "SUP", price: sr.Price})
		}
	}
	return out
}

func pickOppositeTarget(targets []namedLevel, entry, risk float64, dir TradeDirection, minRR float64) float64 {
	best := 0.0
	if dir == DirectionShort {
		maxTarget := entry - minRR*risk
		for _, t := range targets {
			if t.price > 0 && t.price <= maxTarget {
				if best == 0 || t.price > best {
					best = t.price
				}
			}
		}
		return best
	}

	minTarget := entry + minRR*risk
	for _, t := range targets {
		if t.price >= minTarget {
			if best == 0 || t.price < best {
				best = t.price
			}
		}
	}
	return best
}

func checkBreakoutVolumeZScore(candles []models.Candle, bosIdx int, atr float64) (zScore float64, hasVol bool, ok bool) {
	if bosIdx <= 0 || bosIdx >= len(candles) {
		return 0, false, false
	}
	z, hv := VolumeZScore(candles, bosIdx, 20)
	if hv {
		return z, true, z >= 1.0
	}
	// Fallback only when volume data is completely absent (e.g., FX/indices zero-volume feeds).
	body := math.Abs(candles[bosIdx].Close - candles[bosIdx].Open)
	return 0, false, atr > 0 && body >= 0.8*atr
}

func nearestSRLevel(zones []priceaction.SRZone, price, atr float64) (float64, bool) {
	bestDist := math.MaxFloat64
	bestPrice := 0.0
	for _, z := range zones {
		d := math.Abs(z.Price - price)
		if d <= atr && d < bestDist {
			bestDist = d
			bestPrice = z.Price
		}
	}
	if bestPrice > 0 {
		return bestPrice, true
	}
	return 0, false
}

func recentMinLow(candles []models.Candle, from, to int) float64 {
	if from < 0 {
		from = 0
	}
	if to >= len(candles) {
		to = len(candles) - 1
	}
	minL := candles[from].Low
	for i := from + 1; i <= to; i++ {
		if candles[i].Low < minL {
			minL = candles[i].Low
		}
	}
	return minL
}

func recentMaxHigh(candles []models.Candle, from, to int) float64 {
	if from < 0 {
		from = 0
	}
	if to >= len(candles) {
		to = len(candles) - 1
	}
	maxH := candles[from].High
	for i := from + 1; i <= to; i++ {
		if candles[i].High > maxH {
			maxH = candles[i].High
		}
	}
	return maxH
}
