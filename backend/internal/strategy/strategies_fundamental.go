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

// 6. macro_news_filter — Economic Calendar blackout & event risk guard.
type MacroNewsFilterStrategy struct{}

func (s *MacroNewsFilterStrategy) ID() string   { return "macro_news_filter" }
func (s *MacroNewsFilterStrategy) Name() string { return "Economic Calendar Macro Filter" }
func (s *MacroNewsFilterStrategy) NameFA() string {
	return "فیلتر اخبار اقتصادی و رویدادهای کلان"
}
func (s *MacroNewsFilterStrategy) Category() StrategyCategory { return CategoryFundamental }
func (s *MacroNewsFilterStrategy) DescriptionFA() string {
	return "زمان‌بندی اخبار مهم اقتصادی (CPI، NFP، FOMC و نرخ بهره) را بررسی کرده و در پنجره‌های پرخطر خبری، ورود جدید را متوقف یا پرچم‌گذاری می‌کند."
}
func (s *MacroNewsFilterStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging, RegimeHighVolatility}
}

func (s *MacroNewsFilterStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	if snapshot == nil {
		return neutralVote(s, regime, 0, "اسنپ‌شات بازار برای بررسی تقویم اقتصادی در دسترس نیست.")
	}

	refTime := snapshotRefTime(snapshot)
	// 1. Check strict blackout (-30m before to +15m after high-impact USD/EUR/CPI/NFP/FOMC releases).
	for _, ev := range snapshot.MacroEvents {
		if IsHighImpactBlackout(ev, refTime) {
			return neutralVote(s, regime, 10, fmt.Sprintf(
				"ممنوعیت خبری فعال (%s - %s در ساعت %s UTC): توصیه به پرهیز از معامله تا آرام‌شدن نوسان خبر.",
				ev.Currency, ev.Title, ev.EventTime.UTC().Format("15:04"),
			))
		}
	}

	// 2. Check upcoming high-impact release within the next 4 hours (caution flag).
	var nearestUpcoming *models.EconomicEvent
	nearestDelta := 4*time.Hour + time.Second
	for i := range snapshot.MacroEvents {
		ev := &snapshot.MacroEvents[i]
		if !isTrackedHighImpact(*ev) {
			continue
		}
		delta := ev.EventTime.UTC().Sub(refTime)
		if delta > 0 && delta <= 4*time.Hour && delta < nearestDelta {
			nearestDelta = delta
			nearestUpcoming = ev
		}
	}
	if nearestUpcoming != nil {
		mins := int(math.Round(nearestDelta.Minutes()))
		msgPrefix := "هشدار خبر کلان پیش رو"
		if snapshot.Symbol.AssetClass == models.AssetForex {
			msgPrefix = "هشدار مهم فارکس/طلا"
		}
		return neutralVote(s, regime, 28, fmt.Sprintf(
			"%s: رویداد %s (%s) حدود %d دقیقه دیگر منتشر می‌شود؛ ورود با ریسک خبری همراه است.",
			msgPrefix, nearestUpcoming.Title, nearestUpcoming.Currency, mins,
		))
	}

	// 3. Calendar window is clean — confirm safe directional bias when structure/HTF is clear.
	candles, ok := snapshotCandles(snapshot, 20)
	if !ok {
		return neutralVote(s, regime, 60, "تقویم اقتصادی در بازه ایمن قرار دارد و مانع خبری فوری وجود ندارد.")
	}

	paVal := snapshotPA(snapshot, pa)
	bias := macroHTFBias(snapshot, paVal)
	atr := snapshotATR(candles, paVal)
	entry := candles[len(candles)-1].Close

	switch bias {
	case priceaction.DirectionBullish:
		conf := adjustRegimeConfidence(s, regime, 69.0)
		sl := boundedSL(entry, entry-1.6*atr, atr, 0.8, 2.5, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp,
			"فضای تقویم اقتصادی بدون خبر پرریسک (Blackout) است و ساختار تایم بالاتر از سوگیری صعودی پشتیبانی می‌کند.")
	case priceaction.DirectionBearish:
		conf := adjustRegimeConfidence(s, regime, 69.0)
		sl := boundedSL(entry, entry+1.6*atr, atr, 0.8, 2.5, SignalShort)
		tp := targetFromRisk(entry, sl, 2.0, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			"فضای تقویم اقتصادی بدون خبر پرریسک (Blackout) است و ساختار تایم بالاتر از سوگیری نزولی پشتیبانی می‌کند.")
	default:
		return neutralVote(s, regime, 60, "تقویم اقتصادی آرام و بدون خبر پرریسک است؛ اما جهت‌گیری غالبی در تایم بالاتر تایید نشد.")
	}
}

