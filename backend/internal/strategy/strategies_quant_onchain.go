package strategy

import (
	"fmt"
	"math"
	"strings"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

// 8. volatility_regime_break — ATR(14) percentile + ADX(14) expansion breakout.
type VolatilityRegimeBreakStrategy struct{}

func (s *VolatilityRegimeBreakStrategy) ID() string   { return "volatility_regime_break" }
func (s *VolatilityRegimeBreakStrategy) Name() string { return "Volatility Regime & ADX Expansion" }
func (s *VolatilityRegimeBreakStrategy) NameFA() string {
	return "شکست رژیم نوسان (ATR Percentile + ADX)"
}
func (s *VolatilityRegimeBreakStrategy) Category() StrategyCategory { return CategoryQuantitative }
func (s *VolatilityRegimeBreakStrategy) DescriptionFA() string {
	return "جهش صدک نوسان ATR(14) همراه با قدرت روند ADX(14) را ترکیب می‌کند تا ورودهای دقیق در فاز آغاز انبساط جهت‌دار را ثبت کند."
}
func (s *VolatilityRegimeBreakStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeHighVolatility}
}

func (s *VolatilityRegimeBreakStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 35)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای محاسبه دقیق ADX(14) و صدک ATR کافی نیست.")
	}

	n := len(candles)
	last := candles[n-1]
	prev := candles[n-2]

	atrSeries := ATRSeries(candles, 14)
	latestATR := atrSeries[n-1]
	if math.IsNaN(latestATR) || latestATR <= 0 {
		return neutralVote(s, regime, 0, "مقدار ATR(14) نامعتبر است.")
	}
	atrPct := trailingPercentile(atrSeries, 100)

	adx, plusDI, minusDI, adxOK := LatestADX(candles, 14)
	if !adxOK {
		return neutralVote(s, regime, 0, "محاسبه ADX(14) به داده بیشتری نیاز دارد.")
	}

	// Avoid buying/selling into directionless blow-off climax spikes.
	if atrPct >= 97.0 && adx < 25.0 {
		return neutralVote(s, regime, 30, fmt.Sprintf("نوسان در اوج افراطی (صدک ATR=%.0f%%) ولی ADX=%.1f ضعیف است؛ ریسک بازگشت ناگهانی.", atrPct, adx))
	}

	ema20 := EMACloses(candles, 20)
	e20 := ema20[n-1]
	body := math.Abs(last.Close - last.Open)
	volZ, hasVol := LatestVolumeZScore(candles, 20)

	bullBreak := plusDI > minusDI && adx >= 22.0 && atrPct >= 55.0 &&
		(last.Close > prev.High || (!math.IsNaN(e20) && last.Close > e20 && last.Close > last.Open && body >= 0.55*latestATR))
	bearBreak := minusDI > plusDI && adx >= 22.0 && atrPct >= 55.0 &&
		(last.Close < prev.Low || (!math.IsNaN(e20) && last.Close < e20 && last.Close < last.Open && body >= 0.55*latestATR))

	if bullBreak {
		conf := 72.0 + math.Min(10.0, (adx-22.0)*0.6)
		if hasVol && volZ >= 1.0 {
			conf += 6.0
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, entry-1.5*latestATR, latestATR, 0.8, 2.2, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp,
			fmt.Sprintf("انبساط نوسان صعودی تایید شد: ADX=%.1f (+DI=%.1f > -DI=%.1f) و صدک ATR=%.0f%%.", adx, plusDI, minusDI, atrPct))
	}

	if bearBreak {
		conf := 72.0 + math.Min(10.0, (adx-22.0)*0.6)
		if hasVol && volZ >= 1.0 {
			conf += 6.0
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, entry+1.5*latestATR, latestATR, 0.8, 2.2, SignalShort)
		tp := targetFromRisk(entry, sl, 2.0, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			fmt.Sprintf("انبساط نوسان نزولی تایید شد: ADX=%.1f (-DI=%.1f > +DI=%.1f) و صدک ATR=%.0f%%.", adx, minusDI, plusDI, atrPct))
	}

	return neutralVote(s, regime, 42, fmt.Sprintf("شرایط شکست کمی برقرار نیست (ADX=%.1f، صدک ATR=%.0f%%).", adx, atrPct))
}

