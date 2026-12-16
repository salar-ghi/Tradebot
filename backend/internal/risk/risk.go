package risk

import (
	"fmt"
	"math"
	"strings"
	"time"

	"tradebot/internal/models"
)

type Config struct {
	RiskPerTradePct     float64 // fractional equity risk per trade (clamped to [0.005, 0.01])
	MinExpectedRR       float64 // minimum allowed R:R (default 2.0)
	MaxOpenPositions    int     // maximum concurrent open positions (default 3)
	DailyMaxDrawdownPct float64 // circuit breaker daily loss % (default 2.5)
}

func DefaultConfig() Config {
	return Config{
		RiskPerTradePct:     0.0075, // 0.75% (within 0.5% - 1.0%)
		MinExpectedRR:       2.0,
		MaxOpenPositions:    3,
		DailyMaxDrawdownPct: 2.5,
	}
}

type OpenPosition struct {
	Symbol models.Symbol
	Side   string // "LONG" | "SHORT"
}

type OrderCheckRequest struct {
	Symbol             models.Symbol
	Direction          string // "LONG" | "SHORT"
	EntryPrice         float64
	StopLoss           float64
	TakeProfit         float64
	ATR                float64 // optional ATR(14) for volatility-adjusted sizing
	ExpectedRR         float64
	Confidence         float64
	Equity             float64
	DailyClosedPnL     float64
	DailyUnrealizedPnL float64
	OpenPositions      []OpenPosition
	Now                time.Time
}

type OrderCheckResult struct {
	Approved              bool    `json:"approved"`
	Reason                string  `json:"reason"`
	Quantity              float64 `json:"quantity"`
	RiskDollars           float64 `json:"riskDollars"`
	RiskPct               float64 `json:"riskPct"`
	DailyPnLPct           float64 `json:"dailyPnlPct"`
	CircuitBreakerTripped bool    `json:"circuitBreakerTripped"`
	CorrelationBucket     string  `json:"correlationBucket,omitempty"`
}

type Manager struct {
	cfg Config
}

func NewManager(cfg Config) *Manager {
	def := DefaultConfig()
	if cfg.RiskPerTradePct <= 0 {
		cfg.RiskPerTradePct = def.RiskPerTradePct
	}
	if cfg.RiskPerTradePct < 0.005 {
		cfg.RiskPerTradePct = 0.005
	}
	if cfg.RiskPerTradePct > 0.01 {
		cfg.RiskPerTradePct = 0.01
	}
	if cfg.MinExpectedRR <= 0 {
		cfg.MinExpectedRR = def.MinExpectedRR
	}
	if cfg.MaxOpenPositions <= 0 {
		cfg.MaxOpenPositions = def.MaxOpenPositions
	}
	if cfg.DailyMaxDrawdownPct <= 0 {
		cfg.DailyMaxDrawdownPct = def.DailyMaxDrawdownPct
	}
	return &Manager{cfg: cfg}
}

func (m *Manager) Config() Config {
	return m.cfg
}

// CorrelationBucket classifies directional macro exposure into USD/BTC groups
// so correlated positions in the same direction are blocked.
func CorrelationBucket(sym models.Symbol, direction string) string {
	dir := strings.ToUpper(strings.TrimSpace(direction))
	pair := strings.ToUpper(strings.TrimSpace(sym.ExchangePair))

	if sym.AssetClass == models.AssetCrypto {
		if dir == "SHORT" {
			return "BTC_SHORT"
		}
		return "BTC_LONG"
	}

	// Forex & USD-quoted commodities: check whether USD is base or quote.
	usdBase := strings.HasPrefix(pair, "USD")
	if usdBase {
		if dir == "SHORT" {
			return "USD_SHORT"
		}
		return "USD_LONG"
	}
	// Quote is USD (e.g., EURUSD=X, GBPUSD=X, GC=F, SI=F, CL=F): LONG means short USD.
	if dir == "SHORT" {
		return "USD_LONG"
	}
	return "USD_SHORT"
}

func DailyDrawdownPct(equity, dailyClosedPnL, dailyUnrealizedPnL float64) float64 {
	startOfDay := equity - dailyClosedPnL
	if startOfDay <= 0 {
		startOfDay = equity
	}
	if startOfDay <= 0 {
		return 0
	}
	return ((dailyClosedPnL + dailyUnrealizedPnL) / startOfDay) * 100.0
}