// 7. macro_trend_bias — Cross-asset DXY/USD, Gold, BTC & HTF macro bias.
type MacroTrendBiasStrategy struct{}

func (s *MacroTrendBiasStrategy) ID() string   { return "macro_trend_bias" }
func (s *MacroTrendBiasStrategy) Name() string { return "Macro Cross-Asset & HTF Bias" }
func (s *MacroTrendBiasStrategy) NameFA() string {
	return "سوگیری کلان و هم‌جهتی DXY / طلا / بیت‌کوین"
}
func (s *MacroTrendBiasStrategy) Category() StrategyCategory { return CategoryFundamental }
func (s *MacroTrendBiasStrategy) DescriptionFA() string {
	return "جهت غالب روند کلان در تایم‌فریم بالاتر، شاخص‌های ارزشی و روابط متقابل دلار (DXY)، طلا و بیت‌کوین را برای تایید جهت اصلی بازار بررسی می‌کند."
}
func (s *MacroTrendBiasStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging}
}

func (s *MacroTrendBiasStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 20)
	if !ok {
		return neutralVote(s, regime, 0, "داده کافی برای تحلیل روند کلان وجود ندارد.")
	}

	paVal := snapshotPA(snapshot, pa)
	last := candles[len(candles)-1]
	atr := snapshotATR(candles, paVal)
	pair := strings.ToUpper(snapshot.Symbol.ExchangePair)

	// Forex & Gold: evaluate real US Dollar Index (DX-Y.NYB) candles fetched via YahooClient.
	if snapshot.Symbol.AssetClass == models.AssetForex {
		if len(snapshot.DXYCandles) < 20 {
			return neutralVote(s, regime, 0, "داده‌های شاخص دلار واقعی (DX-Y.NYB) برای تحلیل سوگیری کلان فارکس/طلا در دسترس یا کافی نیستند.")
		}
		dxyTrend, dxyE20, dxyE50, dxyLast := evalEMATrend(snapshot.DXYCandles)
		if dxyTrend == priceaction.DirectionNeutral {
			return neutralVote(s, regime, 45, fmt.Sprintf(
				"شاخص دلار واقعی (DX-Y.NYB=%.2f، EMA20=%.2f، EMA50=%.2f) در وضعیت خنثی/رنج بدون جهت قاطع است.",
				dxyLast, dxyE20, dxyE50,
			))
		}

		usdBase := strings.HasPrefix(pair, "USD")
		var bias priceaction.Direction
		if usdBase {
			// USD is base (e.g. USDJPY=X): strong DXY supports LONG.
			bias = dxyTrend
		} else {
			// Gold / EURUSD / GBPUSD / Commodities priced in USD: strong DXY -> SHORT pressure.
			if dxyTrend == priceaction.DirectionBullish {
				bias = priceaction.DirectionBearish
			} else {
				bias = priceaction.DirectionBullish
			}
		}

		conf := 74.0
		if len(snapshot.HTFCandles) >= 10 {
			htf := EvaluateHTF(snapshot.HTFCandles, snapshot.HTFTimeframe)
			if htf.Bias == bias {
				conf += 8.0
			} else if htf.Bias != priceaction.DirectionNeutral {
				conf -= 8.0
			}
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close

		if bias == priceaction.DirectionBullish {
			sl := boundedSL(entry, entry-1.8*atr, atr, 0.9, 2.8, SignalLong)
			tp := targetFromRisk(entry, sl, 2.2, SignalLong)
			reason := fmt.Sprintf("شاخص دلار واقعی (DX-Y.NYB=%.2f) نزولی است (EMA20=%.2f < EMA50=%.2f) که جریان صعودی کلان روی %s ایجاد می‌کند.", dxyLast, dxyE20, dxyE50, pair)
			if usdBase {
				reason = fmt.Sprintf("شاخص دلار واقعی (DX-Y.NYB=%.2f) صعودی است (EMA20=%.2f > EMA50=%.2f) و از رشد %s حمایت می‌کند.", dxyLast, dxyE20, dxyE50, pair)
			}
			return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, reason)
		}

		sl := boundedSL(entry, entry+1.8*atr, atr, 0.9, 2.8, SignalShort)
		tp := targetFromRisk(entry, sl, 2.2, SignalShort)
		reason := fmt.Sprintf("شاخص دلار واقعی (DX-Y.NYB=%.2f) صعودی و قوی است (EMA20=%.2f > EMA50=%.2f) که فشار کلان نزولی بر %s وارد می‌کند.", dxyLast, dxyE20, dxyE50, pair)
		if usdBase {
			reason = fmt.Sprintf("شاخص دلار واقعی (DX-Y.NYB=%.2f) نزولی و ضعیف است (EMA20=%.2f < EMA50=%.2f) که فشار فروش بر %s وارد می‌کند.", dxyLast, dxyE20, dxyE50, pair)
		}
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, reason)
	}

	// Crypto: align with BTC macro benchmark (for altcoins) + HTF structure + CoinGecko ATH proximity.
	var macroBias = priceaction.DirectionNeutral
	summaryParts := []string{}
	if len(snapshot.HTFCandles) >= 10 {
		htf := EvaluateHTF(snapshot.HTFCandles, snapshot.HTFTimeframe)
		macroBias = htf.Bias
		lbl := snapshot.HTFTimeframe
		if lbl == "" {
			lbl = "HTF"
		}
		summaryParts = append(summaryParts, fmt.Sprintf("ساختار تایم %s", lbl))
	} else {
		macroBias = inferLocalMacroBias(candles, paVal)
		summaryParts = append(summaryParts, "روند EMA50/200")
	}

	btcAgree := true
	if pair != "BTCUSDT" && len(snapshot.BTCCandles) >= 20 {
		btcDir, bE20, bE50, bLast := evalEMATrend(snapshot.BTCCandles)
		summaryParts = append(summaryParts, fmt.Sprintf("بیت‌کوین=%.0f (EMA20=%.0f / EMA50=%.0f)", bLast, bE20, bE50))
		if macroBias != priceaction.DirectionNeutral && btcDir != priceaction.DirectionNeutral && btcDir != macroBias {
			btcAgree = false
		}
	}

	macroContext := describeCrossAssetContext(snapshot, macroBias)
	if !btcAgree {
		return neutralVote(s, regime, 42, fmt.Sprintf("تضاد سوگیری بین %s و روند لیدر بازار (BTCUSDT) وجود دارد.", strings.Join(summaryParts, " و ")))
	}

	if macroBias == priceaction.DirectionBullish {
		conf := 72.0
		if snapshot.Metrics != nil && snapshot.Metrics.ATHChangePct != nil {
			pctFromATH := *snapshot.Metrics.ATHChangePct
			if pctFromATH > -3.0 {
				conf -= 6.0
				macroContext += fmt.Sprintf(" (فاصله نزدیک %.1f%% تا سقف تاریخی)", pctFromATH)
			} else if pctFromATH < -25.0 {
				conf += 5.0
				macroContext += fmt.Sprintf(" (ظرفیت رشد از تخفیف %.1f%% نسبت به ATH)", pctFromATH)
			}
		}
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, entry-1.8*atr, atr, 0.9, 2.8, SignalLong)
		tp := targetFromRisk(entry, sl, 2.2, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp,
			fmt.Sprintf("%s صعودی است؛ %s.", strings.Join(summaryParts, " و "), macroContext))
	}

	if macroBias == priceaction.DirectionBearish {
		conf := adjustRegimeConfidence(s, regime, 72.0)
		entry := last.Close
		sl := boundedSL(entry, entry+1.8*atr, atr, 0.9, 2.8, SignalShort)
		tp := targetFromRisk(entry, sl, 2.2, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			fmt.Sprintf("%s نزولی است؛ %s.", strings.Join(summaryParts, " و "), macroContext))
	}

	return neutralVote(s, regime, 46, fmt.Sprintf("%s در وضعیت خنثی/رنج قرار دارد؛ %s.", strings.Join(summaryParts, " و "), macroContext))
}

