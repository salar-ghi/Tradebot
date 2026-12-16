package strategy

import (
	"fmt"
	"math"

	"tradebot/internal/data"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

// 1. ema_cross — EMA 20 / 50 / 200 trend cross and alignment strategy.
type EMACrossStrategy struct{}

func (s *EMACrossStrategy) ID() string   { return "ema_cross" }
func (s *EMACrossStrategy) Name() string { return "EMA Triple Cross (20/50/200)" }
func (s *EMACrossStrategy) NameFA() string {
	return "تقاطع میانگین‌های متحرک (EMA 20/50/200)"
}
func (s *EMACrossStrategy) Category() StrategyCategory { return CategoryTechnical }
func (s *EMACrossStrategy) DescriptionFA() string {
	return "تقاطع و هم‌راستایی میانگین‌های متحرک نمایی ۲۰، ۵۰ و ۲۰۰ را برای شناسایی آغاز روند جدید و تایید مومنتوم میانی ارزیابی می‌کند."
}
func (s *EMACrossStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging}
}

func (s *EMACrossStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 52)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای محاسبه EMA(50) کافی نیست (حداقل ۵۲ کندل نیاز است).")
	}

	n := len(candles)
	last := candles[n-1]
	ema20 := EMACloses(candles, 20)
	ema50 := EMACloses(candles, 50)
	ema200 := EMACloses(candles, 200)

	e20, e50 := ema20[n-1], ema50[n-1]
	if math.IsNaN(e20) || math.IsNaN(e50) {
		return neutralVote(s, regime, 0, "مقادیر میانگین متحرک ۲۰ و ۵۰ هنوز کامل نشده‌اند.")
	}
	has200 := !math.IsNaN(ema200[n-1]) && ema200[n-1] > 0
	e200 := ema200[n-1]

	// Check for fresh EMA20/EMA50 cross within trailing 3 bars.
	recentBullCross, recentBearCross := false, false
	lookStart := n - 3
	if lookStart < 1 {
		lookStart = 1
	}
	for i := lookStart; i < n; i++ {
		if math.IsNaN(ema20[i-1]) || math.IsNaN(ema50[i-1]) {
			continue
		}
		if ema20[i] > ema50[i] && ema20[i-1] <= ema50[i-1] {
			recentBullCross = true
		}
		if ema20[i] < ema50[i] && ema20[i-1] >= ema50[i-1] {
			recentBearCross = true
		}
	}

	atr := snapshotATR(candles, snapshotPA(snapshot, pa))
	rising20 := n >= 4 && !math.IsNaN(ema20[n-4]) && e20 > ema20[n-4]
	falling20 := n >= 4 && !math.IsNaN(ema20[n-4]) && e20 < ema20[n-4]

	bullMacroOK := !has200 || last.Close > e200
	bearMacroOK := !has200 || last.Close < e200

	if e20 > e50 && last.Close > e20 && (recentBullCross || (rising20 && bullMacroOK)) {
		conf := 68.0
		reason := fmt.Sprintf("EMA20 (%.4g) بالاتر از EMA50 (%.4g) و قیمت بالای هر دو قرار دارد", e20, e50)
		if recentBullCross {
			conf += 8.0
			reason = fmt.Sprintf("تقاطع صعودی تازه EMA20 به بالای EMA50 (%.4g > %.4g) ثبت شده است", e20, e50)
		}
		if has200 && last.Close > e200 && e50 > e200 {
			conf += 8.0
			reason += "؛ هم‌راستایی کامل بالای EMA200"
		} else if has200 && last.Close <= e200 {
			conf -= 10.0
			reason += "؛ اما قیمت هنوز زیر EMA200 است"
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, e50-0.4*atr, atr, 0.8, 2.5, SignalLong)
		tp := targetFromRisk(entry, sl, 2.2, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, reason)
	}

	if e20 < e50 && last.Close < e20 && (recentBearCross || (falling20 && bearMacroOK)) {
		conf := 68.0
		reason := fmt.Sprintf("EMA20 (%.4g) پایین‌تر از EMA50 (%.4g) و قیمت زیر هر دو قرار دارد", e20, e50)
		if recentBearCross {
			conf += 8.0
			reason = fmt.Sprintf("تقاطع نزولی تازه EMA20 به زیر EMA50 (%.4g < %.4g) ثبت شده است", e20, e50)
		}
		if has200 && last.Close < e200 && e50 < e200 {
			conf += 8.0
			reason += "؛ هم‌راستایی کامل زیر EMA200"
		} else if has200 && last.Close >= e200 {
			conf -= 10.0
			reason += "؛ اما قیمت هنوز بالای EMA200 است"
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, e50+0.4*atr, atr, 0.8, 2.5, SignalShort)
		tp := targetFromRisk(entry, sl, 2.2, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, reason)
	}

	return neutralVote(s, regime, 42, fmt.Sprintf("میانگین‌های EMA20 (%.4g) و EMA50 (%.4g) تقاطع تازه یا هم‌راستایی کامل با قیمت ندارند.", e20, e50))
}

