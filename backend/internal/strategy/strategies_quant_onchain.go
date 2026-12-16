package strategy

import (
	"fmt"
	"math"
	"strings"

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