func evalEMATrend(candles []models.Candle) (dir priceaction.Direction, e20, e50, lastClose float64) {
	n := len(candles)
	if n < 20 {
		return priceaction.DirectionNeutral, 0, 0, 0
	}
	lastClose = candles[n-1].Close
	ema20 := EMACloses(candles, 20)
	e20 = ema20[n-1]
	ema50 := EMACloses(candles, 50)
	if !math.IsNaN(ema50[n-1]) {
		e50 = ema50[n-1]
	} else {
		// Short-window fallback when 20..49 bars provided in tests or intraday lookbacks.
		ema10 := EMACloses(candles, 10)
		e50 = ema10[n-1]
		if !math.IsNaN(e20) && !math.IsNaN(e50) {
			// ema10 is faster than ema20: swap comparison roles consistently.
			if e50 > e20 && lastClose > e50 {
				return priceaction.DirectionBullish, e50, e20, lastClose
			}
			if e50 < e20 && lastClose < e50 {
				return priceaction.DirectionBearish, e50, e20, lastClose
			}
		}
		return priceaction.DirectionNeutral, e20, e50, lastClose
	}
	if math.IsNaN(e20) || math.IsNaN(e50) {
		return priceaction.DirectionNeutral, e20, e50, lastClose
	}
	if e20 > e50 && lastClose > e20 {
		return priceaction.DirectionBullish, e20, e50, lastClose
	}
	if e20 < e50 && lastClose < e20 {
		return priceaction.DirectionBearish, e20, e50, lastClose
	}
	return priceaction.DirectionNeutral, e20, e50, lastClose
}