// 2. rsi_mean_reversion — RSI(14) extremes + Price Action S/R proximity.
type RSIMeanReversionStrategy struct{}

func (s *RSIMeanReversionStrategy) ID() string   { return "rsi_mean_reversion" }
func (s *RSIMeanReversionStrategy) Name() string { return "RSI Mean Reversion & S/R" }
func (s *RSIMeanReversionStrategy) NameFA() string {
	return "بازگشت به میانگین RSI و حمایت/مقاومت"
}
func (s *RSIMeanReversionStrategy) Category() StrategyCategory { return CategoryTechnical }
func (s *RSIMeanReversionStrategy) DescriptionFA() string {
	return "وضعیت‌های اشباع خرید و اشباع فروش RSI(14) را در مجاورت نواحی حمایت و مقاومت تحلیل می‌کند تا نقاط بازگشت قیمت را شکار کند."
}
func (s *RSIMeanReversionStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeRanging, RegimeTrendingUp, RegimeTrendingDown}
}

func (s *RSIMeanReversionStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 20)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای محاسبه RSI(14) کافی نیست.")
	}

	n := len(candles)
	last := candles[n-1]
	rsiSeries := RSI(candles, 14)
	currRSI, prevRSI := rsiSeries[n-1], rsiSeries[n-2]
	if math.IsNaN(currRSI) || math.IsNaN(prevRSI) {
		return neutralVote(s, regime, 0, "مقدار RSI(14) هنوز پایدار نشده است.")
	}

	paVal := snapshotPA(snapshot, pa)
	atr := snapshotATR(candles, paVal)

	nearSupport := nearestSRTouch(paVal.SRZones, "support", last.Low, last.Close, 1.25*atr)
	nearResistance := nearestSRTouch(paVal.SRZones, "resistance", last.High, last.Close, 1.25*atr)

	rng := last.High - last.Low
	bullRejection := last.Close > last.Open || (rng > 0 && (math.Min(last.Open, last.Close)-last.Low) >= 0.30*rng)
	bearRejection := last.Close < last.Open || (rng > 0 && (last.High-math.Max(last.Open, last.Close)) >= 0.30*rng)

	oversoldTrigger := (currRSI <= 30 || (prevRSI <= 34 && currRSI > prevRSI && currRSI <= 44)) &&
		bullRejection && (nearSupport != nil || regime == RegimeRanging || currRSI <= 26)
	overboughtTrigger := (currRSI >= 70 || (prevRSI >= 66 && currRSI < prevRSI && currRSI >= 56)) &&
		bearRejection && (nearResistance != nil || regime == RegimeRanging || currRSI >= 74)

	if oversoldTrigger {
		conf := 64.0
		reason := fmt.Sprintf("اشباع فروش در RSI(14)=%.1f با نشانه برگشت صعودی", currRSI)
		rawSL := recentExtremum(candles, 5, true) - 0.35*atr
		if nearSupport != nil {
			conf += 14.0
			reason += fmt.Sprintf(" در مجاورت ناحیه حمایت %.4g", nearSupport.Price)
			rawSL = math.Min(rawSL, nearSupport.Bottom-0.3*atr)
		}
		if regime == RegimeRanging {
			conf += 6.0
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, rawSL, atr, 0.7, 2.2, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		if opp := nearestSRTarget(paVal.SRZones, entry, entry-sl, SignalLong, 2.0); opp > tp {
			tp = opp
		}
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, reason)
	}

	if overboughtTrigger {
		conf := 64.0
		reason := fmt.Sprintf("اشباع خرید در RSI(14)=%.1f با واکنش برگشتی نزولی", currRSI)
		rawSL := recentExtremum(candles, 5, false) + 0.35*atr
		if nearResistance != nil {
			conf += 14.0
			reason += fmt.Sprintf(" در مجاورت ناحیه مقاومت %.4g", nearResistance.Price)
			rawSL = math.Max(rawSL, nearResistance.Top+0.3*atr)
		}
		if regime == RegimeRanging {
			conf += 6.0
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, rawSL, atr, 0.7, 2.2, SignalShort)
		tp := targetFromRisk(entry, sl, 2.0, SignalShort)
		if opp := nearestSRTarget(paVal.SRZones, entry, sl-entry, SignalShort, 2.0); opp > 0 && opp < tp {
			tp = opp
		}
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, reason)
	}

	return neutralVote(s, regime, 45, fmt.Sprintf("اندیکاتور RSI(14)=%.1f در ناحیه متعادل قرار دارد و اشباع خرید/فروش در سطح کلیدی تایید نشد.", currRSI))
}

