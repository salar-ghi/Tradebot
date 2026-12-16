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

	var (
		htfLabel   = snapshot.HTFTimeframe
		macroBias  = priceaction.DirectionNeutral
		emaSummary string
	)
	if len(snapshot.HTFCandles) >= 10 {
		htf := EvaluateHTF(snapshot.HTFCandles, htfLabel)
		macroBias = htf.Bias
		if htfLabel == "" {
			htfLabel = "HTF"
		}
		emaSummary = fmt.Sprintf("ساختار تایم %s", htfLabel)
	} else {
		macroBias = inferLocalMacroBias(candles, paVal)
		emaSummary = "روند میان‌مدت EMA50/200"
	}

	macroContext := describeCrossAssetContext(snapshot, macroBias)
	if macroBias == priceaction.DirectionBullish {
		conf := 72.0
		if snapshot.Symbol.AssetClass == models.AssetCrypto && snapshot.Metrics != nil && snapshot.Metrics.ATHChangePct != nil {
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
			fmt.Sprintf("%s صعودی است؛ %s.", emaSummary, macroContext))
	}

	if macroBias == priceaction.DirectionBearish {
		conf := 72.0
		conf = adjustRegimeConfidence(s, regime, conf)
		entry := last.Close
		sl := boundedSL(entry, entry+1.8*atr, atr, 0.9, 2.8, SignalShort)
		tp := targetFromRisk(entry, sl, 2.2, SignalShort)
		return directionalVote(s, regime, SignalShort, conf, entry, sl, tp,
			fmt.Sprintf("%s نزولی است؛ %s.", emaSummary, macroContext))
	}

	return neutralVote(s, regime, 46, fmt.Sprintf("%s در وضعیت خنثی/رنج قرار دارد؛ %s.", emaSummary, macroContext))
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