func macroHTFBias(snapshot *data.DataSnapshot, pa priceaction.Analysis) priceaction.Direction {
	if snapshot != nil && len(snapshot.HTFCandles) >= 10 {
		htf := EvaluateHTF(snapshot.HTFCandles, snapshot.HTFTimeframe)
		if htf.Bias != priceaction.DirectionNeutral {
			return htf.Bias
		}
	}
	return inferLocalMacroBias(snapshot.Candles, pa)
}

func inferLocalMacroBias(candles []models.Candle, pa priceaction.Analysis) priceaction.Direction {
	n := len(candles)
	if n < 20 {
		return pa.Bias
	}
	lastClose := candles[n-1].Close
	ema50 := EMACloses(candles, 50)
	ema200 := EMACloses(candles, 200)
	e50 := ema50[n-1]
	e200 := ema200[n-1]
	if !math.IsNaN(e50) && !math.IsNaN(e200) {
		if lastClose > e50 && e50 > e200 {
			return priceaction.DirectionBullish
		}
		if lastClose < e50 && e50 < e200 {
			return priceaction.DirectionBearish
		}
	} else if !math.IsNaN(e50) {
		if lastClose > e50 && pa.Bias == priceaction.DirectionBullish {
			return priceaction.DirectionBullish
		}
		if lastClose < e50 && pa.Bias == priceaction.DirectionBearish {
			return priceaction.DirectionBearish
		}
	}
	return pa.Bias
}

