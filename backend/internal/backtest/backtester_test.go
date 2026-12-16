package backtest

import (
	"context"
	"math"
	"testing"
	"time"

	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/strategy"
)

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

func TestComputeMetrics_ExpectancyAndProfitFactor(t *testing.T) {
	// 4 trades with initialEquity=10000:
	// W1: +250 (+2.5R), L1: -100 (-1.0R), W2: +200 (+2.0R), L2: -100 (-1.0R)
	// P_win = 0.5, AvgWin_R = 2.25, P_loss = 0.5, AvgLoss_R = 1.0
	// Expectancy_R = 0.5 * 2.25 - 0.5 * 1.0 = 0.625R
	// ProfitFactor = 450 / 200 = 2.25
	trades := []models.Trade{
		{PnL: 250, PnLR: 2.5, MFE: 2.7, MAE: 0.3},
		{PnL: -100, PnLR: -1.0, MFE: 0.4, MAE: 1.0},
		{PnL: 200, PnLR: 2.0, MFE: 2.1, MAE: 0.2},
		{PnL: -100, PnLR: -1.0, MFE: 0.2, MAE: 1.0},
	}
	m := ComputeMetrics(trades, 10000.0, 10250.0)

	if m.TotalTrades != 4 {
		t.Fatalf("TotalTrades = %d, want 4", m.TotalTrades)
	}
	if !almostEqual(m.WinRate, 0.5, 1e-9) {
		t.Fatalf("WinRate = %f, want 0.5", m.WinRate)
	}
	if !almostEqual(m.AvgWinR, 2.25, 1e-9) || !almostEqual(m.AvgLossR, 1.0, 1e-9) {
		t.Fatalf("AvgWinR=%.4f AvgLossR=%.4f, want 2.25 / 1.0", m.AvgWinR, m.AvgLossR)
	}
	if !almostEqual(m.ExpectancyR, 0.625, 1e-9) {
		t.Fatalf("ExpectancyR = %f, want 0.625", m.ExpectancyR)
	}
	if !almostEqual(m.ProfitFactor, 2.25, 1e-9) {
		t.Fatalf("ProfitFactor = %f, want 2.25", m.ProfitFactor)
	}
	if !almostEqual(m.NetPnLPct, 2.5, 1e-9) {
		t.Fatalf("NetPnLPct = %f, want 2.5", m.NetPnLPct)
	}
	// Peak equity after W1 = 10250, drops by 100 on L1 -> DD% = 100/10250*100 = 0.9756097%
	wantDD := 100.0 / 10250.0 * 100.0
	if !almostEqual(m.MaxDrawdownPct, wantDD, 1e-6) {
		t.Fatalf("MaxDrawdownPct = %f, want %f", m.MaxDrawdownPct, wantDD)
	}
}

// spyStrategy records the exact candle slice lengths and timestamps seen at evaluation time
// and triggers a deterministic LONG signal at index 70.
type spyStrategy struct {
	seenMaxTimes []time.Time
}

func (s *spyStrategy) ID() string { return "spy" }

func (s *spyStrategy) AllowedRegimes() []strategy.Regime {
	return []strategy.Regime{strategy.RegimeTrendingUp, strategy.RegimeTrendingDown, strategy.RegimeRanging, strategy.RegimeHighVolatility}
}

func (s *spyStrategy) Evaluate(candles []models.Candle, _ priceaction.Analysis, regime strategy.Regime) *strategy.CandidateSignal {
	last := candles[len(candles)-1]
	s.seenMaxTimes = append(s.seenMaxTimes, last.OpenTime)
	if len(candles) == 71 {
		entry := last.Close
		return &strategy.CandidateSignal{
			StrategyID: s.ID(),
			Regime:     regime,
			Direction:  strategy.DirectionLong,
			EntryPrice: entry,
			StopLoss:   entry - 2.0,
			TakeProfit: entry + 4.0,
			ExpectedRR: 2.0,
			Confidence: 100.0,
			SignalTime: last.OpenTime,
		}
	}
	return nil
}

func TestBacktest_ZeroLookaheadBiasAndCosts(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	makeSeries := func(mutateAfter int) []models.Candle {
		out := make([]models.Candle, 120)
		for i := range out {
			p := 100.0 + float64(i)*0.1
			if i == 73 {
				// Hits TP (+4.0 above ~107.1)
				p = 113.0
			}
			if mutateAfter > 0 && i > mutateAfter {
				p = 10.0 // Drastic future crash after bar `mutateAfter`
			}
			out[i] = models.Candle{
				Timeframe: "1h",
				OpenTime:  base.Add(time.Duration(i) * time.Hour),
				Open:      p,
				High:      p + 1.0,
				Low:       p - 0.5,
				Close:     p + 0.2,
				Volume:    1000,
			}
		}
		return out
	}

	sym := models.Symbol{ID: 1, ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	seriesA := makeSeries(0)
	seriesB := makeSeries(75) // Future candles after bar 75 crash by 90%

	cfgNoCost := Config{
		InitialEquity:   10000,
		RiskPerTradePct: 0.01,
		WarmupBars:      60,
		SlidingLookback: 250,
		MaxHoldBars:     30,
		Cost:            CostModel{SpreadBps: 0, FeeBps: 0, SlippageBps: 0},
	}

	spyA := &spyStrategy{}
	spyB := &spyStrategy{}
	resA := Run(context.Background(), sym, "1h", seriesA, spyA, nil, cfgNoCost)
	resB := Run(context.Background(), sym, "1h", seriesB, spyB, nil, cfgNoCost)

	if len(resA.Trades) == 0 || len(resB.Trades) == 0 {
		t.Fatalf("expected trades on both series, got A=%d B=%d", len(resA.Trades), len(resB.Trades))
	}
	// First trade resolves at bar 73 (<= 75), so future mutation after bar 75 MUST NOT affect it!
	tA := resA.Trades[0]
	tB := resB.Trades[0]
	if tA.EntryPrice != tB.EntryPrice || tA.ExitPrice != tB.ExitPrice || tA.PnL != tB.PnL || !tA.OpenedAt.Equal(tB.OpenedAt) {
		t.Fatalf("lookahead leakage detected: tradeA=%+v tradeB=%+v", tA, tB)
	}

	// Verify realistic spread, fees, and slippage strictly reduce PnL vs zero-cost run.
	cfgWithCost := cfgNoCost
	cfgWithCost.Cost = DefaultCostModel(models.AssetCrypto)
	resCost := Run(context.Background(), sym, "1h", seriesA, &spyStrategy{}, nil, cfgWithCost)
	if len(resCost.Trades) == 0 {
		t.Fatalf("expected trades on cost run")
	}
	if resCost.Trades[0].Fees <= 0 || resCost.Trades[0].Slippage <= 0 {
		t.Fatalf("expected positive fees and slippage, got fees=%f slip=%f", resCost.Trades[0].Fees, resCost.Trades[0].Slippage)
	}
	if resCost.Trades[0].PnL >= tA.PnL {
		t.Fatalf("expected cost-adjusted PnL (%f) < zero-cost PnL (%f)", resCost.Trades[0].PnL, tA.PnL)
	}
}
