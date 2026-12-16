package backtest

import (
	"context"
	"math"
	"sort"
	"time"

	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/strategy"
)

type CostModel struct {
	SpreadBps   float64 `json:"spreadBps"`
	FeeBps      float64 `json:"feeBps"`
	SlippageBps float64 `json:"slippageBps"`
}

func DefaultCostModel(asset models.AssetClass) CostModel {
	if asset == models.AssetForex {
		return CostModel{
			SpreadBps:   2.0,
			FeeBps:      3.0,
			SlippageBps: 2.0,
		}
	}
	return CostModel{
		SpreadBps:   4.0,
		FeeBps:      10.0,
		SlippageBps: 5.0,
	}
}

type Config struct {
	InitialEquity   float64
	RiskPerTradePct float64
	WarmupBars      int
	SlidingLookback int
	MaxHoldBars     int
	Cost            CostModel
	HTFCandles      []models.Candle
	FundingRate     *float64
}

func DefaultConfig(asset models.AssetClass) Config {
	return Config{
		InitialEquity:   10000.0,
		RiskPerTradePct: 0.01,
		WarmupBars:      60,
		SlidingLookback: 250,
		MaxHoldBars:     72,
		Cost:            DefaultCostModel(asset),
	}
}

type Metrics struct {
	TotalTrades    int     `json:"totalTrades"`
	WinCount       int     `json:"winCount"`
	LossCount      int     `json:"lossCount"`
	WinRate        float64 `json:"winRate"` // 0..1 probability of win
	AvgWinR        float64 `json:"avgWinR"`
	AvgLossR       float64 `json:"avgLossR"` // positive magnitude of average loss in R
	ExpectancyR    float64 `json:"expectancyR"`
	ProfitFactor   float64 `json:"profitFactor"`
	MaxDrawdownPct float64 `json:"maxDrawdownPct"`
	MaxDrawdownR   float64 `json:"maxDrawdownR"`
	NetPnLPct      float64 `json:"netPnlPct"`
	AverageMFE     float64 `json:"averageMfe"`
	AverageMAE     float64 `json:"averageMae"`
}

type Result struct {
	Run         models.BacktestRun    `json:"run"`
	Metrics     Metrics               `json:"metrics"`
	Stats       []models.StrategyStat `json:"stats"`
	Trades      []models.Trade        `json:"trades"`
	FilteredOut int                   `json:"filteredOut"`
}