// 3. donchian_breakout — 20-period Donchian Channel breakout.
type DonchianBreakoutStrategy struct{}

func (s *DonchianBreakoutStrategy) ID() string   { return "donchian_breakout" }
func (s *DonchianBreakoutStrategy) Name() string { return "Donchian Channel Breakout (20)" }
func (s *DonchianBreakoutStrategy) NameFA() string {
	return "شکست کانال دونچین (۲۰ کندلی)"
}
func (s *DonchianBreakoutStrategy) Category() StrategyCategory { return CategoryTechnical }
func (s *DonchianBreakoutStrategy) DescriptionFA() string {
	return "بسته‌شدن قیمت بالاتر از سقف یا پایین‌تر از کف کانال ۲۰ کندلی دونچین را برای ورود همراه با مومنتوم شکست شناسایی می‌کند."
}
func (s *DonchianBreakoutStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging}
}

func (s *DonchianBreakoutStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 22)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای محاسبه کانال ۲۰ کندلی دونچین کافی نیست.")
	}

	n := len(candles)
	last := candles[n-1]
	upper, middle, lower := DonchianChannel(candles, 20)
	prevHi, prevMid, prevLo := upper[n-2], middle[n-2], lower[n-2]
	if math.IsNaN(prevHi) || math.IsNaN(prevLo) {
		return neutralVote(s, regime, 0, "کانال دونچین هنوز شکل نگرفته است.")
	}

	atr := snapshotATR(candles, snapshotPA(snapshot, pa))
	volZ, hasVol := LatestVolumeZScore(candles, 20)

	if last.Close > prevHi {
		conf := 72.0
		reason := fmt.Sprintf("شکست و تثبیت قیمت (%.4g) بالای سقف کانال ۲۰ کندلی دونچین (%.4g)", last.Close, prevHi)
		if hasVol && volZ >= 1.0 {
			conf += 10.0
			reason += fmt.Sprintf(" با تایید افزایش حجم (Z=%.1f)", volZ)
		}
		if regime == RegimeTrendingUp {
			conf += 5.0
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, prevMid, atr, 0.8, 2.5, SignalLong)
		tp := targetFromRisk(entry, sl, 2.2, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, reason)
	}

	if last.Close < prevLo {
		conf := 72.0
		reason := fmt.Sprintf("شکست و تثبیت قیمت (%.4g) پایین‌تر از کف کانال ۲۰ کندلی دونچین (%.4g)", last.Close, prevLo)
		if hasVol && volZ >= 1.0 {
			conf += 10.0
			reason += fmt.Sprintf(" با تایید افزایش حجم (Z=%.1f)", volZ)
		}
		if regime == RegimeTrendingDown {
			conf += 5.0
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, prevMid, atr, 0.8, 2.5, SignalShort)
		tp := targetFromRisk(entry, sl, 2.2, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, reason)
	}

	return neutralVote(s, regime, 40, fmt.Sprintf("قیمت (%.4g) درون محدوده کانال دونچین [%.4g تا %.4g] قرار دارد و شکست قاطعی رخ نداده است.", last.Close, prevLo, prevHi))
}

// 4. bollinger_squeeze — Bollinger Bands inside Keltner Channel squeeze & expansion.
type BollingerSqueezeStrategy struct{}

func (s *BollingerSqueezeStrategy) ID() string   { return "bollinger_squeeze" }
func (s *BollingerSqueezeStrategy) Name() string { return "Bollinger-Keltner Squeeze" }
func (s *BollingerSqueezeStrategy) NameFA() string {
	return "فشردگی بولینگر و رهاسازی نوسان"
}
func (s *BollingerSqueezeStrategy) Category() StrategyCategory { return CategoryTechnical }
func (s *BollingerSqueezeStrategy) DescriptionFA() string {
	return "فشرده‌شدن باندهای بولینگر درون کانال کلتنر را ردیابی کرده و هنگام انفجار نوسان و خروج قیمت در جهت شکست سیگنال صادر می‌کند."
}
func (s *BollingerSqueezeStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeRanging, RegimeTrendingUp, RegimeTrendingDown, RegimeHighVolatility}
}

