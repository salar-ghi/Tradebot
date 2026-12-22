package risk

import (
	"math"
	"testing"
	"time"

	"tradebot/internal/models"
)

func TestEvaluateOrder_SizingAndRRGate(t *testing.T) {
	mgr := NewManager(DefaultConfig())
	sol := models.Symbol{ID: 1, ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	// Reject ExpectedRR < 2.0
	badRR := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:     sol,
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   95,
		TakeProfit: 108, // 1.6R
		ExpectedRR: 1.6,
		Equity:     10000,
		Now:        now,
	})
	if badRR.Approved {
		t.Fatalf("expected RR=1.6 to be rejected")
	}

	// Approve ExpectedRR >= 2.0 with 0.5%-1.0% risk sizing (Confidence on 0..100 scale)
	ok := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:     sol,
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   95, // $5 stop distance
		TakeProfit: 112.5,
		ExpectedRR: 2.5,
		Confidence: 72.0,
		Equity:     10000,
		Now:        now,
	})
	if !ok.Approved {
		t.Fatalf("expected valid order approved, got: %s", ok.Reason)
	}
	if ok.RiskPct < 0.5 || ok.RiskPct > 1.0 {
		t.Fatalf("RiskPct = %.3f%%, want in [0.5%%, 1.0%%]", ok.RiskPct)
	}
	high := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:     sol,
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   95,
		TakeProfit: 112.5,
		ExpectedRR: 2.5,
		Confidence: 95.0,
		Equity:     10000,
		Now:        now,
	})
	if !high.Approved || high.RiskPct <= ok.RiskPct || high.RiskPct > 1.0 {
		t.Fatalf("expected higher confidence (95 vs 72) to allocate higher risk within [0.5%%, 1.0%%], got low=%.3f%% high=%.3f%%", ok.RiskPct, high.RiskPct)
	}
	wantQty := ok.RiskDollars / 5.0
	if math.Abs(ok.Quantity-wantQty) > 1e-9 {
		t.Fatalf("Quantity = %f, want %f", ok.Quantity, wantQty)
	}
}

func TestEvaluateOrder_CorrelationAndMaxPositions(t *testing.T) {
	mgr := NewManager(DefaultConfig())
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	sol := models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	eth := models.Symbol{ExchangePair: "ETHUSDT", AssetClass: models.AssetCrypto}
	eur := models.Symbol{ExchangePair: "EURUSD=X", AssetClass: models.AssetForex}
	gold := models.Symbol{ExchangePair: "GC=F", AssetClass: models.AssetForex}
	usdjpy := models.Symbol{ExchangePair: "USDJPY=X", AssetClass: models.AssetForex}

	// Correlated BTC_LONG blocked
	resBTC := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:        eth,
		Direction:     "LONG",
		EntryPrice:    3000,
		StopLoss:      2950,
		TakeProfit:    3150,
		ExpectedRR:    3.0,
		Equity:        10000,
		OpenPositions: []OpenPosition{{Symbol: sol, Side: "LONG"}},
		Now:           now,
	})
	if resBTC.Approved {
		t.Fatalf("expected correlated BTC LONG to be blocked")
	}

	// Correlated USD_SHORT (EURUSD LONG and GC=F LONG or USDJPY SHORT) blocked
	resGold := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:        gold,
		Direction:     "LONG",
		EntryPrice:    2600,
		StopLoss:      2580,
		TakeProfit:    2660,
		ExpectedRR:    3.0,
		Equity:        10000,
		OpenPositions: []OpenPosition{{Symbol: eur, Side: "LONG"}},
		Now:           now,
	})
	if resGold.Approved {
		t.Fatalf("expected correlated USD_SHORT on GC=F LONG to be blocked")
	}

	resJPY := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:        usdjpy,
		Direction:     "SHORT",
		EntryPrice:    150,
		StopLoss:      151,
		TakeProfit:    147,
		ExpectedRR:    3.0,
		Equity:        10000,
		OpenPositions: []OpenPosition{{Symbol: eur, Side: "LONG"}},
		Now:           now,
	})
	if resJPY.Approved {
		t.Fatalf("expected correlated USD_SHORT on USDJPY SHORT to be blocked")
	}

	// Opposite USD direction (USDJPY LONG = USD_LONG) is uncorrelated and allowed
	resJPYLong := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:        usdjpy,
		Direction:     "LONG",
		EntryPrice:    150,
		StopLoss:      149,
		TakeProfit:    153,
		ExpectedRR:    3.0,
		Equity:        10000,
		OpenPositions: []OpenPosition{{Symbol: eur, Side: "LONG"}},
		Now:           now,
	})
	if !resJPYLong.Approved {
		t.Fatalf("expected uncorrelated USDJPY LONG to be approved, got: %s", resJPYLong.Reason)
	}

	// Max 3 open positions enforced
	threeOpen := []OpenPosition{
		{Symbol: models.Symbol{ExchangePair: "A=F", AssetClass: models.AssetForex}, Side: "LONG"},
		{Symbol: models.Symbol{ExchangePair: "B=F", AssetClass: models.AssetForex}, Side: "SHORT"},
		{Symbol: models.Symbol{ExchangePair: "BTCUSDT", AssetClass: models.AssetCrypto}, Side: "LONG"},
	}
	maxCheck := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:        models.Symbol{ExchangePair: "XRPUSDT", AssetClass: models.AssetCrypto},
		Direction:     "SHORT",
		EntryPrice:    2.0,
		StopLoss:      2.1,
		TakeProfit:    1.7,
		ExpectedRR:    3.0,
		Equity:        10000,
		OpenPositions: threeOpen,
		Now:           now,
	})
	if maxCheck.Approved {
		t.Fatalf("expected 4th position to be rejected when max=3")
	}
}