func describeCrossAssetContext(snapshot *data.DataSnapshot, bias priceaction.Direction) string {
	pair := strings.ToUpper(snapshot.Symbol.ExchangePair)
	if snapshot.Symbol.AssetClass == models.AssetForex {
		switch pair {
		case "GC=F", "SI=F":
			if bias == priceaction.DirectionBullish {
				return "تضعیف شاخص دلار (DXY) و تقاضای کلان فلزات گرانبها از خرید طلا/نقره حمایت می‌کند"
			}
			if bias == priceaction.DirectionBearish {
				return "قدرت‌گیری نسبی دلار (DXY) فشار نزولی کلان بر فلزات گرانبها وارد می‌کند"
			}
			return "تعادل میان شاخص دلار (DXY) و بازده طلا مانع از روند کلان یک‌طرفه شده است"
		case "USDJPY=X":
			if bias == priceaction.DirectionBullish {
				return "قدرت‌گیری شاخص دلار (DXY) در برابر ین جهت کلان صعودی را تایید می‌کند"
			}
			if bias == priceaction.DirectionBearish {
				return "فشار کاهشی دلار (DXY) در برابر ین سوگیری نزولی را تقویت می‌کند"
			}
		default:
			if bias == priceaction.DirectionBullish {
				return "ضعف نسبی دلار (DXY) همسو با تقویت جفت‌ارز/کالای مقابل است"
			}
			if bias == priceaction.DirectionBearish {
				return "قدرت نسبی دلار (DXY) بر این جفت‌ارز/کالا فشار نزولی وارد می‌کند"
			}
		}
		return "جریان کلان دلار (DXY) در حال تثبیت و بدون برتری قاطع است"
	}

	if pair == "BTCUSDT" {
		if bias == priceaction.DirectionBullish {
			return "نقدینگی کلان و ساختار لیدر بازار کریپتو (بیت‌کوین) در فاز تقاضا قرار دارد"
		}
		if bias == priceaction.DirectionBearish {
			return "ساختار کلان بیت‌کوین نشان‌دهنده ریسک‌گریزی و برتری عرضه است"
		}
		return "بیت‌کوین به‌عنوان لیدر بازار رمزارزها در فاز خنثی کلان نوسان می‌کند"
	}

	if bias == priceaction.DirectionBullish {
		return "هم‌جهتی ساختار کلان دارایی با جریان صعودی بازار رمزارز تایید می‌شود"
	}
	if bias == priceaction.DirectionBearish {
		return "ساختار کلان دارایی در فاز ریسک‌گریزی و ضعف بازار رمزارز قرار دارد"
	}
	return "هم‌جهتی کلان رمزارزی و ساختار تایم بالاتر در تعادل قرار دارد"
}

// 12. inflation_trend_bias — Real-yield & inflation proxy using Gold (GC=F), Oil (CL=F), DXY, and inflation macro releases.
type InflationTrendBiasStrategy struct{}

func (s *InflationTrendBiasStrategy) ID() string   { return "inflation_trend_bias" }
func (s *InflationTrendBiasStrategy) Name() string { return "Inflation & Real-Yield Macro Bias" }
func (s *InflationTrendBiasStrategy) NameFA() string {
	return "سوگیری کلان تورم و بازده واقعی"
}
func (s *InflationTrendBiasStrategy) Category() StrategyCategory { return CategoryFundamental }
func (s *InflationTrendBiasStrategy) DescriptionFA() string {
	return "روند هم‌زمان کالاهای حساس به تورم (طلا GC=F و نفت CL=F) را در کنار تقویم رویدادهای تورمی و شاخص دلار برای تشخیص جهت نرخ بهره واقعی ارزیابی می‌کند."
}
func (s *InflationTrendBiasStrategy) AllowedRegimes() []Regime {
	return []Regime{RegimeTrendingUp, RegimeTrendingDown, RegimeRanging}
}

