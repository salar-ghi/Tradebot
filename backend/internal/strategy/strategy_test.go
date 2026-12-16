package strategy

import (
	"context"
	"math"
	"testing"
	"time"

	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

func genTrendCandles(n int, startPrice, step float64, start time.Time) []models.Candle {
	out := make([]models.Candle, n)
	p := startPrice
	for i := 0; i < n; i++ {
		open := p
		closeP := p + step
		high := math.Max(open, closeP) + 0.8
		low := math.Min(open, closeP) - 0.5
		if i%5 == 0 {
			// Mild pullback bars so ADX/ATR remain well-behaved and realistic.
			closeP = open - step*0.2
			high = open + 0.6
			low = math.Min(open, closeP) - 0.6
		}
		out[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closeP,
			Volume:    1000,
		}
		p = closeP
	}
	return out
}

func TestIndicatorsAndRegimeClassification(t *testing.T) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	upCandles := genTrendCandles(230, 100.0, 0.9, base)
	upReg := ClassifyRegime(upCandles)
	if upReg.Regime != RegimeTrendingUp {
		t.Fatalf("uptrend Regime = %q, want TRENDING_UP (%+v)", upReg.Regime, upReg)
	}

	downCandles := genTrendCandles(230, 300.0, -0.9, base)
	downReg := ClassifyRegime(downCandles)
	if downReg.Regime != RegimeTrendingDown {
		t.Fatalf("downtrend Regime = %q, want TRENDING_DOWN (%+v)", downReg.Regime, downReg)
	}

	// Sideways oscillating range -> RANGING
	rangeCandles := make([]models.Candle, 120)
	for i := range rangeCandles {
		mid := 100.0 + math.Sin(float64(i)*0.7)*2.0
		rangeCandles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      mid - 0.3,
			High:      mid + 1.0,
			Low:       mid - 1.0,
			Close:     mid + 0.3,
			Volume:    1000,
		}
	}
	rangeReg := ClassifyRegime(rangeCandles)
	if rangeReg.Regime != RegimeRanging {
		t.Fatalf("range Regime = %q, want RANGING (%+v)", rangeReg.Regime, rangeReg)
	}

	// Sudden massive two-sided volatility spike at end -> HIGH_VOLATILITY
	volCandles := make([]models.Candle, len(rangeCandles))
	copy(volCandles, rangeCandles)
	for i := len(volCandles) - 6; i < len(volCandles); i++ {
		sign := 1.0
		if i%2 == 0 {
			sign = -1.0
		}
		volCandles[i].High = 100 + 25.0
		volCandles[i].Low = 100 - 25.0
		volCandles[i].Open = 100
		volCandles[i].Close = 100 + sign*12.0
	}
	volReg := ClassifyRegime(volCandles)
	if volReg.Regime != RegimeHighVolatility {
		t.Fatalf("volatility Regime = %q, want HIGH_VOLATILITY (%+v)", volReg.Regime, volReg)
	}

	rsiVal, ok := LatestRSI(upCandles, 14)
	if !ok || rsiVal <= 50 || rsiVal > 100 {
		t.Fatalf("LatestRSI = (%.2f, %v), want > 50", rsiVal, ok)
	}
	u, m, l := BollingerBands(rangeCandles, 20, 2.0)
	last := len(rangeCandles) - 1
	if math.IsNaN(u[last]) || !(u[last] > m[last] && m[last] > l[last]) {
		t.Fatalf("unexpected Bollinger Bands: upper=%v mid=%v lower=%v", u[last], m[last], l[last])
	}
}