func TestEvaluateOrder_DailyDrawdownCircuitBreaker(t *testing.T) {
	mgr := NewManager(DefaultConfig())
	sol := models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	// Start of day equity = 10000, closed today = -200, unrealized = -60 -> -260 (-2.6% <= -2.5%)
	res := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:             sol,
		Direction:          "LONG",
		EntryPrice:         100,
		StopLoss:           95,
		TakeProfit:         115,
		ExpectedRR:         3.0,
		Equity:             9740,
		DailyClosedPnL:     -200,
		DailyUnrealizedPnL: -60,
		Now:                now,
	})
	if res.Approved || !res.CircuitBreakerTripped {
		t.Fatalf("expected circuit breaker trip at -2.6%%, got %+v", res)
	}
}

func TestEvaluateOrder_ATRBasedSizingBounds(t *testing.T) {
	mgr := NewManager(DefaultConfig())
	sol := models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)

	lowVol := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:     sol,
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   98,
		TakeProfit: 106,
		ATR:        1.5, // 1.5% ATR
		ExpectedRR: 3.0,
		Confidence: 85,
		Equity:     10000,
		Now:        now,
	})
	highVol := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:     sol,
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   98, // tight stop below 0.5 * ATR (= 3.0)
		TakeProfit: 106,
		ATR:        6.0, // 6.0% ATR
		ExpectedRR: 3.0,
		Confidence: 85,
		Equity:     10000,
		Now:        now,
	})

	if !lowVol.Approved || !highVol.Approved {
		t.Fatalf("expected both orders approved: low=%+v high=%+v", lowVol, highVol)
	}
	if highVol.RiskPct < 0.5-1e-9 || highVol.RiskPct > 1.0+1e-9 {
		t.Fatalf("expected riskPct within [0.5%%, 1.0%%], got %.4f%%", highVol.RiskPct)
	}
	if highVol.Quantity >= lowVol.Quantity {
		t.Fatalf("expected higher ATR volatility to reduce position quantity (high=%.2f vs low=%.2f)", highVol.Quantity, lowVol.Quantity)
	}
}