func (s *BollingerSqueezeStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 26)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای بررسی فشردگی بولینگر-کلتنر کافی نیست.")
	}

	n := len(candles)
	last := candles[n-1]
	prev := candles[n-2]
	bbU, bbM, bbL := BollingerBands(candles, 20, 2.0)
	kcU, _, kcL := KeltnerChannel(candles, 20, 14, 1.5)

	isSqueezedAt := func(idx int) bool {
		if idx < 0 || idx >= n || math.IsNaN(bbU[idx]) || math.IsNaN(kcU[idx]) {
			return false
		}
		return bbU[idx] <= kcU[idx] && bbL[idx] >= kcL[idx]
	}

	recentSqueezeCount := 0
	start := n - 7
	if start < 0 {
		start = 0
	}
	for i := start; i < n-1; i++ {
		if isSqueezedAt(i) {
			recentSqueezeCount++
		}
	}
	squeezedNow := isSqueezedAt(n - 1)
	if recentSqueezeCount == 0 && !squeezedNow {
		return neutralVote(s, regime, 38, "فشردگی نوسان (باند بولینگر درون کانال کلتنر) در کندل‌های اخیر مشاهده نشده است.")
	}

	atr := snapshotATR(candles, snapshotPA(snapshot, pa))
	releasedUp := recentSqueezeCount > 0 && ((last.Close > bbU[n-1]) || (bbU[n-1] > kcU[n-1] && last.Close > bbM[n-1] && last.Close > prev.High && last.Close > last.Open))
	releasedDown := recentSqueezeCount > 0 && ((last.Close < bbL[n-1]) || (bbL[n-1] < kcL[n-1] && last.Close < bbM[n-1] && last.Close < prev.Low && last.Close < last.Open))

	if releasedUp {
		conf := adjustRegimeConfidence(s, regime, 76.0+math.Min(8.0, float64(recentSqueezeCount)*1.5))
		entry := last.Close
		sl := boundedSL(entry, math.Min(bbM[n-1], last.Low)-0.3*atr, atr, 0.8, 2.2, SignalLong)
		tp := targetFromRisk(entry, sl, 2.3, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp,
			fmt.Sprintf("رهاسازی صعودی پس از %d کندل فشردگی بولینگر-کلتنر و شکست باند بالایی (%.4g).", recentSqueezeCount, bbU[n-1]))
	}

	if releasedDown {
		conf := adjustRegimeConfidence(s, regime, 76.0+math.Min(8.0, float64(recentSqueezeCount)*1.5))
		entry := last.Close
		sl := boundedSL(entry, math.Max(bbM[n-1], last.High)+0.3*atr, atr, 0.8, 2.2, SignalShort)
		tp := targetFromRisk(entry, sl, 2.3, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			fmt.Sprintf("رهاسازی نزولی پس از %d کندل فشردگی بولینگر-کلتنر و شکست باند پایینی (%.4g).", recentSqueezeCount, bbL[n-1]))
	}

	return neutralVote(s, regime, 55, "فشردگی بولینگر درون کانال کلتنر فعال است؛ منتظر شکست قاطع قیمت به بالا یا پایین.")
}

// 5. vwap_reversion — Session VWAP deviation reversion & trend pullback.
type VWAPReversionStrategy struct{}

func (s *VWAPReversionStrategy) ID() string   { return "vwap_reversion" }
func (s *VWAPReversionStrategy) Name() string { return "Session VWAP Reversion" }
func (s *VWAPReversionStrategy) NameFA() string {
	return "بازگشت به میانگین وزنی حجم (VWAP)"
}
func (s *VWAPReversionStrategy) Category() StrategyCategory { return CategoryTechnical }
func (s *VWAPReversionStrategy) DescriptionFA() string {
	return "فاصله انحراف معیار قیمت از VWAP سشن را برای تشخیص برگشت به تعادل در رنج یا پولبک دقیق در روند ارزیابی می‌کند."
}
func (s *VWAPReversionStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeRanging, RegimeTrendingUp, RegimeTrendingDown}
}