func TestMacroFundamentalFilter(t *testing.T) {
	ctx := context.Background()
	nfpTime := time.Date(2026, 12, 4, 13, 30, 0, 0, time.UTC)
	events := []EconomicEvent{
		{Title: "US Non-Farm Payrolls (NFP)", Currency: "USD", Impact: "HIGH", EventTime: nfpTime},
	}

	base := nfpTime.Add(-240 * time.Hour)
	btcDown := genTrendCandles(240, 95000.0, -250.0, base)

	filter := NewMacroFundamentalFilter(events, btcDown)
	filter.MaxFundingRate = 0.001
	filter.FundingRates["ETHUSDT"] = 0.002

	gold := models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex}
	if ok, _ := filter.AllowTrade(ctx, gold, nfpTime.Add(-20*time.Minute)); ok {
		t.Fatalf("expected Forex/Gold blackout 20m before NFP")
	}
	if ok, _ := filter.AllowTrade(ctx, gold, nfpTime.Add(10*time.Minute)); ok {
		t.Fatalf("expected Forex/Gold blackout 10m after NFP")
	}
	if ok, reason := filter.AllowTrade(ctx, gold, nfpTime.Add(20*time.Minute)); !ok {
		t.Fatalf("expected Forex/Gold allowed 20m after NFP, got blocked: %s", reason)
	}

	sol := models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	btcNow := btcDown[len(btcDown)-1].OpenTime
	if ok, _ := filter.AllowSignal(ctx, sol, DirectionLong, btcNow); ok {
		t.Fatalf("expected altcoin LONG blocked while BTC is in strong TRENDING_DOWN")
	}
	if ok, reason := filter.AllowSignal(ctx, sol, DirectionShort, btcNow); !ok {
		t.Fatalf("expected altcoin SHORT allowed during BTC downtrend, got blocked: %s", reason)
	}

	eth := models.Symbol{ExchangePair: "ETHUSDT", AssetClass: models.AssetCrypto}
	if ok, _ := filter.AllowSignal(ctx, eth, DirectionLong, btcNow); ok {
		t.Fatalf("expected high positive funding rate to block ETHUSDT long")
	}
}