// 9. market_structure_ob_fvg — BOS + unmitigated Order Block / Fair Value Gap pullback.
type MarketStructureOBFVGStrategy struct{}

func (s *MarketStructureOBFVGStrategy) ID() string   { return "market_structure_ob_fvg" }
func (s *MarketStructureOBFVGStrategy) Name() string { return "Market Structure OB & FVG" }
func (s *MarketStructureOBFVGStrategy) NameFA() string {
	return "ساختار بازار و اردر بلاک / FVG"
}
func (s *MarketStructureOBFVGStrategy) Category() StrategyCategory { return CategoryQuantitative }
func (s *MarketStructureOBFVGStrategy) DescriptionFA() string {
	return "پس از شکست ساختار (BOS) و تایید هم‌جهتی تایم بالاتر، پولبک قیمت به نواحی بکر اردر بلاک (OB) یا شکاف ارزش منصفانه (FVG) را شکار می‌کند."
}
func (s *MarketStructureOBFVGStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown}
}

func (s *MarketStructureOBFVGStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 20)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای تحلیل ساختار بازار و OB/FVG کافی نیست.")
	}

	paVal := snapshotPA(snapshot, pa)
	if !PluggableRegimeAllowed(s, regime) {
		return neutralVote(s, regime, 35, fmt.Sprintf("رژیم فعلی (%s) برای ورود رونددار ساختار OB/FVG بهینه نیست.", regime))
	}

	// Leverage the proven TrendOBFVGStrategy core zone detector so logic is never duplicated.
	core := &TrendOBFVGStrategy{}
	sig := core.Evaluate(candles, paVal, regime)
	if sig == nil {
		return neutralVote(s, regime, 45, "در حال حاضر هم‌زمانی BOS هم‌جهت با پولبک به اردر بلاک یا FVG بکر وجود ندارد.")
	}

	conf := 76.0
	mtfNote := ""
	if len(snapshot.HTFCandles) >= 10 {
		htf := EvaluateHTF(snapshot.HTFCandles, snapshot.HTFTimeframe)
		aligned, sweptCounter, allowed, mtfReason := CheckMTFConfluence(sig.Direction, &htf)
		if !allowed {
			return neutralVote(s, regime, 30, fmt.Sprintf("پولبک OB/FVG شناسایی شد اما خلاف جهت تایم بالا رد گردید (%s).", mtfReason))
		}
		if aligned {
			conf += 10.0
			mtfNote = fmt.Sprintf(" با هم‌راستایی تایم %s", htf.Timeframe)
		} else if sweptCounter {
			conf += 4.0
			mtfNote = fmt.Sprintf(" پس از جمع‌آوری نقدینگی در تایم %s", htf.Timeframe)
		}
	}

	voteDir := SignalLong
	dirFA := "صعودی"
	if sig.Direction == DirectionShort {
		voteDir = SignalShort
		dirFA = "نزولی"
	}

	zoneLabel := "Order Block / FVG"
	if len(sig.Reasons) >= 3 {
		zoneLabel = strings.TrimPrefix(sig.Reasons[2], "pullback=")
	}
	return directionalVote(s, regime, voteDir, conf, sig.EntryPrice, sig.StopLoss, sig.TakeProfit,
		fmt.Sprintf("شکست ساختار (BOS) %s و پولبک دقیق به ناحیه بکر %s%s (R:R %.1f).", dirFA, zoneLabel, mtfNote, sig.ExpectedRR))
}

// 10. funding_oi_sentiment — Crypto Funding Rate, Open Interest & Order Book imbalance.
type FundingOISentimentStrategy struct{}

func (s *FundingOISentimentStrategy) ID() string   { return "funding_oi_sentiment" }
func (s *FundingOISentimentStrategy) Name() string { return "Funding, OI & OrderBook Sentiment" }
func (s *FundingOISentimentStrategy) NameFA() string {
	return "احساسات مشتقات (فاندینگ، OI و دفتر سفارش)"
}
func (s *FundingOISentimentStrategy) Category() StrategyCategory { return CategoryOnChain }
func (s *FundingOISentimentStrategy) DescriptionFA() string {
	return "نرخ تامین مالی فیوچرز (Funding Rate)، قراردادهای باز (Open Interest) و عدم تعادل دفتر سفارش اسپات را برای کشف ازدحام معامله‌گران و جریان پول رمزارز بررسی می‌کند."
}
func (s *FundingOISentimentStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging, RegimeHighVolatility}
}

