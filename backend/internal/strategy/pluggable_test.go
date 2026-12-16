package strategy

import (
	"strings"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

func makeFlatCandles(n int, start time.Time, price, vol float64) []models.Candle {
	out := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		o := price
		c := price
		if i%2 == 0 {
			o = price - 0.1
			c = price + 0.1
		} else {
			o = price + 0.1
			c = price - 0.1
		}
		out[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      o,
			High:      price + 0.4,
			Low:       price - 0.4,
			Close:     c,
			Volume:    vol,
		}
	}
	return out
}

func makeUptrendSeries(n int, start time.Time, base, step, vol float64) []models.Candle {
	out := make([]models.Candle, n)
	for i := 0; i < n; i++ {
		c := base + float64(i)*step
		out[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      c - 0.3*step,
			High:      c + 0.8*step,
			Low:       c - 0.8*step,
			Close:     c,
			Volume:    vol,
		}
	}
	return out
}

func TestPluggableStrategies_MetadataAndCategories(t *testing.T) {
	all := AllPluggableStrategies()
	if len(all) != 16 {
		t.Fatalf("expected 16 pluggable strategies, got %d", len(all))
	}

	expectedIDs := []string{
		"ema_cross",
		"rsi_mean_reversion",
		"donchian_breakout",
		"bollinger_squeeze",
		"vwap_reversion",
		"mtf_ema_alignment",
		"macro_news_filter",
		"macro_trend_bias",
		"inflation_trend_bias",
		"volatility_regime_break",
		"market_structure_ob_fvg",
		"momentum_factor",
		"correlation_breakdown",
		"zscore_mean_reversion",
		"funding_oi_sentiment",
		"onchain_activity_spike",
	}

	seen := map[string]bool{}
	counts := map[StrategyCategory]int{}
	for _, s := range all {
		id := s.ID()
		if seen[id] {
			t.Fatalf("duplicate strategy ID %q", id)
		}
		seen[id] = true
		if strings.TrimSpace(s.Name()) == "" || strings.TrimSpace(s.NameFA()) == "" || strings.TrimSpace(s.DescriptionFA()) == "" {
			t.Fatalf("missing metadata on strategy %q", id)
		}
		if len(s.AllowedRegimes()) == 0 {
			t.Fatalf("missing AllowedRegimes on strategy %q", id)
		}
		counts[s.Category()]++
	}

	for _, id := range expectedIDs {
		if _, ok := LookupPluggableStrategy(id); !ok {
			t.Fatalf("missing expected strategy %q", id)
		}
	}
	if counts[CategoryTechnical] != 6 || counts[CategoryFundamental] != 3 || counts[CategoryQuantitative] != 5 || counts[CategoryOnChain] != 2 {
		t.Fatalf("unexpected category distribution: %+v", counts)
	}
}