func TestStrategies_SyntheticEvaluation(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// 1. Trend OB/FVG pullback: bullish BOS + bearish OB/FVG tapped by last bullish candle.
	trendCandles := make([]models.Candle, 25)
	for i := 0; i < 20; i++ {
		trendCandles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      100 + float64(i)*0.2,
			High:      102 + float64(i)*0.2,
			Low:       99 + float64(i)*0.2,
			Close:     101 + float64(i)*0.2,
			Volume:    1000,
		}
	}
	paTrend := priceaction.Analysis{
		Bias: priceaction.DirectionBullish,
		ATR:  2.0,
		StructureEvents: []priceaction.StructureEvent{
			{Type: priceaction.StructureBOS, Direction: priceaction.DirectionBullish, Price: 105, Time: base.Add(18 * time.Hour), Index: 18},
		},
		OrderBlocks: []priceaction.OrderBlock{
			{Direction: priceaction.DirectionBullish, Top: 103.5, Bottom: 102.0, StartTime: base.Add(16 * time.Hour), Mitigated: false},
		},
	}
	trendCandles = append(trendCandles, models.Candle{
		Timeframe: "1h",
		OpenTime:  base.Add(24 * time.Hour),
		Open:      102.8,
		High:      104.6,
		Low:       102.4,
		Close:     104.2,
		Volume:    1500,
	})
	obStrat := &TrendOBFVGStrategy{}
	sig1 := obStrat.Evaluate(trendCandles, paTrend, RegimeTrendingUp)
	if sig1 == nil || sig1.Direction != DirectionLong || sig1.ExpectedRR < 2.5 {
		t.Fatalf("TrendOBFVGStrategy signal = %+v, want LONG with RR >= 2.5", sig1)
	}

	// 2. Liquidity sweep reversal in RANGING: sweep EQH at 110, close inside at 108.5, target EQL at 100 (>= 2.0R).
	rangeCandles := make([]models.Candle, 20)
	for i := range rangeCandles {
		rangeCandles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      104, High: 106, Low: 102, Close: 105, Volume: 1000,
		}
	}
	rangeCandles = append(rangeCandles, models.Candle{
		Timeframe: "1h",
		OpenTime:  base.Add(20 * time.Hour),
		Open:      109.2,
		High:      111.0,
		Low:       108.2,
		Close:     108.5,
		Volume:    1800,
	})
	paRange := priceaction.Analysis{
		ATR: 1.5,
		LiquidityLevels: []priceaction.LiquidityLevel{
			{Type: priceaction.LiquidityEQH, Price: 110.0, Touches: 2, Times: []time.Time{base.Add(5 * time.Hour), base.Add(12 * time.Hour)}},
			{Type: priceaction.LiquidityEQL, Price: 100.0, Touches: 2, Times: []time.Time{base.Add(8 * time.Hour), base.Add(15 * time.Hour)}},
		},
	}
	sweepStrat := &LiquiditySweepStrategy{}
	sig2 := sweepStrat.Evaluate(rangeCandles, paRange, RegimeRanging)
	if sig2 == nil || sig2.Direction != DirectionShort || sig2.ExpectedRR < 2.0 {
		t.Fatalf("LiquiditySweepStrategy signal = %+v, want SHORT with RR >= 2.0", sig2)
	}

	// 3. Breakout retest: bullish BOS with volume expansion followed by retest of broken level 105.
	brCandles := make([]models.Candle, 26)
	for i := 0; i < 25; i++ {
		brCandles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      103, High: 105, Low: 102, Close: 104, Volume: 1000,
		}
	}
	brCandles[22] = models.Candle{
		Timeframe: "1h", OpenTime: base.Add(22 * time.Hour),
		Open: 104, High: 108, Low: 103.8, Close: 107.5, Volume: 2500, // BOS volume expansion
	}
	brCandles[23] = models.Candle{
		Timeframe: "1h", OpenTime: base.Add(23 * time.Hour),
		Open: 107.5, High: 107.8, Low: 105.6, Close: 106.0, Volume: 1100,
	}
	brCandles[24] = models.Candle{
		Timeframe: "1h", OpenTime: base.Add(24 * time.Hour),
		Open: 106.0, High: 106.4, Low: 105.3, Close: 105.8, Volume: 1000,
	}
	brCandles[25] = models.Candle{
		Timeframe: "1h", OpenTime: base.Add(25 * time.Hour),
		Open: 105.4, High: 106.8, Low: 104.9, Close: 106.5, Volume: 1300, // Retest of 105 + bullish close
	}
	paBR := priceaction.Analysis{
		ATR: 1.5,
		StructureEvents: []priceaction.StructureEvent{
			{Type: priceaction.StructureBOS, Direction: priceaction.DirectionBullish, Price: 105.0, Time: base.Add(22 * time.Hour), Index: 22},
		},
	}
	brStrat := &BreakoutRetestStrategy{}
	sig3 := brStrat.Evaluate(brCandles, paBR, RegimeTrendingUp)
	if sig3 == nil || sig3.Direction != DirectionLong || sig3.ExpectedRR < 2.0 {
		t.Fatalf("BreakoutRetestStrategy signal = %+v, want LONG with RR >= 2.0", sig3)
	}

	// Low volume Z-score (< 1.0) must reject breakout_retest signal.
	lowVolCandles := make([]models.Candle, 26)
	for i := 0; i < 25; i++ {
		vol := 1000.0
		if i%2 == 0 {
			vol = 1400.0
		}
		lowVolCandles[i] = models.Candle{
			Timeframe: "1h", OpenTime: base.Add(time.Duration(i) * time.Hour),
			Open: 103, High: 105, Low: 102, Close: 104, Volume: vol,
		}
	}
	lowVolCandles[22] = models.Candle{
		Timeframe: "1h", OpenTime: base.Add(22 * time.Hour),
		Open: 104, High: 108, Low: 103.8, Close: 107.5, Volume: 1250, // below mean+std (Z < 1.0)
	}
	lowVolCandles[25] = brCandles[25]
	if z, hv := VolumeZScore(lowVolCandles, 22, 20); !hv || z >= 1.0 {
		t.Fatalf("expected lowVol breakout Z < 1.0, got %.2f (hv=%v)", z, hv)
	}
	if rejected := brStrat.Evaluate(lowVolCandles, paBR, RegimeTrendingUp); rejected != nil {
		t.Fatalf("expected breakout_retest rejected on low Volume Z-score, got %+v", rejected)
	}
}