func (s *FundingOISentimentStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	if snapshot == nil || snapshot.Symbol.AssetClass != models.AssetCrypto {
		return neutralVote(s, regime, 0, "داده‌های فاندینگ ریت، Open Interest و دفتر سفارش صرافی مخصوص بازار رمزارزهاست و در فارکس/طلا کاربرد ندارد.")
	}

	hasFunding := snapshot.FundingRate != nil
	hasOI := snapshot.OpenInterest != nil && *snapshot.OpenInterest > 0
	hasOB := snapshot.OrderBookImbalance != nil
	if !hasFunding && !hasOI && !hasOB {
		return neutralVote(s, regime, 0, "داده‌های مشتقات (Funding Rate / Open Interest / Order Book) در حال حاضر در دسترس نیستند.")
	}

	candles, ok := snapshotCandles(snapshot, 10)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای محاسبه نوسان و حدود حد ضرر کافی نیست.")
	}

	n := len(candles)
	last := candles[n-1]
	atr := snapshotATR(candles, snapshotPA(snapshot, pa))

	lookIdx := n - 6
	if lookIdx < 0 {
		lookIdx = 0
	}
	priceUp := last.Close > candles[lookIdx].Close
	priceDown := last.Close < candles[lookIdx].Close

	score := 0.0
	var notes []string

	if hasFunding {
		rate := *snapshot.FundingRate
		pct := rate * 100.0
		switch {
		case rate >= 0.0008:
			// Crowded longs -> high squeeze risk down.
			score -= 1.75
			notes = append(notes, fmt.Sprintf("فاندینگ بسیار مثبت (+%.4f%%، ازدحام لانگ‌ها)", pct))
		case rate <= -0.0005:
			// Crowded shorts -> short squeeze upside potential.
			score += 1.75
			notes = append(notes, fmt.Sprintf("فاندینگ منفی (%.4f%%، پتانسیل شورت‌اسکوئیز)", pct))
		case rate > 0 && rate < ElevatedLongFunding && priceUp:
			score += 0.5
			notes = append(notes, fmt.Sprintf("فاندینگ متعادل (+%.4f%%)", pct))
		case rate < 0 && rate > -0.0005 && priceDown:
			score -= 0.5
			notes = append(notes, fmt.Sprintf("فاندینگ متمایل به منفی (%.4f%%)", pct))
		default:
			notes = append(notes, fmt.Sprintf("فاندینگ خنثی (%.4f%%)", pct))
		}
	}

	if hasOB {
		imb := *snapshot.OrderBookImbalance
		switch {
		case imb >= 0.20:
			score += 1.5
			notes = append(notes, fmt.Sprintf("تقاضای غالب در دفتر سفارش (عدم تعادل +%.2f)", imb))
		case imb <= -0.20:
			score -= 1.5
			notes = append(notes, fmt.Sprintf("فشار عرضه در دفتر سفارش (عدم تعادل %.2f)", imb))
		default:
			notes = append(notes, fmt.Sprintf("تعادل نسبی دفتر سفارش (%.2f)", imb))
		}
	}

	if hasOI {
		oi := *snapshot.OpenInterest
		if score > 0 && priceUp {
			score += 0.5
		} else if score < 0 && priceDown {
			score -= 0.5
		}
		notes = append(notes, fmt.Sprintf("حجم قراردادهای باز OI=%.0f", oi))
	}

	detail := strings.Join(notes, "؛ ")
	if score >= 1.5 {
		conf := adjustRegimeConfidence(s, regime, 66.0+math.Min(18.0, (score-1.5)*8.0))
		entry := last.Close
		sl := boundedSL(entry, entry-1.5*atr, atr, 0.8, 2.2, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, "سیگنال صعودی مشتقات: "+detail)
	}

	if score <= -1.5 {
		conf := adjustRegimeConfidence(s, regime, 66.0+math.Min(18.0, (-score-1.5)*8.0))
		entry := last.Close
		sl := boundedSL(entry, entry+1.5*atr, atr, 0.8, 2.2, SignalShort)
		tp := targetFromRisk(entry, sl, 2.0, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, "سیگنال نزولی مشتقات: "+detail)
	}

	return neutralVote(s, regime, 46, "برآیند احساسات مشتقات متعادل یا متناقض است: "+detail)
}