func TestEvaluateOrder_HWMThrottleAndLive30BarCorrelation(t *testing.T) {
	mgr := NewManager(DefaultConfig())
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	sol := models.Symbol{ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}

	// 1. Set HWM at 10,000 => full 1.0x risk scaler.
	base := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol: sol, Direction: "LONG", EntryPrice: 100, StopLoss: 95, TakeProfit: 112.5, ExpectedRR: 2.5, Equity: 10000, Now: now,
	})
	if !base.Approved || base.RiskScaler != 1.0 || base.HWMEquity != 10000 {
		t.Fatalf("expected base approval with HWM=10000 scaler=1.0, got %+v", base)
	}

	// 2. Drawdown to 9,450 (-5.5% from HWM) => throttle cuts risk in half (0.5x).
	throttled := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol: sol, Direction: "LONG", EntryPrice: 100, StopLoss: 95, TakeProfit: 112.5, ExpectedRR: 2.5, Equity: 9450, Now: now,
	})
	if !throttled.Approved || throttled.RiskScaler != 0.5 || math.Abs(throttled.RiskPct-(base.RiskPct*0.5)) > 1e-6 {
		t.Fatalf("expected 0.5x HWM risk throttle at -5.5%% drawdown, got base=%.4f%% throttled=%+v", base.RiskPct, throttled)
	}

	// 3. Partial recovery to 9,700 (-3% from HWM) => stays throttled (hysteresis until > -2%).
	mid := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol: sol, Direction: "LONG", EntryPrice: 100, StopLoss: 95, TakeProfit: 112.5, ExpectedRR: 2.5, Equity: 9700, Now: now,
	})
	if mid.RiskScaler != 0.5 {
		t.Fatalf("expected throttle to stay active at -3%% from HWM, got scaler=%.2f", mid.RiskScaler)
	}

	// 4. Recovery to 9,850 (-1.5% > -2% from HWM) => restores full 1.0x risk scaler.
	recovered := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol: sol, Direction: "LONG", EntryPrice: 100, StopLoss: 95, TakeProfit: 112.5, ExpectedRR: 2.5, Equity: 9850, Now: now,
	})
	if recovered.RiskScaler != 1.0 {
		t.Fatalf("expected throttle cleared above -2%% from HWM, got scaler=%.2f", recovered.RiskScaler)
	}

	// 5. Live 30-bar return correlation > 0.75 blocks same-direction entry even across distinct buckets (e.g. BTCUSDT vs EURUSD=X).
	makeSeries := func(baseP, step float64, sign float64) []models.Candle {
		out := make([]models.Candle, 35)
		p := baseP
		for i := range out {
			r := 0.01 * sign
			if i%2 == 1 {
				r = -0.004 * sign
			}
			p = p * (1.0 + r + step)
			out[i] = models.Candle{OpenTime: now.Add(time.Duration(i) * time.Hour), Close: p}
		}
		return out
	}
	corrA := makeSeries(100, 0.001, 1)
	corrB := makeSeries(50, 0.001, 1)
	uncorrB := makeSeries(50, 0.001, -1) // inverse returns => corr < -0.9

	blocked := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:           models.Symbol{ExchangePair: "EURUSD=X", AssetClass: models.AssetForex},
		Direction:        "LONG",
		EntryPrice:       1.10,
		StopLoss:         1.09,
		TakeProfit:       1.13,
		ExpectedRR:       3.0,
		Equity:           10000,
		CandidateCandles: corrA,
		OpenPositions: []OpenPosition{{
			Symbol:  models.Symbol{ExchangePair: "BTCUSDT", AssetClass: models.AssetCrypto},
			Side:    "LONG",
			Candles: corrB,
		}},
		Now: now,
	})
	if blocked.Approved {
		t.Fatalf("expected same-direction entry with 30-bar corr > 0.75 to be rejected, got %+v", blocked)
	}

	allowed := mgr.EvaluateOrder(OrderCheckRequest{
		Symbol:           models.Symbol{ExchangePair: "EURUSD=X", AssetClass: models.AssetForex},
		Direction:        "LONG",
		EntryPrice:       1.10,
		StopLoss:         1.09,
		TakeProfit:       1.13,
		ExpectedRR:       3.0,
		Equity:           10000,
		CandidateCandles: corrA,
		OpenPositions: []OpenPosition{{
			Symbol:  models.Symbol{ExchangePair: "BTCUSDT", AssetClass: models.AssetCrypto},
			Side:    "LONG",
			Candles: uncorrB,
		}},
		Now: now,
	})
	if !allowed.Approved {
		t.Fatalf("expected inversely correlated pair to be allowed, got: %s", allowed.Reason)
	}
}