// Run executes a strict walk-forward, zero-lookahead backtest of strat over candles.
func Run(
	ctx context.Context,
	symbol models.Symbol,
	timeframe string,
	candles []models.Candle,
	strat strategy.Strategy,
	filter strategy.FundamentalFilter,
	cfg Config,
) Result {
	cfg = normalizeConfig(cfg, symbol.AssetClass)

	ordered := make([]models.Candle, len(candles))
	copy(ordered, candles)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].OpenTime.Before(ordered[j].OpenTime)
	})

	orderedHTF := make([]models.Candle, len(cfg.HTFCandles))
	copy(orderedHTF, cfg.HTFCandles)
	sort.SliceStable(orderedHTF, func(i, j int) bool {
		return orderedHTF[i].OpenTime.Before(orderedHTF[j].OpenTime)
	})
	htfTF, hasHTFMapping := strategy.HigherTimeframeFor(timeframe)
	tfDur := strategy.TimeframeDuration(timeframe)
	htfDur := strategy.TimeframeDuration(htfTF)

	out := Result{
		Trades: []models.Trade{},
		Stats:  []models.StrategyStat{},
	}
	if len(ordered) == 0 {
		return out
	}

	startDate := ordered[0].OpenTime.UTC()
	endDate := ordered[len(ordered)-1].OpenTime.UTC()

	equity := cfg.InitialEquity
	filteredOut := 0
	var trades []models.Trade

	halfSpreadRate := (cfg.Cost.SpreadBps / 2.0) / 10000.0
	slipRate := cfg.Cost.SlippageBps / 10000.0
	feeRate := cfg.Cost.FeeBps / 10000.0
	adverseEntryRate := halfSpreadRate + slipRate
	adverseExitRate := halfSpreadRate + slipRate

	n := len(ordered)
	i := cfg.WarmupBars
	if i < 20 {
		i = 20
	}

	for i < n-1 {
		if ctx.Err() != nil {
			break
		}

		winStart := i + 1 - cfg.SlidingLookback
		if winStart < 0 {
			winStart = 0
		}
		// Strict historical prefix only: never read indices > i for signal generation.
		window := ordered[winStart : i+1]

		regimeRes := strategy.ClassifyRegime(window)
		if !strategy.RegimeAllowed(strat, regimeRes.Regime) {
			i++
			continue
		}

		pa := priceaction.AnalyzeDefault(window, timeframe)
		sig := strat.Evaluate(window, pa, regimeRes.Regime)
		if sig == nil {
			i++
			continue
		}

		// Apply MTF confluence, funding guard, and 0-100 confidence threshold for real strategies
		// while preserving normalized legacy test strategies (Confidence <= 1.0).
		if _, knownBuiltIn := strategy.LookupStrategy(strat.ID()); knownBuiltIn {
			var htfPtr *strategy.HTFContext
			if hasHTFMapping && len(orderedHTF) > 0 {
				cutoff := ordered[i].OpenTime.UTC().Add(tfDur)
				closedHTF := strategy.CompletedHTFCandles(orderedHTF, htfDur, cutoff, 250)
				if len(closedHTF) >= 10 {
					ctxVal := strategy.EvaluateHTF(closedHTF, htfTF)
					htfPtr = &ctxVal
				}
			}
			evalCtx := strategy.EvalContext{
				Symbol:         symbol,
				Timeframe:      timeframe,
				HTF:            htfPtr,
				FundingRate:    cfg.FundingRate,
				HasFundingRate: cfg.FundingRate != nil,
			}
			if accepted, _ := strategy.ScoreAndValidate(sig, strat, window, pa, regimeRes, evalCtx); !accepted {
				filteredOut++
				i++
				continue
			}
		} else if sig.Confidence > 0 && sig.Confidence <= 1.0 {
			sig.Confidence *= 100.0
		}

		if filter != nil {
			var allowed bool
			if df, ok := filter.(strategy.DirectionalFundamentalFilter); ok {
				allowed, _ = df.AllowSignal(ctx, symbol, sig.Direction, ordered[i].OpenTime)
			} else {
				allowed, _ = filter.AllowTrade(ctx, symbol, ordered[i].OpenTime)
			}
			if !allowed {
				filteredOut++
				i++
				continue
			}
		}

		// Execute on next bar's Open (zero lookahead).
		entryBarIdx := i + 1
		rawEntry := ordered[entryBarIdx].Open
		var actualEntry float64
		if sig.Direction == strategy.DirectionLong {
			actualEntry = rawEntry * (1.0 + adverseEntryRate)
			if actualEntry <= sig.StopLoss || sig.TakeProfit <= actualEntry {
				i++
				continue
			}
		} else {
			actualEntry = rawEntry * (1.0 - adverseEntryRate)
			if actualEntry >= sig.StopLoss || sig.TakeProfit >= actualEntry {
				i++
				continue
			}
		}

		nominalRisk := math.Abs(actualEntry - sig.StopLoss)
		if nominalRisk <= 0 {
			i++
			continue
		}
		riskDollars := equity * cfg.RiskPerTradePct
		if riskDollars <= 0 {
			break
		}
		qty := riskDollars / nominalRisk

		// Simulate trade forward starting from entryBarIdx.
		exitBarIdx := n - 1
		rawExit := ordered[exitBarIdx].Close
		mfe := 0.0
		mae := 0.0

		maxBar := n - 1
		if cfg.MaxHoldBars > 0 && entryBarIdx+cfg.MaxHoldBars < maxBar {
			maxBar = entryBarIdx + cfg.MaxHoldBars
		}

		for j := entryBarIdx; j <= maxBar; j++ {
			bar := ordered[j]
			if sig.Direction == strategy.DirectionLong {
				fav := (bar.High - actualEntry) / nominalRisk
				adv := (actualEntry - bar.Low) / nominalRisk
				if fav > mfe {
					mfe = fav
				}
				if adv > mae {
					mae = adv
				}
				// Conservative tie-breaker: check SL before TP if both touched on same bar.
				if bar.Low <= sig.StopLoss {
					exitBarIdx = j
					rawExit = sig.StopLoss
					break
				}
				if bar.High >= sig.TakeProfit {
					exitBarIdx = j
					rawExit = sig.TakeProfit
					break
				}
			} else {
				fav := (actualEntry - bar.Low) / nominalRisk
				adv := (bar.High - actualEntry) / nominalRisk
				if fav > mfe {
					mfe = fav
				}
				if adv > mae {
					mae = adv
				}
				if bar.High >= sig.StopLoss {
					exitBarIdx = j
					rawExit = sig.StopLoss
					break
				}
				if bar.Low <= sig.TakeProfit {
					exitBarIdx = j
					rawExit = sig.TakeProfit
					break
				}
			}
			if j == maxBar {
				exitBarIdx = j
				rawExit = bar.Close
			}
		}

		var actualExit, grossPnL float64
		if sig.Direction == strategy.DirectionLong {
			actualExit = rawExit * (1.0 - adverseExitRate)
			grossPnL = qty * (actualExit - actualEntry)
		} else {
			actualExit = rawExit * (1.0 + adverseExitRate)
			grossPnL = qty * (actualEntry - actualExit)
		}

		fees := qty * (actualEntry + actualExit) * feeRate
		slippageCost := qty * (math.Abs(actualEntry-rawEntry) + math.Abs(rawExit-actualExit))
		netPnL := grossPnL - fees
		pnlR := netPnL / riskDollars
		equity += netPnL

		trades = append(trades, models.Trade{
			Mode:       "BACKTEST",
			SymbolID:   symbol.ID,
			Side:       string(sig.Direction),
			Quantity:   qty,
			EntryPrice: actualEntry,
			ExitPrice:  actualExit,
			Fees:       fees,
			Slippage:   slippageCost,
			PnL:        netPnL,
			PnLR:       pnlR,
			OpenedAt:   ordered[entryBarIdx].OpenTime.UTC(),
			ClosedAt:   ordered[exitBarIdx].OpenTime.UTC(),
			Regime:     string(sig.Regime),
			MFE:        mfe,
			MAE:        mae,
		})

		i = exitBarIdx + 1
	}

	metrics := ComputeMetrics(trades, cfg.InitialEquity, equity)
	stats := BuildRegimeStats(symbol.ID, timeframe, strat, trades)

	out.Run = models.BacktestRun{
		SymbolID:       symbol.ID,
		ExchangePair:   symbol.ExchangePair,
		Timeframe:      timeframe,
		StrategyID:     strat.ID(),
		StartDate:      startDate,
		EndDate:        endDate,
		TotalTrades:    metrics.TotalTrades,
		WinRate:        metrics.WinRate,
		ExpectancyR:    metrics.ExpectancyR,
		ProfitFactor:   metrics.ProfitFactor,
		MaxDrawdownPct: metrics.MaxDrawdownPct,
		NetPnLPct:      metrics.NetPnLPct,
		CreatedAt:      time.Now().UTC(),
	}
	out.Metrics = metrics
	out.Stats = stats
	out.Trades = trades
	out.FilteredOut = filteredOut
	return out
}