// 13. onchain_activity_spike — Crypto institutional accumulation/distribution via Volume Z-Score >= 2.0,
// Open Interest participation, and CoinGecko 24h Volume/MarketCap turnover velocity.
type OnChainActivitySpikeStrategy struct{}

func (s *OnChainActivitySpikeStrategy) ID() string   { return "onchain_activity_spike" }
func (s *OnChainActivitySpikeStrategy) Name() string { return "On-Chain & Volume Velocity Spike" }
func (s *OnChainActivitySpikeStrategy) NameFA() string {
	return "جهش فعالیت آن‌چین و سرعت گردش حجم"
}
func (s *OnChainActivitySpikeStrategy) Category() StrategyCategory { return CategoryOnChain }
func (s *OnChainActivitySpikeStrategy) DescriptionFA() string {
	return "جهش غیرعادی حجم معاملات (Z-Score >= 2.0)، قراردادهای باز (Open Interest) و نسبت گردش ۲۴ ساعته حجم به ارزش بازار (Volume/MCap) را برای تشخیص انباشت یا توزیع نهادی تحلیل می‌کند."
}
func (s *OnChainActivitySpikeStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeHighVolatility, RegimeRanging}
}

func (s *OnChainActivitySpikeStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	if snapshot == nil || snapshot.Symbol.AssetClass != models.AssetCrypto {
		return neutralVote(s, regime, 0, "شاخص‌های آن‌چین و سرعت گردش ارزش بازار تنها برای بازار رمزارزها فعال است.")
	}
	candles, ok := snapshotCandles(snapshot, 25)
	if !ok {
		return neutralVote(s, regime, 0, "داده کندلی کافی برای محاسبه Z-Score جهش فعالیت موجود نیست.")
	}

	volZ, hasVolZ := LatestVolumeZScore(candles, 20)
	if !hasVolZ {
		return neutralVote(s, regime, 25, "داده حجم معاملات برای پایش جهش آن‌چین/بازار صفر یا ناموجود است.")
	}

	hasOI := snapshot.OpenInterest != nil && *snapshot.OpenInterest > 0
	hasTurnover := snapshot.VolumeMarketCapRatio != nil && *snapshot.VolumeMarketCapRatio > 0
	turnover := 0.0
	if hasTurnover {
		turnover = *snapshot.VolumeMarketCapRatio
	}

	notes := []string{fmt.Sprintf("Vol Z=%.2f", volZ)}
	if hasTurnover {
		notes = append(notes, fmt.Sprintf("Turnover=%.1f%%", turnover*100.0))
	}
	if hasOI {
		notes = append(notes, fmt.Sprintf("OI=%.0f", *snapshot.OpenInterest))
	}
	detail := strings.Join(notes, " | ")

	if volZ < 2.0 {
		return neutralVote(s, regime, 40, "جهش فعالیت غیرعادی (Vol Z >= 2.0) ثبت نشده است ("+detail+").")
	}

	n := len(candles)
	last := candles[n-1]
	rng := last.High - last.Low
	closePos := 0.5
	if rng > 0 {
		closePos = (last.Close - last.Low) / rng
	}
	delta3 := last.Close - candles[n-4].Close

	accum := (last.Close > last.Open && closePos >= 0.55) || (closePos >= 0.72 && delta3 >= 0)
	distrib := (last.Close < last.Open && closePos <= 0.45) || (closePos <= 0.28 && delta3 <= 0)

	if !accum && !distrib {
		return neutralVote(s, regime, 46, "جهش حجم معاملاتی دیده شد اما جهت انباشت یا توزیع نهادی قاطع نیست ("+detail+").")
	}

	conf := 64.0 + math.Min(14.0, (volZ-2.0)*6.0)
	if hasOI {
		conf += 6.0
	}
	if hasTurnover && turnover >= 0.08 {
		conf += 8.0
	} else if hasTurnover && turnover >= 0.04 {
		conf += 4.0
	}
	if snapshot.OrderBookImbalance != nil {
		imb := *snapshot.OrderBookImbalance
		if (accum && imb >= 0.15) || (distrib && imb <= -0.15) {
			conf += 4.0
		}
	}
	conf = adjustRegimeConfidence(s, regime, conf)

	paVal := snapshotPA(snapshot, pa)
	atr := snapshotATR(candles, paVal)
	entry := last.Close

	if accum {
		sl := boundedSL(entry, last.Low-0.4*atr, atr, 1.0, 2.5, SignalLong)
		tp := targetFromRisk(entry, sl, 2.2, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, "سیگنال انباشت نهادی و جهش فعالیت آن‌چین ("+detail+")")
	}

	sl := boundedSL(entry, last.High+0.4*atr, atr, 1.0, 2.5, SignalShort)
	tp := targetFromRisk(entry, sl, 2.2, SignalShort)
	return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, "سیگنال توزیع نهادی و جهش فعالیت آن‌چین ("+detail+")")
}