func TestTechnicalStrategies_StatelessVotes(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// 1. ema_cross: flat for 60 bars, then sharp uptrend triggers EMA20 > EMA50 cross.
	t.Run("ema_cross", func(t *testing.T) {
		candles := makeFlatCandles(60, base, 100.0, 1000)
		up := makeUptrendSeries(12, candles[len(candles)-1].OpenTime.Add(time.Hour), 101.0, 2.0, 2000)
		candles = append(candles, up...)
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		s, _ := LookupPluggableStrategy("ema_cross")
		vote := s.Evaluate(snap, nil, RegimeTrendingUp)
		if vote.Signal != SignalLong || vote.ExpectedRR < 2.0 || vote.ReasonFA == "" {
			t.Fatalf("expected LONG ema_cross vote, got %+v", vote)
		}
	})

	// 2. rsi_mean_reversion:
	//    (a) High-volatility sharp crash must be blocked (NEUTRAL) by the low-volatility filter.
	//    (b) Low-volatility gentle drift into oversold RSI near support emits LONG.
	t.Run("rsi_mean_reversion", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("rsi_mean_reversion")
		pa := &priceaction.Analysis{
			Bias: priceaction.DirectionNeutral,
			ATR:  2.0,
			SRZones: []priceaction.SRZone{
				{Kind: "support", Price: 79.0, Bottom: 78.2, Top: 79.8, Touches: 3},
			},
		}

		// (a) High volatility: flat base then sudden 2.5/bar crash spikes ATR percentile > 50%.
		highVol := makeFlatCandles(20, base, 100.0, 1000)
		for i := 0; i < 8; i++ {
			c := 98.0 - float64(i)*2.5
			highVol = append(highVol, models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(20+i) * time.Hour),
				Open:      c + 1.5,
				High:      c + 2.0,
				Low:       c - 0.5,
				Close:     c,
				Volume:    1200,
			})
		}
		highVol = append(highVol, models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(28 * time.Hour),
			Open:      79.5,
			High:      81.2,
			Low:       78.0,
			Close:     81.0,
			Volume:    1800,
		})
		highVolVote := s.Evaluate(&data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   highVol,
		}, pa, RegimeRanging)
		if highVolVote.Signal != SignalNeutral {
			t.Fatalf("expected NEUTRAL from rsi_mean_reversion high-volatility filter, got %+v", highVolVote)
		}

		// (b) Low volatility: earlier wide-wick bars establish high historical ATR percentile
		// while closes oscillate tightly around 100.0; then 16 calm small-range down bars drive RSI(14) < 30.
		lowVol := make([]models.Candle, 0, 75)
		for i := 0; i < 55; i++ {
			delta := 0.04
			if i%2 == 1 {
				delta = -0.04
			}
			lowVol = append(lowVol, models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      100.0 - delta,
				High:      104.5,
				Low:       95.5,
				Close:     100.0 + delta,
				Volume:    1000,
			})
		}
		for i := 0; i < 16; i++ {
			c := 99.6 - float64(i)*0.45
			lowVol = append(lowVol, models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(55+i) * time.Hour),
				Open:      c + 0.25,
				High:      c + 0.35,
				Low:       c - 0.10,
				Close:     c,
				Volume:    950,
			})
		}
		lastC := lowVol[len(lowVol)-1].Close
		lowVol = append(lowVol, models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(71 * time.Hour),
			Open:      lastC - 0.02,
			High:      lastC + 0.20,
			Low:       lastC - 0.15,
			Close:     lastC + 0.10,
			Volume:    1300,
		})
		lowVolPA := &priceaction.Analysis{
			Bias: priceaction.DirectionNeutral,
			ATR:  0.6,
			SRZones: []priceaction.SRZone{
				{Kind: "support", Price: lastC - 0.15, Bottom: lastC - 0.4, Top: lastC + 0.1, Touches: 3},
			},
		}
		lowVolVote := s.Evaluate(&data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   lowVol,
		}, lowVolPA, RegimeRanging)
		if lowVolVote.Signal != SignalLong || lowVolVote.Confidence <= 0 || lowVolVote.ReasonFA == "" {
			t.Fatalf("expected LONG rsi_mean_reversion vote in low volatility, got %+v", lowVolVote)
		}
	})

	// 3. donchian_breakout: close above 20-bar channel high.
	t.Run("donchian_breakout", func(t *testing.T) {
		candles := makeFlatCandles(25, base, 100.0, 1000)
		candles = append(candles, models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(25 * time.Hour),
			Open:      100.2,
			High:      105.0,
			Low:       100.0,
			Close:     104.5,
			Volume:    4500,
		})
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		s, _ := LookupPluggableStrategy("donchian_breakout")
		vote := s.Evaluate(snap, nil, RegimeTrendingUp)
		if vote.Signal != SignalLong || vote.StopLoss >= vote.Entry || vote.TakeProfit <= vote.Entry {
			t.Fatalf("expected LONG donchian_breakout vote, got %+v", vote)
		}
	})

	// 4. bollinger_squeeze: wide oscillation -> tight compression -> upside release.
	t.Run("bollinger_squeeze", func(t *testing.T) {
		var candles []models.Candle
		// First 20 bars: large range to keep ATR elevated, narrow close dispersion later.
		for i := 0; i < 20; i++ {
			o := 100.0
			c := 100.02
			if i%2 == 1 {
				o, c = 100.02, 100.0
			}
			candles = append(candles, models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      o,
				High:      103.5,
				Low:       96.5,
				Close:     c,
				Volume:    900,
			})
		}
		// Tight compression for 10 bars (high ATR memory -> wide KC, tiny close sigma -> tight BB).
		for i := 20; i < 30; i++ {
			candles = append(candles, models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      100.0,
				High:      102.0,
				Low:       98.0,
				Close:     100.05,
				Volume:    800,
			})
		}
		// Squeeze release bar breaking out sharply above BB Upper.
		candles = append(candles, models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(30 * time.Hour),
			Open:      100.1,
			High:      106.0,
			Low:       100.0,
			Close:     105.5,
			Volume:    3000,
		})
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		s, _ := LookupPluggableStrategy("bollinger_squeeze")
		vote := s.Evaluate(snap, nil, RegimeRanging)
		if vote.Signal != SignalLong {
			t.Fatalf("expected LONG bollinger_squeeze release vote, got %+v", vote)
		}
	})

	// 5. vwap_reversion: strong drop below session VWAP + bullish reversal candle; FX zero volume -> NEUTRAL.
	t.Run("vwap_reversion", func(t *testing.T) {
		candles := []models.Candle{
			{Timeframe: "1h", OpenTime: base, Open: 110, High: 111, Low: 109, Close: 110, Volume: 5000},
			{Timeframe: "1h", OpenTime: base.Add(time.Hour), Open: 110, High: 111, Low: 109, Close: 110, Volume: 5000},
			{Timeframe: "1h", OpenTime: base.Add(2 * time.Hour), Open: 110, High: 110.5, Low: 108.5, Close: 109.5, Volume: 4000},
			{Timeframe: "1h", OpenTime: base.Add(3 * time.Hour), Open: 109.5, High: 109.8, Low: 107.0, Close: 107.5, Volume: 3500},
			{Timeframe: "1h", OpenTime: base.Add(4 * time.Hour), Open: 107.5, High: 108.0, Low: 105.0, Close: 105.2, Volume: 3000},
			{Timeframe: "1h", OpenTime: base.Add(5 * time.Hour), Open: 105.2, High: 105.5, Low: 103.5, Close: 103.8, Volume: 2000},
			{Timeframe: "1h", OpenTime: base.Add(6 * time.Hour), Open: 103.8, High: 104.0, Low: 102.0, Close: 102.2, Volume: 1000},
			{Timeframe: "1h", OpenTime: base.Add(7 * time.Hour), Open: 102.2, High: 102.4, Low: 100.0, Close: 100.5, Volume: 500},
			{Timeframe: "1h", OpenTime: base.Add(8 * time.Hour), Open: 100.5, High: 101.0, Low: 98.5, Close: 99.0, Volume: 400},
			{Timeframe: "1h", OpenTime: base.Add(9 * time.Hour), Open: 98.8, High: 100.8, Low: 98.5, Close: 100.4, Volume: 400},
		}
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		s, _ := LookupPluggableStrategy("vwap_reversion")
		vote := s.Evaluate(snap, nil, RegimeRanging)
		if vote.Signal != SignalLong {
			t.Fatalf("expected LONG vwap_reversion vote, got %+v", vote)
		}

		// Zero-volume Forex snapshot should return NEUTRAL with Confidence 0.
		fxCandles := make([]models.Candle, len(candles))
		copy(fxCandles, candles)
		for i := range fxCandles {
			fxCandles[i].Volume = 0
		}
		fxSnap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe: "1h",
			Candles:   fxCandles,
		}
		fxVote := s.Evaluate(fxSnap, nil, RegimeRanging)
		if fxVote.Signal != SignalNeutral || fxVote.Confidence != 0 {
			t.Fatalf("expected NEUTRAL with 0 confidence for zero-volume FX, got %+v", fxVote)
		}
	})
}