// ComputeMetrics computes Expectancy (E = P_win * AvgWin_R - P_loss * AvgLoss_R),
// Profit Factor, Max Drawdown %, Win Rate, and average MFE/MAE.
func ComputeMetrics(trades []models.Trade, initialEquity, finalEquity float64) Metrics {
	n := len(trades)
	if n == 0 {
		return Metrics{}
	}

	var (
		wins, losses               int
		sumWinR, sumAbsLossR       float64
		grossProfit, grossLoss     float64
		sumMFE, sumMAE             float64
		eq, peakEq, maxDDPct       float64
		cumR, peakR, maxDDR        float64
	)

	if initialEquity <= 0 {
		initialEquity = 10000.0
	}
	eq = initialEquity
	peakEq = initialEquity

	for _, t := range trades {
		sumMFE += t.MFE
		sumMAE += t.MAE
		if t.PnLR > 0 {
			wins++
			sumWinR += t.PnLR
		} else {
			losses++
			sumAbsLossR += math.Abs(t.PnLR)
		}
		if t.PnL > 0 {
			grossProfit += t.PnL
		} else if t.PnL < 0 {
			grossLoss += -t.PnL
		}

		eq += t.PnL
		if eq > peakEq {
			peakEq = eq
		}
		if peakEq > 0 {
			ddPct := (peakEq - eq) / peakEq * 100.0
			if ddPct > maxDDPct {
				maxDDPct = ddPct
			}
		}

		cumR += t.PnLR
		if cumR > peakR {
			peakR = cumR
		}
		if ddR := peakR - cumR; ddR > maxDDR {
			maxDDR = ddR
		}
	}

	pWin := float64(wins) / float64(n)
	pLoss := float64(losses) / float64(n)
	avgWinR := 0.0
	if wins > 0 {
		avgWinR = sumWinR / float64(wins)
	}
	avgLossR := 0.0
	if losses > 0 {
		avgLossR = sumAbsLossR / float64(losses)
	}

	expectancyR := pWin*avgWinR - pLoss*avgLossR

	pf := 0.0
	if grossLoss > 0 {
		pf = grossProfit / grossLoss
	} else if grossProfit > 0 {
		pf = 99.99
	}

	netPnLPct := (finalEquity - initialEquity) / initialEquity * 100.0

	return Metrics{
		TotalTrades:    n,
		WinCount:       wins,
		LossCount:      losses,
		WinRate:        pWin,
		AvgWinR:        avgWinR,
		AvgLossR:       avgLossR,
		ExpectancyR:    expectancyR,
		ProfitFactor:   pf,
		MaxDrawdownPct: maxDDPct,
		MaxDrawdownR:   maxDDR,
		NetPnLPct:      netPnLPct,
		AverageMFE:     sumMFE / float64(n),
		AverageMAE:     sumMAE / float64(n),
	}
}