// 14. momentum_factor — Quantitative 12-hour risk-adjusted return (Return_12h / ATR) and strength rank.
type MomentumFactorStrategy struct{}

func (s *MomentumFactorStrategy) ID() string   { return "momentum_factor" }
func (s *MomentumFactorStrategy) Name() string { return "12h Risk-Adjusted Momentum Factor" }
func (s *MomentumFactorStrategy) NameFA() string {
	return "فاکتور مومنتوم تعدیل‌شده به ریسک (۱۲ ساعته)"
}
func (s *MomentumFactorStrategy) Category() StrategyCategory { return CategoryQuantitative }
func (s *MomentumFactorStrategy) DescriptionFA() string {
	return "بازده ۱۲ ساعته قیمت را تقسیم بر ATR(14) محاسبه کرده و رتبه قدرت جهت‌دار مومنتوم تعدیل‌شده به ریسک را برای شکار امواج پرقدرت می‌سنجد."
}
func (s *MomentumFactorStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeHighVolatility}
}

func (s *MomentumFactorStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	if snapshot == nil {
		return neutralVote(s, regime, 0, "اسنپ‌شات بازار برای محاسبه فاکتور مومنتوم موجود نیست.")
	}
	tfDur := TimeframeDuration(snapshot.Timeframe)
	if tfDur <= 0 {
		tfDur = time.Hour
	}
	bars12h := int(math.Round(float64(12*time.Hour) / float64(tfDur)))
	if bars12h < 1 {
		bars12h = 1
	}

	minBars := bars12h + 15
	if minBars < 22 {
		minBars = 22
	}
	candles, ok := snapshotCandles(snapshot, minBars)
	if !ok {
		return neutralVote(s, regime, 0, fmt.Sprintf("برای محاسبه بازده ۱۲ ساعته (%d کندل) به حداقل %d کندل نیاز است.", bars12h, minBars))
	}

	atrSeries := ATRSeries(candles, 14)
	n := len(candles)
	atr := atrSeries[n-1]
	if math.IsNaN(atr) || atr <= 0 {
		return neutralVote(s, regime, 25, "مقدار ATR(14) برای نرمال‌سازی بازده ۱۲ ساعته معتبر نیست.")
	}

	baseClose := candles[n-1-bars12h].Close
	lastClose := candles[n-1].Close
	if baseClose <= 0 {
		return neutralVote(s, regime, 20, "قیمت مرجع ۱۲ ساعته نامعتبر است.")
	}

	ret12h := lastClose - baseClose
	riskAdj := ret12h / atr
	absScore := math.Abs(riskAdj)

	// Rank current |Return_12h / ATR| against trailing history.
	totalComp, belowOrEq := 0, 0
	for i := bars12h + 14; i < n-1; i++ {
		if math.IsNaN(atrSeries[i]) || atrSeries[i] <= 0 {
			continue
		}
		histScore := math.Abs((candles[i].Close - candles[i-bars12h].Close) / atrSeries[i])
		totalComp++
		if histScore <= absScore {
			belowOrEq++
		}
	}
	rankPct := 50.0
	if totalComp > 0 {
		rankPct = float64(belowOrEq) / float64(totalComp) * 100.0
	}

	if absScore < 1.5 {
		return neutralVote(s, regime, 42, fmt.Sprintf(
			"مومنتوم تعدیل‌شده به ریسک ۱۲ ساعته (%.2f ATR، رتبه %.0f%%) کمتر از آستانه قدرت جهت‌دار ۱.۵ است.",
			riskAdj, rankPct,
		))
	}

	strengthTier := "متوسط رو به بالا"
	switch {
	case absScore >= 3.5:
		strengthTier = "بسیار قوی"
	case absScore >= 2.2:
		strengthTier = "قوی"
	}

	pctChange := (ret12h / baseClose) * 100.0
	conf := adjustRegimeConfidence(s, regime, 64.0+math.Min(26.0, (absScore-1.5)*7.5+rankPct*0.08))
	entry := lastClose

	if riskAdj > 0 {
		sl := boundedSL(entry, entry-1.5*atr, atr, 1.0, 2.2, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, fmt.Sprintf(
			"فاکتور مومنتوم صعودی %s: بازده ۱۲ ساعته %+.2f%% معادل %+.2f ATR (رتبه تاریخی %.0f%%).",
			strengthTier, pctChange, riskAdj, rankPct,
		))
	}

	sl := boundedSL(entry, entry+1.5*atr, atr, 1.0, 2.2, SignalShort)
	tp := targetFromRisk(entry, sl, 2.0, SignalShort)
	return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, fmt.Sprintf(
		"فاکتور مومنتوم نزولی %s: بازده ۱۲ ساعته %+.2f%% معادل %+.2f ATR (رتبه تاریخی %.0f%%).",
		strengthTier, pctChange, riskAdj, rankPct,
	))
}

