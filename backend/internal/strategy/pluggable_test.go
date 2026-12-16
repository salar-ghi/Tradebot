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
	if len(all) != 10 {
		t.Fatalf("expected 10 pluggable strategies, got %d", len(all))
	}

	expectedIDs := []string{
		"ema_cross",
		"rsi_mean_reversion",
		"donchian_breakout",
		"bollinger_squeeze",
		"vwap_reversion",
		"macro_news_filter",
		"macro_trend_bias",
		"volatility_regime_break",
		"market_structure_ob_fvg",
		"funding_oi_sentiment",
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
	if counts[CategoryTechnical] != 5 || counts[CategoryFundamental] != 2 || counts[CategoryQuantitative] != 2 || counts[CategoryOnChain] != 1 {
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

	// 2. rsi_mean_reversion: sharp drop into support -> RSI oversold + bullish rejection.
	t.Run("rsi_mean_reversion", func(t *testing.T) {
		candles := makeFlatCandles(20, base, 100.0, 1000)
		for i := 0; i < 8; i++ {
			c := 98.0 - float64(i)*2.5
			candles = append(candles, models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(20+i) * time.Hour),
				Open:      c + 1.5,
				High:      c + 2.0,
				Low:       c - 0.5,
				Close:     c,
				Volume:    1200,
			})
		}
		// Bounce bar right off support.
		candles = append(candles, models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(28 * time.Hour),
			Open:      79.5,
			High:      81.2,
			Low:       78.0,
			Close:     81.0,
			Volume:    1800,
		})
		snap := &data.DataSnapshot{
			Symbol:    models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto},
			Timeframe: "1h",
			Candles:   candles,
		}
		pa := &priceaction.Analysis{
			Bias: priceaction.DirectionNeutral,
			ATR:  2.0,
			SRZones: []priceaction.SRZone{
				{Kind: "support", Price: 79.0, Bottom: 78.2, Top: 79.8, Touches: 3},
			},
		}
		s, _ := LookupPluggableStrategy("rsi_mean_reversion")
		vote := s.Evaluate(snap, pa, RegimeRanging)
		if vote.Signal != SignalLong || vote.Confidence <= 0 || vote.ReasonFA == "" {
			t.Fatalf("expected LONG rsi_mean_reversion vote, got %+v", vote)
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

	// 7. macro_trend_bias: Gold bullish HTF highlights DXY weakness.
	t.Run("macro_trend_bias", func(t *testing.T) {
		s, _ := LookupPluggableStrategy("macro_trend_bias")
		snap := &data.DataSnapshot{
			Symbol:       models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex},
			Timeframe:    "1h",
			HTFTimeframe: "1d",
			CapturedAt:   base,
			Candles:      upCandles,
			HTFCandles:   htfUp,
		}
		vote := s.Evaluate(snap, nil, RegimeTrendingUp)
		if vote.Signal != SignalLong || !strings.Contains(vote.ReasonFA, "DXY") {
			t.Fatalf("expected LONG macro_trend_bias mentioning DXY, got %+v", vote)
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

	if len(multi.Votes) != 10 || multi.Consensus.TotalVotes != 10 {
		t.Fatalf("expected 10 votes from EvaluateAll, got votes=%d consensus=%+v", len(multi.Votes), multi.Consensus)
	}
}