func (s *VWAPReversionStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 10)
	if !ok {
		return neutralVote(s, regime, 0, "تعداد کندل‌ها برای محاسبه VWAP سشن کافی نیست.")
	}

	vwap, sd, hasVol := SessionVWAP(candles)
	if !hasVol || sd <= 0 {
		return neutralVote(s, regime, 0, "داده حجم معاملات برای محاسبه VWAP در دسترس نیست (معمولاً در فیدهای فارکس/طلا).")
	}

	last := candles[len(candles)-1]
	atr := snapshotATR(candles, snapshotPA(snapshot, pa))
	z := (last.Close - vwap) / sd

	// Extreme band mean reversion.
	if z <= -1.5 && last.Close > last.Open {
		conf := adjustRegimeConfidence(s, regime, 70.0+math.Min(10.0, (-z-1.5)*5.0))
		entry := last.Close
		sl := boundedSL(entry, last.Low-0.4*atr, atr, 0.6, 2.0, SignalLong)
		tp := math.Max(vwap, targetFromRisk(entry, sl, 2.0, SignalLong))
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp,
			fmt.Sprintf("انحراف بیش از حد قیمت به زیر VWAP (%.4g، انحراف Z=%.2f) همراه با کندل برگشتی صعودی.", vwap, z))
	}

	if z >= 1.5 && last.Close < last.Open {
		conf := adjustRegimeConfidence(s, regime, 70.0+math.Min(10.0, (z-1.5)*5.0))
		entry := last.Close
		sl := boundedSL(entry, last.High+0.4*atr, atr, 0.6, 2.0, SignalShort)
		tp := math.Min(vwap, targetFromRisk(entry, sl, 2.0, SignalShort))
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			fmt.Sprintf("انحراف بیش از حد قیمت به بالای VWAP (%.4g، انحراف Z=+%.2f) همراه با کندل برگشتی نزولی.", vwap, z))
	}

	// Pullback continuation on VWAP retest during clear trend.
	if regime == RegimeTrendingUp && last.Low <= vwap+0.35*atr && last.Close > vwap && last.Close > last.Open {
		conf := adjustRegimeConfidence(s, regime, 71.0)
		entry := last.Close
		sl := boundedSL(entry, math.Min(last.Low, vwap)-0.4*atr, atr, 0.6, 2.0, SignalLong)
		tp := targetFromRisk(entry, sl, 2.1, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp,
			fmt.Sprintf("پولبک دقیق قیمت به VWAP (%.4g) در روند صعودی با تایید تقاضا.", vwap))
	}

	if regime == RegimeTrendingDown && last.High >= vwap-0.35*atr && last.Close < vwap && last.Close < last.Open {
		conf := adjustRegimeConfidence(s, regime, 71.0)
		entry := last.Close
		sl := boundedSL(entry, math.Max(last.High, vwap)+0.4*atr, atr, 0.6, 2.0, SignalShort)
		tp := targetFromRisk(entry, sl, 2.1, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			fmt.Sprintf("پولبک قیمت به زیر VWAP (%.4g) در روند نزولی با تایید فشار فروش.", vwap))
	}

	return neutralVote(s, regime, 44, fmt.Sprintf("قیمت نزدیک به VWAP (%.4g، انحراف Z=%.2f) در حال نوسان متعادل است.", vwap, z))
}

func nearestSRTouch(zones []priceaction.SRZone, kind string, wickExtreme, closePrice, tol float64) *priceaction.SRZone {
	var best *priceaction.SRZone
	bestDist := tol
	for i := range zones {
		z := &zones[i]
		if z.Kind != kind {
			continue
		}
		dist := math.Min(math.Abs(wickExtreme-z.Price), math.Abs(closePrice-z.Price))
		inside := (wickExtreme <= z.Top && closePrice >= z.Bottom) || (wickExtreme >= z.Bottom && closePrice <= z.Top)
		if inside {
			dist = 0
		}
		if dist <= bestDist {
			bestDist = dist
			best = z
		}
	}
	return best
}

func nearestSRTarget(zones []priceaction.SRZone, entry, risk float64, dir VoteSignal, minRR float64) float64 {
	if risk <= 0 {
		return 0
	}
	best := 0.0
	for _, z := range zones {
		if dir == SignalLong && z.Kind == "resistance" && z.Price > entry {
			if (z.Price-entry)/risk >= minRR && (best == 0 || z.Price < best) {
				best = z.Price
			}
		}
		if dir == SignalShort && z.Kind == "support" && z.Price < entry {
			if (entry-z.Price)/risk >= minRR && (best == 0 || z.Price > best) {
				best = z.Price
			}
		}
	}
	return best
}

func recentExtremum(candles []models.Candle, bars int, findLow bool) float64 {
	n := len(candles)
	start := n - bars
	if start < 0 {
		start = 0
	}
	val := candles[n-1].Low
	if !findLow {
		val = candles[n-1].High
	}
	for i := start; i < n; i++ {
		if findLow && candles[i].Low < val {
			val = candles[i].Low
		}
		if !findLow && candles[i].High > val {
			val = candles[i].High
		}
	}
	return val
}