func TestMTFConfluenceFundingAndConfidenceScoring(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	htfUp := genTrendCandles(80, 100.0, 1.2, base)
	for i := range htfUp {
		htfUp[i].Timeframe = "4h"
		htfUp[i].OpenTime = base.Add(time.Duration(i) * 4 * time.Hour)
	}
	htfCtx := EvaluateHTF(htfUp, "4h")
	if htfCtx.Bias != priceaction.DirectionBullish {
		t.Fatalf("HTF Bias = %q, want bullish", htfCtx.Bias)
	}

	ltfCandles := genTrendCandles(30, 190.0, 0.4, base)
	ltfCandles[len(ltfCandles)-1].Volume = 3200 // High Volume Z-score
	regUp := ClassifyRegime(ltfCandles)
	paUp := priceaction.Analysis{
		Bias: priceaction.DirectionBullish,
		ATR:  1.5,
		OrderBlocks: []priceaction.OrderBlock{
			{Direction: priceaction.DirectionBullish, Mitigated: false},
		},
		FVGs: []priceaction.FVG{
			{Direction: priceaction.DirectionBullish, Mitigated: false},
		},
	}

	sol := models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	sigLong := &CandidateSignal{
		StrategyID: "trend_ob_fvg",
		Regime:     RegimeTrendingUp,
		Direction:  DirectionLong,
		EntryPrice: 200,
		StopLoss:   195,
		TakeProfit: 215,
		ExpectedRR: 3.0,
		SignalTime: ltfCandles[len(ltfCandles)-1].OpenTime,
	}

	neutralFund := 0.0001
	ok, reason := ScoreAndValidate(sigLong, &TrendOBFVGStrategy{}, ltfCandles, paUp, regUp, EvalContext{
		Symbol:         sol,
		Timeframe:      "15m",
		HTF:            &htfCtx,
		FundingRate:    &neutralFund,
		HasFundingRate: true,
	})
	if !ok {
		t.Fatalf("expected aligned MTF LONG to pass, got %s", reason)
	}
	if sigLong.Confidence < 85 || sigLong.ConfidenceBreakdown == nil {
		t.Fatalf("expected high structured confidence >= 85, got %.1f (%+v)", sigLong.Confidence, sigLong.ConfidenceBreakdown)
	}

	// Excessively positive funding blocks LONG.
	crowdedFund := 0.0015
	sigCrowded := *sigLong
	sigCrowded.Reasons = nil
	if allowed, _ := ScoreAndValidate(&sigCrowded, &TrendOBFVGStrategy{}, ltfCandles, paUp, regUp, EvalContext{
		Symbol:         sol,
		Timeframe:      "15m",
		HTF:            &htfCtx,
		FundingRate:    &crowdedFund,
		HasFundingRate: true,
	}); allowed {
		t.Fatalf("expected crowded long funding >= 0.001 to block LONG")
	}

	// Counter-trend SHORT against bullish 4h HTF is blocked without HTF liquidity sweep...
	sigShort := &CandidateSignal{
		StrategyID: "liquidity_sweep_reversal",
		Regime:     RegimeRanging,
		Direction:  DirectionShort,
		EntryPrice: 200,
		StopLoss:   204,
		TakeProfit: 190,
		ExpectedRR: 2.5,
		SignalTime: ltfCandles[len(ltfCandles)-1].OpenTime,
	}
	paShort := priceaction.Analysis{Bias: priceaction.DirectionBearish, ATR: 1.5}
	if allowed, _ := ScoreAndValidate(sigShort, &LiquiditySweepStrategy{}, ltfCandles, paShort, RegimeResult{Regime: RegimeRanging, ADX: 15}, EvalContext{
		Symbol:    sol,
		Timeframe: "15m",
		HTF:       &htfCtx,
	}); allowed {
		t.Fatalf("expected counter-trend SHORT blocked when HTF has no upper sweep")
	}

	// ...but ALLOWED when HTF swept EQH/PDH liquidity pool and confidence >= 65.
	htfSwept := htfCtx
	htfSwept.SweptUpper = true
	htfSwept.SweepDetail = "HTF_EQH"
	sigShort2 := *sigShort
	sigShort2.Reasons = nil
	if allowed, reason2 := ScoreAndValidate(&sigShort2, &LiquiditySweepStrategy{}, ltfCandles, paShort, RegimeResult{Regime: RegimeRanging, ADX: 15}, EvalContext{
		Symbol:    sol,
		Timeframe: "15m",
		HTF:       &htfSwept,
	}); !allowed {
		t.Fatalf("expected counter-trend SHORT allowed after HTF upper sweep, got rejected: %s", reason2)
	}
}
