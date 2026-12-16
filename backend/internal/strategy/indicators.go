package strategy

import (
	"math"
	"sort"

	"tradebot/internal/models"
)

// EMA computes an Exponential Moving Average aligned 1:1 with values.
// Warmup elements before index period-1 are math.NaN().
func EMA(values []float64, period int) []float64 {
	n := len(values)
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || n < period {
		return out
	}

	sum := 0.0
	for i := 0; i < period; i++ {
		sum += values[i]
	}
	out[period-1] = sum / float64(period)

	k := 2.0 / float64(period+1)
	for i := period; i < n; i++ {
		out[i] = values[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

// EMACloses computes EMA over candle Close prices.
func EMACloses(candles []models.Candle, period int) []float64 {
	closes := make([]float64, len(candles))
	for i, c := range candles {
		closes[i] = c.Close
	}
	return EMA(closes, period)
}

// ATRSeries computes Wilder's Average True Range aligned 1:1 with candles.
func ATRSeries(candles []models.Candle, period int) []float64 {
	n := len(candles)
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || n < period {
		return out
	}

	trs := make([]float64, n)
	for i := 0; i < n; i++ {
		hl := candles[i].High - candles[i].Low
		if i == 0 {
			trs[i] = math.Max(0, hl)
			continue
		}
		prev := candles[i-1].Close
		trs[i] = math.Max(hl, math.Max(math.Abs(candles[i].High-prev), math.Abs(candles[i].Low-prev)))
	}

	sum := 0.0
	for i := 0; i < period; i++ {
		sum += trs[i]
	}
	out[period-1] = sum / float64(period)
	for i := period; i < n; i++ {
		out[i] = (out[i-1]*float64(period-1) + trs[i]) / float64(period)
	}
	return out
}

// ATR returns the latest Wilder ATR value and whether enough bars existed.
func ATR(candles []models.Candle, period int) (float64, bool) {
	s := ATRSeries(candles, period)
	if len(s) == 0 {
		return 0, false
	}
	v := s[len(s)-1]
	return v, !math.IsNaN(v)
}

// ADX computes Wilder's ADX, +DI, and -DI aligned 1:1 with candles.
func ADX(candles []models.Candle, period int) (adx, plusDI, minusDI []float64) {
	n := len(candles)
	adx = make([]float64, n)
	plusDI = make([]float64, n)
	minusDI = make([]float64, n)
	for i := 0; i < n; i++ {
		adx[i] = math.NaN()
		plusDI[i] = math.NaN()
		minusDI[i] = math.NaN()
	}
	if period <= 0 || n <= period*2 {
		return adx, plusDI, minusDI
	}

	tr := make([]float64, n)
	pdm := make([]float64, n)
	mdm := make([]float64, n)
	for i := 1; i < n; i++ {
		hl := candles[i].High - candles[i].Low
		hc := math.Abs(candles[i].High - candles[i-1].Close)
		lc := math.Abs(candles[i].Low - candles[i-1].Close)
		tr[i] = math.Max(hl, math.Max(hc, lc))

		up := candles[i].High - candles[i-1].High
		down := candles[i-1].Low - candles[i].Low
		if up > down && up > 0 {
			pdm[i] = up
		}
		if down > up && down > 0 {
			mdm[i] = down
		}
	}

	var smTR, smPlus, smMinus float64
	for i := 1; i <= period; i++ {
		smTR += tr[i]
		smPlus += pdm[i]
		smMinus += mdm[i]
	}

	dx := make([]float64, n)
	for i := period; i < n; i++ {
		if i > period {
			smTR = smTR - smTR/float64(period) + tr[i]
			smPlus = smPlus - smPlus/float64(period) + pdm[i]
			smMinus = smMinus - smMinus/float64(period) + mdm[i]
		}
		if smTR > 0 {
			plusDI[i] = 100.0 * (smPlus / smTR)
			minusDI[i] = 100.0 * (smMinus / smTR)
		} else {
			plusDI[i] = 0
			minusDI[i] = 0
		}
		sumDI := plusDI[i] + minusDI[i]
		if sumDI > 0 {
			dx[i] = 100.0 * math.Abs(plusDI[i]-minusDI[i]) / sumDI
		}
	}

	firstADXIdx := period*2 - 1
	dxSum := 0.0
	for i := period; i <= firstADXIdx; i++ {
		dxSum += dx[i]
	}
	adx[firstADXIdx] = dxSum / float64(period)
	for i := firstADXIdx + 1; i < n; i++ {
		adx[i] = (adx[i-1]*float64(period-1) + dx[i]) / float64(period)
	}
	return adx, plusDI, minusDI
}

// LatestADX returns the most recent ADX, +DI, and -DI values.
func LatestADX(candles []models.Candle, period int) (adx, plusDI, minusDI float64, ok bool) {
	a, p, m := ADX(candles, period)
	if len(a) == 0 {
		return 0, 0, 0, false
	}
	last := len(a) - 1
	if math.IsNaN(a[last]) {
		return 0, 0, 0, false
	}
	return a[last], p[last], m[last], true
}

// RSI computes Wilder's Relative Strength Index aligned 1:1 with candles.
func RSI(candles []models.Candle, period int) []float64 {
	n := len(candles)
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	if period <= 0 || n <= period {
		return out
	}

	var gainSum, lossSum float64
	for i := 1; i <= period; i++ {
		delta := candles[i].Close - candles[i-1].Close
		if delta > 0 {
			gainSum += delta
		} else {
			lossSum -= delta
		}
	}
	avgGain := gainSum / float64(period)
	avgLoss := lossSum / float64(period)

	calcRSI := func(g, l float64) float64 {
		if l == 0 {
			if g == 0 {
				return 50.0
			}
			return 100.0
		}
		if g == 0 {
			return 0.0
		}
		rs := g / l
		return 100.0 - 100.0/(1.0+rs)
	}

	out[period] = calcRSI(avgGain, avgLoss)
	for i := period + 1; i < n; i++ {
		delta := candles[i].Close - candles[i-1].Close
		gain, loss := 0.0, 0.0
		if delta > 0 {
			gain = delta
		} else {
			loss = -delta
		}
		avgGain = (avgGain*float64(period-1) + gain) / float64(period)
		avgLoss = (avgLoss*float64(period-1) + loss) / float64(period)
		out[i] = calcRSI(avgGain, avgLoss)
	}
	return out
}

// LatestRSI returns the latest RSI value.
func LatestRSI(candles []models.Candle, period int) (float64, bool) {
	r := RSI(candles, period)
	if len(r) == 0 {
		return 0, false
	}
	v := r[len(r)-1]
	return v, !math.IsNaN(v)
}

// BollingerBands computes Upper, Middle (SMA), and Lower bands over Close prices.
func BollingerBands(candles []models.Candle, period int, mult float64) (upper, middle, lower []float64) {
	n := len(candles)
	upper = make([]float64, n)
	middle = make([]float64, n)
	lower = make([]float64, n)
	for i := 0; i < n; i++ {
		upper[i] = math.NaN()
		middle[i] = math.NaN()
		lower[i] = math.NaN()
	}
	if period <= 0 || n < period {
		return upper, middle, lower
	}

	for i := period - 1; i < n; i++ {
		sum := 0.0
		for j := i - period + 1; j <= i; j++ {
			sum += candles[j].Close
		}
		sma := sum / float64(period)

		varSq := 0.0
		for j := i - period + 1; j <= i; j++ {
			diff := candles[j].Close - sma
			varSq += diff * diff
		}
		sd := math.Sqrt(varSq / float64(period))
		middle[i] = sma
		upper[i] = sma + mult*sd
		lower[i] = sma - mult*sd
	}
	return upper, middle, lower
}

// VolumeZScore computes the rolling Z-score of candles[idx].Volume against the trailing
// `period` bars strictly preceding `idx`. Returns hasVolume=false when all inspected bars have zero volume.
func VolumeZScore(candles []models.Candle, idx, period int) (zScore float64, hasVolume bool) {
	if idx <= 0 || idx >= len(candles) || period <= 1 {
		return 0, false
	}
	start := idx - period
	if start < 0 {
		start = 0
	}
	count := idx - start
	if count < 5 {
		return 0, false
	}

	sum := 0.0
	for i := start; i < idx; i++ {
		sum += candles[i].Volume
	}
	mean := sum / float64(count)
	if mean <= 0 && candles[idx].Volume <= 0 {
		return 0, false
	}

	varSq := 0.0
	for i := start; i < idx; i++ {
		diff := candles[i].Volume - mean
		varSq += diff * diff
	}
	sd := math.Sqrt(varSq / float64(count))
	if sd <= 1e-12 {
		// Synthetic or flat baseline fallback: treat 10% of mean as unit scale.
		scale := math.Max(1e-9, mean*0.10)
		return (candles[idx].Volume - mean) / scale, true
	}
	return (candles[idx].Volume - mean) / sd, true
}

// LatestVolumeZScore returns the rolling Volume Z-score of the latest candle.
func LatestVolumeZScore(candles []models.Candle, period int) (float64, bool) {
	if len(candles) == 0 {
		return 0, false
	}
	return VolumeZScore(candles, len(candles)-1, period)
}

// DonchianChannel computes rolling Highest High, Midpoint, and Lowest Low over `period` bars
// aligned 1:1 with candles. Warmup elements before period-1 are math.NaN().
func DonchianChannel(candles []models.Candle, period int) (upper, middle, lower []float64) {
	n := len(candles)
	upper = make([]float64, n)
	middle = make([]float64, n)
	lower = make([]float64, n)
	for i := 0; i < n; i++ {
		upper[i] = math.NaN()
		middle[i] = math.NaN()
		lower[i] = math.NaN()
	}
	if period <= 0 || n < period {
		return upper, middle, lower
	}
	for i := period - 1; i < n; i++ {
		hi := candles[i].High
		lo := candles[i].Low
		for j := i - period + 1; j <= i; j++ {
			if candles[j].High > hi {
				hi = candles[j].High
			}
			if candles[j].Low < lo {
				lo = candles[j].Low
			}
		}
		upper[i] = hi
		lower[i] = lo
		middle[i] = (hi + lo) / 2.0
	}
	return upper, middle, lower
}

// KeltnerChannel computes EMA middle line and ATR-based Upper/Lower bands aligned 1:1 with candles.
func KeltnerChannel(candles []models.Candle, emaPeriod, atrPeriod int, mult float64) (upper, middle, lower []float64) {
	n := len(candles)
	upper = make([]float64, n)
	middle = EMACloses(candles, emaPeriod)
	lower = make([]float64, n)
	atr := ATRSeries(candles, atrPeriod)
	for i := 0; i < n; i++ {
		upper[i] = math.NaN()
		lower[i] = math.NaN()
		if !math.IsNaN(middle[i]) && !math.IsNaN(atr[i]) {
			upper[i] = middle[i] + mult*atr[i]
			lower[i] = middle[i] - mult*atr[i]
		}
	}
	return upper, middle, lower
}

// SessionVWAP computes typical-price volume-weighted average price and standard deviation
// over the current UTC day (when >= 4 intraday bars exist) or trailing 24 bars otherwise.
// Returns hasVolume=false when cumulative volume is zero (e.g. FX/Gold feeds without tick volume).
func SessionVWAP(candles []models.Candle) (vwap, stdDev float64, hasVolume bool) {
	n := len(candles)
	if n == 0 {
		return 0, 0, false
	}

	lastDate := candles[n-1].OpenTime.UTC().Format("2006-01-02")
	dayStart := n
	for i := n - 1; i >= 0; i-- {
		if candles[i].OpenTime.UTC().Format("2006-01-02") == lastDate {
			dayStart = i
		} else {
			break
		}
	}

	start := dayStart
	if n-dayStart < 4 {
		start = n - 24
		if start < 0 {
			start = 0
		}
	}

	var sumPV, sumPV2, sumVol float64
	for i := start; i < n; i++ {
		vol := candles[i].Volume
		if vol <= 0 {
			continue
		}
		tp := (candles[i].High + candles[i].Low + candles[i].Close) / 3.0
		sumVol += vol
		sumPV += tp * vol
		sumPV2 += tp * tp * vol
	}
	if sumVol <= 0 {
		return 0, 0, false
	}

	vwap = sumPV / sumVol
	variance := math.Max(0, sumPV2/sumVol-vwap*vwap)
	stdDev = math.Sqrt(variance)
	if stdDev <= 1e-12 {
		if atr, ok := ATR(candles, 14); ok && atr > 0 {
			stdDev = 0.5 * atr
		} else {
			stdDev = math.Max(1e-6, vwap*0.002)
		}
	}
	return vwap, stdDev, true
}

// SMAStdDev computes SMA and population standard deviation of Close prices over the latest `period` candles.
func SMAStdDev(candles []models.Candle, period int) (sma, stdDev float64, ok bool) {
	n := len(candles)
	if period <= 1 || n < period {
		return 0, 0, false
	}
	start := n - period
	sum := 0.0
	for i := start; i < n; i++ {
		sum += candles[i].Close
	}
	sma = sum / float64(period)

	varSq := 0.0
	for i := start; i < n; i++ {
		d := candles[i].Close - sma
		varSq += d * d
	}
	stdDev = math.Sqrt(varSq / float64(period))
	return sma, stdDev, stdDev > 0
}

// BollingerBandwidthSeries computes normalized Bollinger Band width ((upper - lower) / middle).
func BollingerBandwidthSeries(candles []models.Candle, period int, mult float64) []float64 {
	upper, middle, lower := BollingerBands(candles, period, mult)
	out := make([]float64, len(candles))
	for i := range candles {
		out[i] = math.NaN()
		if !math.IsNaN(upper[i]) && !math.IsNaN(lower[i]) && !math.IsNaN(middle[i]) && middle[i] > 0 {
			out[i] = (upper[i] - lower[i]) / middle[i]
		}
	}
	return out
}

// MedianValid returns the median over up to `window` trailing non-NaN elements in series.
func MedianValid(series []float64, window int) (float64, bool) {
	n := len(series)
	if n == 0 {
		return 0, false
	}
	start := 0
	if window > 0 && n > window {
		start = n - window
	}
	vals := make([]float64, 0, n-start)
	for i := start; i < n; i++ {
		if !math.IsNaN(series[i]) && !math.IsInf(series[i], 0) {
			vals = append(vals, series[i])
		}
	}
	if len(vals) == 0 {
		return 0, false
	}
	sort.Float64s(vals)
	m := len(vals)
	if m%2 == 1 {
		return vals[m/2], true
	}
	return (vals[m/2-1] + vals[m/2]) / 2.0, true
}

// AlignedReturnPairs intersects two candle series by UTC OpenTime and computes
// chronological percentage close returns for Pearson correlation analysis.
func AlignedReturnPairs(primary, benchmark []models.Candle) (rA, rB []float64) {
	if len(primary) < 2 || len(benchmark) < 2 {
		return nil, nil
	}
	benchByTS := make(map[int64]float64, len(benchmark))
	for _, b := range benchmark {
		if b.Close > 0 {
			benchByTS[b.OpenTime.UTC().Unix()] = b.Close
		}
	}
	var pairedA, pairedB []float64
	for _, a := range primary {
		if a.Close <= 0 {
			continue
		}
		if bc, ok := benchByTS[a.OpenTime.UTC().Unix()]; ok {
			pairedA = append(pairedA, a.Close)
			pairedB = append(pairedB, bc)
		}
	}
	if len(pairedA) < 3 {
		return nil, nil
	}
	rA = make([]float64, 0, len(pairedA)-1)
	rB = make([]float64, 0, len(pairedB)-1)
	for i := 1; i < len(pairedA); i++ {
		if pairedA[i-1] > 0 && pairedB[i-1] > 0 {
			rA = append(rA, (pairedA[i]-pairedA[i-1])/pairedA[i-1])
			rB = append(rB, (pairedB[i]-pairedB[i-1])/pairedB[i-1])
		}
	}
	return rA, rB
}

// PearsonCorrelation computes sample Pearson correlation coefficient r in [-1, 1].
func PearsonCorrelation(xs, ys []float64) (float64, bool) {
	n := len(xs)
	if n < 3 || len(ys) != n {
		return 0, false
	}
	var sumX, sumY float64
	for i := 0; i < n; i++ {
		sumX += xs[i]
		sumY += ys[i]
	}
	meanX := sumX / float64(n)
	meanY := sumY / float64(n)

	var cov, varX, varY float64
	for i := 0; i < n; i++ {
		dx := xs[i] - meanX
		dy := ys[i] - meanY
		cov += dx * dy
		varX += dx * dx
		varY += dy * dy
	}
	denom := math.Sqrt(varX * varY)
	if denom <= 1e-12 {
		return 0, false
	}
	r := cov / denom
	if r > 1 {
		r = 1
	} else if r < -1 {
		r = -1
	}
	return r, true
}