func (m *Manager) EvaluateOrder(req OrderCheckRequest) OrderCheckResult {
	dir := strings.ToUpper(strings.TrimSpace(req.Direction))
	dailyPct := DailyDrawdownPct(req.Equity, req.DailyClosedPnL, req.DailyUnrealizedPnL)
	bucket := CorrelationBucket(req.Symbol, dir)

	if req.Equity <= 0 {
		return OrderCheckResult{Approved: false, Reason: "insufficient equity", DailyPnLPct: dailyPct}
	}

	stopDist := math.Abs(req.EntryPrice - req.StopLoss)
	if stopDist <= 0 || req.EntryPrice <= 0 {
		return OrderCheckResult{Approved: false, Reason: "invalid entry or stop-loss distance", DailyPnLPct: dailyPct}
	}

	if dir == "LONG" && !(req.StopLoss < req.EntryPrice && req.TakeProfit > req.EntryPrice) {
		return OrderCheckResult{Approved: false, Reason: "invalid LONG SL/TP bounds", DailyPnLPct: dailyPct}
	}
	if dir == "SHORT" && !(req.StopLoss > req.EntryPrice && req.TakeProfit < req.EntryPrice) {
		return OrderCheckResult{Approved: false, Reason: "invalid SHORT SL/TP bounds", DailyPnLPct: dailyPct}
	}

	actualRR := math.Abs(req.TakeProfit-req.EntryPrice) / stopDist
	effectiveRR := math.Min(req.ExpectedRR, actualRR)
	if req.ExpectedRR < m.cfg.MinExpectedRR || actualRR < m.cfg.MinExpectedRR-1e-9 {
		return OrderCheckResult{
			Approved:    false,
			Reason:      fmt.Sprintf("expected R:R %.2f below minimum %.2f", effectiveRR, m.cfg.MinExpectedRR),
			DailyPnLPct: dailyPct,
		}
	}

	if dailyPct <= -m.cfg.DailyMaxDrawdownPct {
		nextUTC := req.Now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		return OrderCheckResult{
			Approved:              false,
			Reason:                fmt.Sprintf("daily drawdown circuit breaker triggered (%.2f%% <= -%.2f%%); paused until %s", dailyPct, m.cfg.DailyMaxDrawdownPct, nextUTC.Format(time.RFC3339)),
			DailyPnLPct:           dailyPct,
			CircuitBreakerTripped: true,
		}
	}

	if len(req.OpenPositions) >= m.cfg.MaxOpenPositions {
		return OrderCheckResult{
			Approved:    false,
			Reason:      fmt.Sprintf("max open positions reached (%d/%d)", len(req.OpenPositions), m.cfg.MaxOpenPositions),
			DailyPnLPct: dailyPct,
		}
	}

	for _, pos := range req.OpenPositions {
		if strings.EqualFold(pos.Symbol.ExchangePair, req.Symbol.ExchangePair) {
			return OrderCheckResult{
				Approved:    false,
				Reason:      fmt.Sprintf("position already open on %s", req.Symbol.ExchangePair),
				DailyPnLPct: dailyPct,
			}
		}
		if CorrelationBucket(pos.Symbol, pos.Side) == bucket {
			return OrderCheckResult{
				Approved:          false,
				Reason:            fmt.Sprintf("correlated %s exposure already open via %s (%s)", bucket, pos.Symbol.ExchangePair, pos.Side),
				DailyPnLPct:       dailyPct,
				CorrelationBucket: bucket,
			}
		}
	}

	// Fixed fractional ATR-aware sizing bounded strictly to [0.5%, 1.0%].
	// Confidence is standardized strictly on [0..100].
	riskFrac := m.cfg.RiskPerTradePct
	if req.Confidence > 0 {
		clamped := math.Min(100.0, math.Max(0.0, req.Confidence)) / 100.0
		scaled := 0.005 + 0.005*clamped
		riskFrac = math.Min(0.01, math.Max(0.005, (riskFrac+scaled)/2.0))
	}
	unitRisk := stopDist
	if req.ATR > 0 {
		// Enforce a volatility floor (0.5 * ATR) so tight stops never cause oversized leverage,
		// and throttle risk fraction down inside [0.5%, 1.0%] when ATR% exceeds 2.5%.
		if floor := 0.5 * req.ATR; floor > unitRisk {
			unitRisk = floor
		}
		atrPct := (req.ATR / req.EntryPrice) * 100.0
		if atrPct > 2.5 {
			penalty := math.Min(0.0035, (atrPct-2.5)*0.0007)
			riskFrac -= penalty
		}
	}
	if riskFrac < 0.005 {
		riskFrac = 0.005
	} else if riskFrac > 0.01 {
		riskFrac = 0.01
	}

	riskDollars := req.Equity * riskFrac
	qty := riskDollars / unitRisk

	return OrderCheckResult{
		Approved:          true,
		Reason:            "approved",
		Quantity:          qty,
		RiskDollars:       riskDollars,
		RiskPct:           riskFrac * 100.0,
		DailyPnLPct:       dailyPct,
		CorrelationBucket: bucket,
	}
}