func TestFundamentalQuantOnChainStrategies(t *testing.T) {
	base := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	upCandles := makeUptrendSeries(45, base.Add(-45*time.Hour), 3600.0, 4.0, 2000.0)
	htfUp := makeUptrendSeries(20, base.Add(-20*24*time.Hour), 3400.0, 15.0, 20000.0)
	for i := range htfUp {
		htfUp[i].Timeframe = "1d"
	}

	// 6. macro_news_filter: active blackout blocks trade to NEUTRAL; quiet calendar confirms LONG.
	t.Run("macro_news_filter", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("macro_news_filter")
		blackoutSnap := &data.DataSnapshot{
			Symbol:     models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe:  "1h",
			CapturedAt: base,
			Candles:    upCandles,
			HTFCandles: htfUp,
			MacroEvents: []models.EconomicEvent{
				{Title: "US CPI y/y", Currency: "USD", Impact: "HIGH", EventTime: base.Add(15 * time.Minute)},
			},
		}
		blocked := s.Evaluate(blackoutSnap, nil, RegimeTrendingUp)
		if blocked.Signal != SignalNeutral || blocked.Confidence > 15 {
			t.Fatalf("expected NEUTRAL blackout block, got %+v", blocked)
		}

		clearSnap := &data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			CapturedAt:   base,
			Candles:      upCandles,
			HTFCandles:   htfUp,
		}
		clearVote := s.Evaluate(clearSnap, nil, RegimeTrendingUp)
		if clearVote.Signal != SignalLong {
			t.Fatalf("expected LONG macro_news_filter on clear calendar + bullish HTF, got %+v", clearVote)
		}
	})

	// 7. macro_trend_bias: Gold & Forex use real DX-Y.NYB DXY trend from DataSnapshot.
	t.Run("macro_trend_bias", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("macro_trend_bias")
		dxyDown := makeUptrendSeries(55, base.Add(-55*time.Hour), 108.0, -0.15, 0)
		dxyUp := makeUptrendSeries(55, base.Add(-55*time.Hour), 98.0, 0.15, 0)

		weakDXYSnap := &data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			CapturedAt:   base,
			Candles:      upCandles,
			HTFCandles:   htfUp,
			DXYCandles:   dxyDown,
		}
		longVote := s.Evaluate(weakDXYSnap, nil, RegimeTrendingUp)
		if longVote.Signal != SignalLong || !strings.Contains(longVote.ReasonFA, "DX-Y.NYB") {
			t.Fatalf("expected LONG macro_trend_bias on weak DX-Y.NYB, got %+v", longVote)
		}

		strongDXYSnap := &data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "EURUSD=X", AssetClass: models.AssetForex},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			CapturedAt:   base,
			Candles:      upCandles,
			HTFCandles:   htfUp,
			DXYCandles:   dxyUp,
		}
		shortVote := s.Evaluate(strongDXYSnap, nil, RegimeTrendingDown)
		if shortVote.Signal != SignalShort || !strings.Contains(shortVote.ReasonFA, "DX-Y.NYB") {
			t.Fatalf("expected SHORT macro_trend_bias on strong DX-Y.NYB for EURUSD=X, got %+v", shortVote)
		}

		usdjpySnap := &data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "USDJPY=X", AssetClass: models.AssetForex},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			CapturedAt:   base,
			Candles:      upCandles,
			HTFCandles:   htfUp,
			DXYCandles:   dxyUp,
		}
		jpyLong := s.Evaluate(usdjpySnap, nil, RegimeTrendingUp)
		if jpyLong.Signal != SignalLong {
			t.Fatalf("expected LONG macro_trend_bias on strong DXY for USDJPY=X, got %+v", jpyLong)
		}
	})

	// 8. volatility_regime_break: flat low-ATR consolidation followed by strong expanding breakout bars.
	t.Run("volatility_regime_break", func(t *testing.T) {
		candles := makeFlatCandles(30, base.Add(-45*time.Hour), 100.0, 1000)
		// Accelerating expansion bars so ADX >= 22, +DI > -DI, ATR percentile >= 55.
		for i := 0; i < 14; i++ {
			prevC := candles[len(candles)-1].Close
			c := prevC + 1.8
			candles = append(candles, models.Candle{
				Timeframe: "1h",
				OpenTime:  candles[len(candles)-1].OpenTime.Add(time.Hour),
				Open:      prevC,
				High:      c + 1.2,
				Low:       prevC - 0.3,
				Close:     c,
				Volume:    2500 + float64(i)*150,
			})
		}
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		s, _ := LookupPluggableStrategy("volatility_regime_break")
		vote := s.Evaluate(snap, nil, RegimeTrendingUp)
		if vote.Signal != SignalLong || vote.ExpectedRR < 2.0 {
			t.Fatalf("expected LONG volatility_regime_break vote, got %+v", vote)
		}
	})

	// 9. market_structure_ob_fvg: aligns BOS + active OB + MTF context, and blocks counter-trend without sweep.
	t.Run("market_structure_ob_fvg", func(t *testing.T) {
		trendCandles := makeUptrendSeries(25, base.Add(-25*time.Hour), 100.0, 1.0, 1500)
		lastIdx := len(trendCandles) - 1
		// Pullback candle dipping into unmitigated bullish OB [118.0, 121.0] and closing bullishly.
		trendCandles[lastIdx] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(-time.Hour),
			Open:      120.0,
			High:      125.0,
			Low:       119.5,
			Close:     124.5,
			Volume:    2200,
		}
		paTrend := priceaction.Analysis{
			Bias: priceaction.DirectionBullish,
			ATR:  2.0,
			StructureEvents: []priceaction.StructureEvent{
				{Type: priceaction.StructureBOS, Direction: priceaction.DirectionBullish, Price: 122.0, Index: lastIdx - 3},
			},
			OrderBlocks: []priceaction.OrderBlock{
				{Direction: priceaction.DirectionBullish, Bottom: 118.0, Top: 121.0, StartTime: base.Add(-10 * time.Hour), Mitigated: false},
			},
		}
		htfBear := makeUptrendSeries(20, base.Add(-20*24*time.Hour), 200.0, -2.0, 5000)
		for i := range htfBear {
			htfBear[i].Timeframe = "1d"
		}

		s, _ := LookupPluggableStrategy("market_structure_ob_fvg")
		alignedVote := s.Evaluate(&data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			Candles:      trendCandles,
			HTFCandles:   htfUp,
		}, &paTrend, RegimeTrendingUp)
		if alignedVote.Signal != SignalLong {
			t.Fatalf("expected LONG market_structure_ob_fvg when HTF aligned, got %+v", alignedVote)
		}

		blockedVote := s.Evaluate(&data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			Candles:      trendCandles,
			HTFCandles:   htfBear,
		}, &paTrend, RegimeTrendingUp)
		if blockedVote.Signal != SignalNeutral {
			t.Fatalf("expected counter-trend market_structure_ob_fvg without sweep to return NEUTRAL, got %+v", blockedVote)
		}
	})

	// 10. funding_oi_sentiment: short-squeeze vs crowded-long vs FX NEUTRAL.
	t.Run("funding_oi_sentiment", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("funding_oi_sentiment")
		negFund := -0.0008
		posImb := 0.35
		oi := 1250000.0
		cryptoSnap := &data.DataSnapshot{
			Symbol:             models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:          "1h",
			Candles:            upCandles,
			FundingRate:        &negFund,
			OrderBookImbalance: &posImb,
			OpenInterest:       &oi,
		}
		longVote := s.Evaluate(cryptoSnap, nil, RegimeTrendingUp)
		if longVote.Signal != SignalLong {
			t.Fatalf("expected LONG short-squeeze vote, got %+v", longVote)
		}

		crowdedLong := 0.0012
		negImb := -0.35
		shortSnap := &data.DataSnapshot{
			Symbol:             models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:          "1h",
			Candles:            upCandles,
			FundingRate:        &crowdedLong,
			OrderBookImbalance: &negImb,
			OpenInterest:       &oi,
		}
		shortVote := s.Evaluate(shortSnap, nil, RegimeTrendingDown)
		if shortVote.Signal != SignalShort {
			t.Fatalf("expected SHORT crowded-long vote, got %+v", shortVote)
		}

		fxVote := s.Evaluate(&data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe: "1h",
			Candles:   upCandles,
		}, nil, RegimeRanging)
		if fxVote.Signal != SignalNeutral || fxVote.Confidence != 0 {
			t.Fatalf("expected NEUTRAL with 0 confidence for FX, got %+v", fxVote)
		}
	})

	// 11. mtf_ema_alignment: EMA(20/50) alignment required across BOTH current TF and HTF.
	t.Run("mtf_ema_alignment", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("mtf_ema_alignment")
		ltfUp := makeUptrendSeries(60, base.Add(-60*time.Hour), 100.0, 1.0, 1200)
		htfUp60 := makeUptrendSeries(60, base.Add(-60*4*time.Hour), 100.0, 2.0, 5000)
		htfDown60 := makeUptrendSeries(60, base.Add(-60*4*time.Hour), 240.0, -2.0, 5000)

		aligned := s.Evaluate(&data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:    "1h",
			HTFTimeframe: "4h",
			Candles:      ltfUp,
			HTFCandles:   htfUp60,
		}, nil, RegimeTrendingUp)
		if aligned.Signal != SignalLong || aligned.ExpectedRR < 2.0 {
			t.Fatalf("expected LONG mtf_ema_alignment when 1h and 4h EMAs agree, got %+v", aligned)
		}

		conflict := s.Evaluate(&data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:    "1h",
			HTFTimeframe: "4h",
			Candles:      ltfUp,
			HTFCandles:   htfDown60,
		}, nil, RegimeTrendingUp)
		if conflict.Signal != SignalNeutral {
			t.Fatalf("expected NEUTRAL mtf_ema_alignment when 1h and 4h conflict, got %+v", conflict)
		}
	})

	// 12. inflation_trend_bias: Gold (GC=F) + Oil (CL=F) + inflation calendar events.
	t.Run("inflation_trend_bias", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("inflation_trend_bias")
		goldUp := makeUptrendSeries(55, base.Add(-55*time.Hour), 2500.0, 3.0, 1000)
		oilUp := makeUptrendSeries(55, base.Add(-55*time.Hour), 70.0, 0.4, 1500)
		goldDown := makeUptrendSeries(55, base.Add(-55*time.Hour), 2700.0, -3.0, 1000)

		bullVote := s.Evaluate(&data.DataSnapshot{
			Symbol:      models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe:   "1h",
			CapturedAt:  base,
			Candles:     goldUp,
			GoldCandles: goldUp,
			OilCandles:  oilUp,
			MacroEvents: []models.EconomicEvent{
				{Title: "US CPI YoY", Currency: "USD", Impact: "HIGH", EventTime: base.Add(3 * time.Hour)},
			},
		}, nil, RegimeTrendingUp)
		if bullVote.Signal != SignalLong || bullVote.ExpectedRR < 2.0 {
			t.Fatalf("expected LONG inflation_trend_bias on Gold+Oil uptrend, got %+v", bullVote)
		}

		blackoutVote := s.Evaluate(&data.DataSnapshot{
			Symbol:      models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe:   "1h",
			CapturedAt:  base,
			Candles:     goldUp,
			GoldCandles: goldUp,
			OilCandles:  oilUp,
			MacroEvents: []models.EconomicEvent{
				{Title: "US CPI YoY", Currency: "USD", Impact: "HIGH", EventTime: base.Add(10 * time.Minute)},
			},
		}, nil, RegimeTrendingUp)
		if blackoutVote.Signal != SignalNeutral {
			t.Fatalf("expected NEUTRAL inflation_trend_bias during CPI blackout, got %+v", blackoutVote)
		}

		divergeVote := s.Evaluate(&data.DataSnapshot{
			Symbol:      models.Symbol{ExchangePair: "BTCUSDT", AssetClass: models.AssetCrypto},
			Timeframe:   "1h",
			CapturedAt:  base,
			Candles:     upCandles,
			GoldCandles: goldDown,
			OilCandles:  oilUp,
		}, nil, RegimeRanging)
		if divergeVote.Signal != SignalNeutral {
			t.Fatalf("expected NEUTRAL inflation_trend_bias when Gold and Oil diverge, got %+v", divergeVote)
		}
	})

	// 13. onchain_activity_spike: crypto volume Z-score >= 2.0 + OI + Volume/MCap turnover velocity.
	t.Run("onchain_activity_spike", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("onchain_activity_spike")
		spikeCandles := makeFlatCandles(30, base.Add(-30*time.Hour), 100.0, 1000)
		// Last bar has 5x volume spike + strong bullish institutional close near high.
		spikeCandles[len(spikeCandles)-1] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(-time.Hour),
			Open:      100.0,
			High:      103.5,
			Low:       99.8,
			Close:     103.2,
			Volume:    6500,
		}
		oi := 2400000.0
		turnover := 0.14
		accVote := s.Evaluate(&data.DataSnapshot{
			Symbol:               models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:            "1h",
			Candles:              spikeCandles,
			OpenInterest:         &oi,
			VolumeMarketCapRatio: &turnover,
		}, nil, RegimeTrendingUp)
		if accVote.Signal != SignalLong || !strings.Contains(accVote.ReasonFA, "Turnover") {
			t.Fatalf("expected LONG accumulation onchain_activity_spike vote, got %+v", accVote)
		}

		fxVote := s.Evaluate(&data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "EURUSD=X", AssetClass: models.AssetForex},
			Timeframe: "1h",
			Candles:   spikeCandles,
		}, nil, RegimeRanging)
		if fxVote.Signal != SignalNeutral || fxVote.Confidence != 0 {
			t.Fatalf("expected NEUTRAL 0 conf for Forex in onchain_activity_spike, got %+v", fxVote)
		}
	})

	// 14. momentum_factor: 12h risk-adjusted return (Return_12h / ATR).
	t.Run("momentum_factor", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("momentum_factor")
		candles := makeUptrendSeries(40, base.Add(-40*time.Hour), 100.0, 1.2, 1200)
		vote := s.Evaluate(&data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}, nil, RegimeTrendingUp)
		if vote.Signal != SignalLong || vote.ExpectedRR < 2.0 {
			t.Fatalf("expected LONG momentum_factor vote on 12h uptrend, got %+v", vote)
		}

		flat := makeFlatCandles(40, base.Add(-40*time.Hour), 100.0, 1000)
		flatVote := s.Evaluate(&data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   flat,
		}, nil, RegimeRanging)
		if flatVote.Signal != SignalNeutral {
			t.Fatalf("expected NEUTRAL momentum_factor vote on flat series, got %+v", flatVote)
		}
	})

	// 15. correlation_breakdown: Pearson correlation drops from > 0.7 to < 0.25 vs BTCUSDT.
	t.Run("correlation_breakdown", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("correlation_breakdown")
		const total = 50
		sol := make([]models.Candle, total)
		btc := make([]models.Candle, total)
		solPrice := 100.0
		btcPrice := 50000.0
		for i := 0; i < total; i++ {
			ts := base.Add(time.Duration(i-total) * time.Hour)
			var rSol, rBtc float64
			if i < 28 {
				// Strongly positively correlated oscillating moves (r > 0.90).
				step := 0.015
				if i%2 == 1 {
					step = -0.011
				}
				rSol = step
				rBtc = step * 0.9
			} else {
				// Decoupled regime: SOL breaks upward smoothly while BTC alternates orthogonal moves (~0 corr).
				idx := i - 28
				if idx%2 == 0 {
					rSol = 0.012
				} else {
					rSol = 0.004
				}
				switch idx % 4 {
				case 0, 1:
					rBtc = 0.008
				default:
					rBtc = -0.008
				}
			}
			prevSol := solPrice
			prevBtc := btcPrice
			solPrice = solPrice * (1.0 + rSol)
			btcPrice = btcPrice * (1.0 + rBtc)
			sol[i] = models.Candle{
				Timeframe: "1h", OpenTime: ts,
				Open: prevSol, High: maxFloat(prevSol, solPrice) * 1.002, Low: minFloat(prevSol, solPrice) * 0.998, Close: solPrice, Volume: 1500,
			}
			btc[i] = models.Candle{
				Timeframe: "1h", OpenTime: ts,
				Open: prevBtc, High: maxFloat(prevBtc, btcPrice) * 1.002, Low: minFloat(prevBtc, btcPrice) * 0.998, Close: btcPrice, Volume: 5000,
			}
		}

		decoupledVote := s.Evaluate(&data.DataSnapshot{
			Symbol:     models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe:  "1h",
			Candles:    sol,
			BTCCandles: btc,
		}, nil, RegimeTrendingUp)
		if decoupledVote.Signal != SignalLong || decoupledVote.ExpectedRR < 2.0 {
			t.Fatalf("expected LONG correlation_breakdown vote on >0.7 to <0.25 decoupling, got %+v", decoupledVote)
		}
	})

	// 16. zscore_mean_reversion: Z <= -2.0 -> LONG only in RegimeRanging/low-vol, blocked in Trending.
	t.Run("zscore_mean_reversion", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("zscore_mean_reversion")
		candles := makeFlatCandles(29, base.Add(-30*time.Hour), 100.0, 1000)
		// Sharp deviation below SMA(20) while keeping ATR(14) percentile moderate via earlier volatility.
		candles = append(candles, models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(-time.Hour),
			Open:      100.0,
			High:      100.1,
			Low:       96.5,
			Close:     96.8,
			Volume:    1400,
		})
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		// Give earlier wider range so ATR(14) percentile on bar 29 isn't spiking >= 60%, OR test with low ATR%:
		for i := 0; i < 15; i++ {
			snap.Candles[i].High = 104.5
			snap.Candles[i].Low = 95.5
		}

		rangingVote := s.Evaluate(snap, nil, RegimeRanging)
		if rangingVote.Signal != SignalLong || rangingVote.ExpectedRR < 2.0 {
			t.Fatalf("expected LONG zscore_mean_reversion in RegimeRanging, got %+v", rangingVote)
		}

		trendingBlocked := s.Evaluate(snap, nil, RegimeTrendingUp)
		if trendingBlocked.Signal != SignalNeutral {
			t.Fatalf("expected NEUTRAL zscore_mean_reversion when regime=TRENDING_UP, got %+v", trendingBlocked)
		}
	})

	// EvaluateAll integration check.
	regRes := ClassifyRegime(upCandles)
	pa := priceaction.AnalyzeDefault(upCandles, "1h")
	multi := EvaluateAll(&data.DataSnapshot{
		Symbol:       models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
		Timeframe:    "1h",
		HTFTimeframe: "1d",
		Candles:      upCandles,
		HTFCandles:   htfUp,
	}, &pa, regRes)

	if len(multi.Votes) != 16 || multi.Consensus.TotalVotes != 16 {
		t.Fatalf("expected 16 votes from EvaluateAll, got votes=%d consensus=%+v", len(multi.Votes), multi.Consensus)
	}
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