func (s *InflationTrendBiasStrategy) Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote {
	candles, ok := snapshotCandles(snapshot, 20)
	if !ok {
		return neutralVote(s, regime, 0, "داده کافی برای ارزیابی سوگیری تورم و بازده واقعی موجود نیست.")
	}

	refTime := snapshotRefTime(snapshot)
	// Check active blackout or nearby CPI/PCE/PPI/FOMC/Rate release.
	nearEventNote := ""
	preReleaseNear := false
	for _, ev := range snapshot.MacroEvents {
		if !isInflationOrRateEvent(ev) {
			continue
		}
		if IsHighImpactBlackout(ev, refTime) {
			return neutralVote(s, regime, 14, fmt.Sprintf(
				"پنجره رویداد تورمی/پولی (%s - %s در ساعت %s UTC) فعال است؛ ورود بر مبنای بازده واقعی موقتاً متوقف شد.",
				ev.Currency, ev.Title, ev.EventTime.UTC().Format("15:04"),
			))
		}
		delta := ev.EventTime.UTC().Sub(refTime)
		if delta >= -24*time.Hour && delta <= 24*time.Hour && nearEventNote == "" {
			if delta > 0 && delta <= 4*time.Hour {
				preReleaseNear = true
				nearEventNote = fmt.Sprintf("رویداد پیش رو %s (%s) تا %.0f دقیقه دیگر", ev.Title, ev.Currency, math.Max(1, delta.Minutes()))
			} else if delta <= 0 {
				nearEventNote = fmt.Sprintf("پس از انتشار %s (%s)", ev.Title, ev.Currency)
			} else {
				nearEventNote = fmt.Sprintf("در آستانه %s (%s)", ev.Title, ev.Currency)
			}
		}
	}

	pair := strings.ToUpper(snapshot.Symbol.ExchangePair)
	goldCandles := snapshot.GoldCandles
	if len(goldCandles) < 20 && pair == "GC=F" {
		goldCandles = candles
	}
	oilCandles := snapshot.OilCandles
	if len(oilCandles) < 20 && pair == "CL=F" {
		oilCandles = candles
	}

	if len(goldCandles) < 20 && len(oilCandles) < 20 {
		return neutralVote(s, regime, 30, "داده‌های مرجع کالاهای تورمی (GC=F و CL=F) برای تحلیل بازده واقعی در دسترس نیست.")
	}

	goldSign := directionSign(evalEMATrendOnly(goldCandles))
	oilSign := directionSign(evalEMATrendOnly(oilCandles))
	dxySign := directionSign(evalEMATrendOnly(snapshot.DXYCandles))

	if goldSign != 0 && oilSign != 0 && goldSign != oilSign {
		return neutralVote(s, regime, 42, "واگرایی میان روند طلا (GC=F) و نفت (CL=F) نشان‌دهنده سیگنال متناقض تورمی و نرخ بهره واقعی است.")
	}

	commodityScore := goldSign + oilSign // range -2..+2
	if commodityScore == 0 {
		return neutralVote(s, regime, 44, "طلا و نفت فاقد روند تورمی هم‌سو هستند؛ رژیم بازده واقعی خنثی ارزیابی می‌شود.")
	}

	macroInflationDir := 0
	if commodityScore >= 2 || (commodityScore >= 1 && dxySign <= 0) {
		macroInflationDir = 1
	} else if commodityScore <= -2 || (commodityScore <= -1 && dxySign >= 0) {
		macroInflationDir = -1
	}
	if macroInflationDir == 0 {
		return neutralVote(s, regime, 44, "تغییر قاطع در انتظارات تورمی و نرخ بهره واقعی تایید نشد.")
	}

	var sig VoteSignal
	switch {
	case pair == "GC=F" || pair == "SI=F" || pair == "CL=F":
		if macroInflationDir > 0 {
			sig = SignalLong
		} else {
			sig = SignalShort
		}
	case snapshot.Symbol.AssetClass == models.AssetCrypto:
		if macroInflationDir > 0 && dxySign <= 0 {
			sig = SignalLong
		} else if macroInflationDir < 0 {
			sig = SignalShort
		}
	case pair == "USDJPY=X":
		if macroInflationDir > 0 && dxySign >= 0 {
			sig = SignalLong
		} else if macroInflationDir < 0 && dxySign <= 0 {
			sig = SignalShort
		}
	default: // EURUSD=X, GBPUSD=X, anti-USD FX
		if macroInflationDir > 0 && dxySign < 0 {
			sig = SignalLong
		} else if macroInflationDir > 0 && dxySign > 0 {
			sig = SignalShort
		} else if macroInflationDir < 0 && dxySign >= 0 {
			sig = SignalShort
		} else if macroInflationDir > 0 && dxySign == 0 {
			sig = SignalLong
		}
	}

	if sig == "" || sig == SignalNeutral {
		return neutralVote(s, regime, 43, "تعامل روند کالاهای تورمی با شاخص دلار (DXY) جهت مشخصی برای این نماد ایجاد نمی‌کند.")
	}

	conf := 64.0
	if goldSign == oilSign && goldSign != 0 {
		conf += 10.0
	}
	if dxySign != 0 {
		conf += 6.0
	}
	if preReleaseNear {
		conf -= 6.0
	} else if nearEventNote != "" {
		conf += 4.0
	}
	conf = adjustRegimeConfidence(s, regime, conf)

	paVal := snapshotPA(snapshot, pa)
	atr := snapshotATR(candles, paVal)
	last := candles[len(candles)-1]
	entry := last.Close

	proxySummary := fmt.Sprintf("طلا(GC=F)=%s، نفت(CL=F)=%s", signWordFA(goldSign), signWordFA(oilSign))
	if dxySign != 0 {
		proxySummary += fmt.Sprintf("، دلار(DXY)=%s", signWordFA(dxySign))
	}
	if nearEventNote != "" {
		proxySummary += "؛ " + nearEventNote
	}

	if sig == SignalLong {
		sl := boundedSL(entry, entry-1.8*atr, atr, 0.9, 2.8, SignalLong)
		tp := targetFromRisk(entry, sl, 2.0, SignalLong)
		return directionalVote(s, regime, SignalLong, conf, entry, sl, tp, "سوگیری صعودی تورم و بازده واقعی ("+proxySummary+")")
	}

	sl := boundedSL(entry, entry+1.8*atr, atr, 0.9, 2.8, SignalShort)
	tp := targetFromRisk(entry, sl, 2.0, SignalShort)
	return directionalVote(s, regime, SignalShort, conf, entry, sl, tp, "سوگیری نزولی تورم و بازده واقعی ("+proxySummary+")")
}

func evalEMATrendOnly(candles []models.Candle) priceaction.Direction {
	dir, _, _, _ := evalEMATrend(candles)
	return dir
}

func directionSign(d priceaction.Direction) int {
	if d == priceaction.DirectionBullish {
		return 1
	}
	if d == priceaction.DirectionBearish {
		return -1
	}
	return 0
}

func signWordFA(sign int) string {
	switch {
	case sign > 0:
		return "صعودی"
	case sign < 0:
		return "نزولی"
	default:
		return "خنثی"
	}
}

func isInflationOrRateEvent(ev models.EconomicEvent) bool {
	if isTrackedHighImpact(ev) {
		return true
	}
	t := strings.ToUpper(ev.Title)
	for _, kw := range []string{"CPI", "PCE", "PPI", "INFLATION", "FOMC", "FED", "RATE", "ECB", "YIELD"} {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}