func BuildRegimeStats(symbolID int64, timeframe string, strat strategy.Strategy, trades []models.Trade) []models.StrategyStat {
	byRegime := make(map[string][]models.Trade)
	order := make([]string, 0)
	for _, t := range trades {
		reg := t.Regime
		if reg == "" {
			reg = string(strategy.RegimeRanging)
		}
		if _, ok := byRegime[reg]; !ok {
			order = append(order, reg)
		}
		byRegime[reg] = append(byRegime[reg], t)
	}

	if len(order) == 0 {
		reg := "ALL"
		if allowed := strat.AllowedRegimes(); len(allowed) > 0 {
			reg = string(allowed[0])
		}
		return []models.StrategyStat{{
			SymbolID:   symbolID,
			Timeframe:  timeframe,
			StrategyID: strat.ID(),
			Regime:     reg,
			IsEnabled:  true,
		}}
	}

	out := make([]models.StrategyStat, 0, len(order))
	for _, reg := range order {
		rt := byRegime[reg]
		m := ComputeMetrics(rt, 10000.0, 10000.0)
		enabled := m.ExpectancyR > 0 || m.SampleSizeZeroOrSmall(len(rt))
		out = append(out, models.StrategyStat{
			SymbolID:     symbolID,
			Timeframe:    timeframe,
			StrategyID:   strat.ID(),
			Regime:       reg,
			SampleSize:   len(rt),
			WinRate:      m.WinRate,
			AvgWinR:      m.AvgWinR,
			AvgLossR:     m.AvgLossR,
			ExpectancyR:  m.ExpectancyR,
			ProfitFactor: m.ProfitFactor,
			MaxDrawdownR: m.MaxDrawdownR,
			IsEnabled:    enabled,
		})
	}
	return out
}

func (m Metrics) SampleSizeZeroOrSmall(sampleSize int) bool {
	return sampleSize < 5
}

func normalizeConfig(cfg Config, asset models.AssetClass) Config {
	def := DefaultConfig(asset)
	if cfg.InitialEquity <= 0 {
		cfg.InitialEquity = def.InitialEquity
	}
	if cfg.RiskPerTradePct <= 0 {
		cfg.RiskPerTradePct = def.RiskPerTradePct
	}
	if cfg.WarmupBars <= 0 {
		cfg.WarmupBars = def.WarmupBars
	}
	if cfg.SlidingLookback <= 0 {
		cfg.SlidingLookback = def.SlidingLookback
	}
	if cfg.MaxHoldBars <= 0 {
		cfg.MaxHoldBars = def.MaxHoldBars
	}
	if cfg.Cost.SpreadBps < 0 || cfg.Cost.FeeBps < 0 || cfg.Cost.SlippageBps < 0 {
		cfg.Cost = def.Cost
	}
	return cfg
}