// 15. correlation_breakdown — Rolling 20-bar Pearson correlation breakdown against BTCUSDT (crypto)
// or EURUSD=X (Forex/Gold), signaling when correlation drops from > 0.7 to < 0.25.
type CorrelationBreakdownStrategy struct{}

func (s *CorrelationBreakdownStrategy) ID() string   { return "correlation_breakdown" }
func (s *CorrelationBreakdownStrategy) Name() string { return "Rolling Pearson Correlation Breakdown" }
func (s *CorrelationBreakdownStrategy) NameFA() string {
	return "شکست همبستگی پیرسون (۲۰ کندلی)"
}
func (s *CorrelationBreakdownStrategy) Category() StrategyCategory { return CategoryQuantitative }
func (s *CorrelationBreakdownStrategy) DescriptionFA() string {
	return "همبستگی غلتان ۲۰ کندلی دارایی با شاخص مرجع (BTCUSDT برای کریپتو و EURUSD=X برای فارکس/طلا) را می‌سنجد و در سقوط همبستگی از بالای ۰.۷ به زیر ۰.۲۵، حرکت مستقل جدید را شکار می‌کند."
}
func (s *CorrelationBreakdownStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging, RegimeHighVolatility}
}

func (s *CorrelationBreakdownStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 42)
	if !ok {
		return neutralVote(s, regime, 0, "داده کافی (حداقل ۴۲ کندل) برای محاسبه همبستگی غلتان ۲۰ کندلی موجود نیست.")
	}

	pair := strings.ToUpper(snapshot.Symbol.ExchangePair)
	var bench []models.Candle
	benchName := ""
	if snapshot.Symbol.AssetClass == models.AssetCrypto {
		if pair == "BTCUSDT" {
			return neutralVote(s, regime, 35, "نماد جاری خود بیت‌کوین (BTCUSDT) است و شکست همبستگی نسبت به مرجع برای آن تعریف نمی‌شود.")
		}
		bench = snapshot.BTCCandles
		benchName = "BTCUSDT"
	} else {
		if pair == "EURUSD=X" {
			return neutralVote(s, regime, 35, "نماد جاری خود EURUSD=X است و برای تشخیص شکست همبستگی به دارایی مرجع مجزا نیاز دارد.")
		}
		bench = snapshot.EURCandles
		benchName = "EURUSD=X"
	}

	if len(bench) < 42 {
		return neutralVote(s, regime, 25, fmt.Sprintf("داده شاخص مرجع (%s) برای سنجش همبستگی ۲۰ کندلی کافی نیست.", benchName))
	}

	rA, rB := AlignedReturnPairs(candles, bench)
	m := len(rA)
	if m < 40 {
		return neutralVote(s, regime, 28, fmt.Sprintf("تعداد بازده‌های هم‌زمان‌شده با %s برای دو پنجره ۲۰ کندلی کافی نیست (%d بازده).", benchName, m))
	}

	currCorr, okCurr := PearsonCorrelation(rA[m-20:m], rB[m-20:m])
	if !okCurr {
		return neutralVote(s, regime, 25, "واریانس بازده در پنجره ۲۰ کندلی اخیر برای محاسبه همبستگی پیرسون کافی نیست.")
	}

	// Scan disjoint prior 20-return windows to detect whether high correlation (> 0.7) preceded this decoupling.
	priorMaxCorr := -2.0
	hasPrior := false
	scanStart := 20
	if m-45 > scanStart {
		scanStart = m - 45
	}
	for end := scanStart; end <= m-20; end++ {
		c, okP := PearsonCorrelation(rA[end-20:end], rB[end-20:end])
		if okP && (!hasPrior || c > priorMaxCorr) {
			priorMaxCorr = c
			hasPrior = true
		}
	}
	if !hasPrior {
		return neutralVote(s, regime, 25, "محاسبه همبستگی قبلی با شاخص مرجع امکان‌پذیر نبود.")
	}

	if !(priorMaxCorr > 0.70 && currCorr < 0.25) {
		return neutralVote(s, regime, 42, fmt.Sprintf(
			"همبستگی ۲۰ کندلی با %s اکنون %.2f (اوج قبلی %.2f) است؛ شرط شکست از >۰.۷۰ به <۰.۲۵ رخ نداده است.",
			benchName, currCorr, priorMaxCorr,
		))
	}

	paVal := snapshotPA(snapshot, pa)
	atr := snapshotATR(candles, paVal)
	n := len(candles)
	last := candles[n-1]
	lookback := 15
	if lookback >= n {
		lookback = n - 1
	}
	move := last.Close - candles[n-1-lookback].Close
	ema20Series := EMACloses(candles, 20)
	e20 := ema20Series[n-1]

	conf := adjustRegimeConfidence(s, regime, 68.0+math.Min(20.0, (priorMaxCorr-currCorr)*18.0))
	entry := last.Close

	if move >= 0.75*atr && (math.IsNaN(e20) || last.Close > e20) {
		sl := boundedSL(entry, entry-1.5*atr, atr, 1.0, 2.5, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, fmt.Sprintf(
			"شکست همبستگی با %s (سقوط از %.2f به %.2f) همراه با حرکت صعودی مستقل قیمت (+%.2f ATR).",
			benchName, priorMaxCorr, currCorr, move/atr,
		))
	}

	if move <= -0.75*atr && (math.IsNaN(e20) || last.Close < e20) {
		sl := boundedSL(entry, entry+1.5*atr, atr, 1.0, 2.5, SignalShort)
		tp := targetFromRisk(entry, sl, 2.0, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, fmt.Sprintf(
			"شکست همبستگی با %s (سقوط از %.2f به %.2f) همراه با فشار نزولی مستقل قیمت (%.2f ATR).",
			benchName, priorMaxCorr, currCorr, move/atr,
		))
	}

	return neutralVote(s, regime, 48, fmt.Sprintf(
		"همبستگی با %s از %.2f به %.2f سقوط کرده اما حرکت مستقل جهت‌دار هنوز شکل نگرفته است.",
		benchName, priorMaxCorr, currCorr,
	))
}

// 16. zscore_mean_reversion — Pure statistical Z-Score (Close - SMA(20)) / StdDev(20) mean reversion,
// strictly gated to ranging / low-volatility regimes.
type ZScoreMeanReversionStrategy struct{}

func (s *ZScoreMeanReversionStrategy) ID() string   { return "zscore_mean_reversion" }
func (s *ZScoreMeanReversionStrategy) Name() string { return "Statistical Z-Score Mean Reversion (20)" }
func (s *ZScoreMeanReversionStrategy) NameFA() string {
	return "بازگشت آماری به میانگین (Z-Score 20)"
}
func (s *ZScoreMeanReversionStrategy) Category() StrategyCategory { return CategoryQuantitative }
func (s *ZScoreMeanReversionStrategy) DescriptionFA() string {
	return "فاصله انحراف معیار قیمت از میانگین متحرک ۲۰ کندلی را می‌سنجد و در رژیم رنج و کم‌نوسان، رسیدن Z-Score به نواحی افراطی (<= -2.0 یا >= +2.0) را به سمت میانگین معامله می‌کند."
}
func (s *ZScoreMeanReversionStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeRanging}
}

func (s *ZScoreMeanReversionStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 25)
	if !ok {
		return neutralVote(s, regime, 0, "داده کافی (حداقل ۲۵ کندل) برای محاسبه Z-Score بیست کندلی موجود نیست.")
	}

	atrSeries := ATRSeries(candles, 14)
	atrPct := trailingPercentile(atrSeries, 100)
	if regime != RegimeRanging {
		return neutralVote(s, regime, 32, fmt.Sprintf(
			"استراتژی Z-Score به رژیم رنج/کم‌نوسان محدود است؛ رژیم فعلی (%s) برای بازگشت به میانگین مناسب نیست.",
			regime,
		))
	}
	n := len(candles)
	if !math.IsNaN(atrSeries[n-1]) && atrPct >= 60.0 {
		return neutralVote(s, regime, 35, fmt.Sprintf(
			"نوسان بازار در محدوده بالا است (صدک ATR=%.0f%% >= ۶۰%%)؛ ورود بازگشت به میانگین Z-Score فیلتر شد.",
			atrPct,
		))
	}

	sma, stdDev, okStats := SMAStdDev(candles, 20)
	if !okStats || stdDev <= 0 {
		return neutralVote(s, regime, 25, "انحراف معیار ۲۰ کندلی صفر است و Z-Score قابل اتکا نیست.")
	}

	last := candles[n-1]
	z := (last.Close - sma) / stdDev
	paVal := snapshotPA(snapshot, pa)
	atr := snapshotATR(candles, paVal)

	if z <= -2.0 {
		conf := adjustRegimeConfidence(s, regime, 68.0+math.Min(22.0, (math.Abs(z)-2.0)*12.0))
		entry := last.Close
		sl := boundedSL(entry, entry-math.Max(1.0*stdDev, 0.9*atr), atr, 0.8, 2.0, SignalLong)
		tp := sma
		if entry-sl > 0 && (tp-entry)/(entry-sl) < 2.0 {
			tp = targetFromRisk(entry, sl, 2.0, SignalLong)
		}
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, fmt.Sprintf(
			"انحراف افراطی منفی Z-Score=%.2f (<= -2.0) نسبت به SMA(20)=%.4g در رژیم رنج (صدک ATR=%.0f%%).",
			z, sma, atrPct,
		))
	}

	if z >= 2.0 {
		conf := adjustRegimeConfidence(s, regime, 68.0+math.Min(22.0, (math.Abs(z)-2.0)*12.0))
		entry := last.Close
		sl := boundedSL(entry, entry+math.Max(1.0*stdDev, 0.9*atr), atr, 0.8, 2.0, SignalShort)
		tp := sma
		if sl-entry > 0 && (entry-tp)/(sl-entry) < 2.0 {
			tp = targetFromRisk(entry, sl, 2.0, SignalShort)
		}
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, fmt.Sprintf(
			"انحراف افراطی مثبت Z-Score=+%.2f (>= +2.0) نسبت به SMA(20)=%.4g در رژیم رنج (صدک ATR=%.0f%%).",
			z, sma, atrPct,
		))
	}

	return neutralVote(s, regime, 44, fmt.Sprintf(
		"آمار Z-Score(20)=%.2f در محدوده نرمال نسبت به میانگین %.4g است و به حد افراطی ۲± نرسیده است.",
		z, sma,
	))
}
