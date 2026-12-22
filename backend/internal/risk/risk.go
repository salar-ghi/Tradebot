package risk

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"tradebot/internal/models"
)

const (
	DefaultMaxPairCorrelation = 0.75
	HWMThrottleDrawdownPct    = -5.0 // cut per-trade risk in half at or below -5% from HWM
	HWMRecoverDrawdownPct     = -2.0 // restore full risk once recovered above -2% from HWM
)

type Config struct {
	RiskPerTradePct     float64 // fractional equity risk per trade (clamped to [0.005, 0.01])
	MinExpectedRR       float64 // minimum allowed R:R (default 2.0)
	MaxOpenPositions    int     // maximum concurrent open positions (default 3)
	DailyMaxDrawdownPct float64 // circuit breaker daily loss % (default 2.5)
	MaxPairCorrelation  float64 // reject same-direction entry when 30-bar return corr > threshold (default 0.75)
}

func DefaultConfig() Config {
	return Config{
		RiskPerTradePct:     0.0075, // 0.75% (within 0.5% - 1.0%)
		MinExpectedRR:       2.0,
		MaxOpenPositions:    3,
		DailyMaxDrawdownPct: 2.5,
		MaxPairCorrelation:  DefaultMaxPairCorrelation,
	}
}

type OpenPosition struct {
	Symbol  models.Symbol
	Side    string          // "LONG" | "SHORT"
	Candles []models.Candle // optional recent OHLCV candles for live 30-bar return correlation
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
	CandidateCandles   []models.Candle // optional recent OHLCV candles for live 30-bar return correlation
	Now                time.Time
}

type OrderCheckResult struct {
	Approved              bool    `json:"approved"`
	Reason                string  `json:"reason"`
	Quantity              float64 `json:"quantity"`
	RiskDollars           float64 `json:"riskDollars"`
	RiskPct               float64 `json:"riskPct"`
	RiskScaler            float64 `json:"riskScaler"`
	HWMEquity             float64 `json:"hwmEquity"`
	HWMDrawdownPct        float64 `json:"hwmDrawdownPct"`
	DailyPnLPct           float64 `json:"dailyPnlPct"`
	CircuitBreakerTripped bool    `json:"circuitBreakerTripped"`
	CorrelationBucket     string  `json:"correlationBucket,omitempty"`
}

type Manager struct {
	cfg               Config
	mu                sync.Mutex
	hwmEquity         float64
	drawdownThrottled bool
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
	if cfg.MaxPairCorrelation <= 0 || cfg.MaxPairCorrelation > 1.0 {
		cfg.MaxPairCorrelation = def.MaxPairCorrelation
	}
	return &Manager{cfg: cfg}
}

func (m *Manager) Config() Config {
	return m.cfg
}

// UpdateEquity updates the portfolio High-Water Mark (HWM) and applies the hysteresis
// equity-curve risk throttle: cuts risk to 0.5x at >= 5% drawdown from HWM until equity
// recovers above -2% from HWM.
func (m *Manager) UpdateEquity(equity float64) (hwm, drawdownPct, scaler float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if equity > m.hwmEquity {
		m.hwmEquity = equity
	}
	hwm = m.hwmEquity
	if hwm > 0 {
		drawdownPct = ((equity - hwm) / hwm) * 100.0
	}
	if drawdownPct <= HWMThrottleDrawdownPct {
		m.drawdownThrottled = true
	} else if m.drawdownThrottled && drawdownPct > HWMRecoverDrawdownPct {
		m.drawdownThrottled = false
	}
	if m.drawdownThrottled {
		return hwm, drawdownPct, 0.5
	}
	return hwm, drawdownPct, 1.0
}

func (m *Manager) HighWaterMark() (hwm float64, throttled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hwmEquity, m.drawdownThrottled
}

// ReturnCorrelation30 computes sample Pearson correlation over the trailing 30 aligned
// close-to-close percentage returns of candle series a and b.
func ReturnCorrelation30(a, b []models.Candle) (float64, bool) {
	if len(a) < 31 || len(b) < 31 {
		return 0, false
	}
	bByTS := make(map[int64]float64, len(b))
	for _, c := range b {
		if c.Close > 0 {
			bByTS[c.OpenTime.UTC().Unix()] = c.Close
		}
	}
	pairedA := make([]float64, 0, len(a))
	pairedB := make([]float64, 0, len(a))
	for _, c := range a {
		if c.Close <= 0 {
			continue
		}
		if bc, ok := bByTS[c.OpenTime.UTC().Unix()]; ok {
			pairedA = append(pairedA, c.Close)
			pairedB = append(pairedB, bc)
		}
	}
	if len(pairedA) < 31 {
		return 0, false
	}
	rA := make([]float64, 0, len(pairedA)-1)
	rB := make([]float64, 0, len(pairedB)-1)
	for i := 1; i < len(pairedA); i++ {
		if pairedA[i-1] > 0 && pairedB[i-1] > 0 {
			rA = append(rA, (pairedA[i]-pairedA[i-1])/pairedA[i-1])
			rB = append(rB, (pairedB[i]-pairedB[i-1])/pairedB[i-1])
		}
	}
	if len(rA) < 30 {
		return 0, false
	}
	xs := rA[len(rA)-30:]
	ys := rB[len(rB)-30:]
	var sumX, sumY float64
	for i := 0; i < 30; i++ {
		sumX += xs[i]
		sumY += ys[i]
	}
	meanX := sumX / 30.0
	meanY := sumY / 30.0
	var cov, varX, varY float64
	for i := 0; i < 30; i++ {
		dx := xs[i] - meanX
		dy := ys[i] - meanY
		cov += dx * dy
		varX += dx * dx
		varY += dy * dy
	}
	denom := math.Sqrt(varX * varY)
	if denom <= 1e-12 {
		return 0, false
	}
	r := cov / denom
	if r > 1 {
		r = 1
	} else if r < -1 {
		r = -1
	}
	return r, true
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
	hwm, hwmDDPct, riskScaler := m.UpdateEquity(req.Equity)

	stopDist := math.Abs(req.EntryPrice - req.StopLoss)
	if stopDist <= 0 || req.EntryPrice <= 0 {
		return OrderCheckResult{Approved: false, Reason: "invalid entry or stop-loss distance", DailyPnLPct: dailyPct, RiskScaler: riskScaler, HWMEquity: hwm, HWMDrawdownPct: hwmDDPct}
	}

	if dir == "LONG" && !(req.StopLoss < req.EntryPrice && req.TakeProfit > req.EntryPrice) {
		return OrderCheckResult{Approved: false, Reason: "invalid LONG SL/TP bounds", DailyPnLPct: dailyPct, RiskScaler: riskScaler, HWMEquity: hwm, HWMDrawdownPct: hwmDDPct}
	}
	if dir == "SHORT" && !(req.StopLoss > req.EntryPrice && req.TakeProfit < req.EntryPrice) {
		return OrderCheckResult{Approved: false, Reason: "invalid SHORT SL/TP bounds", DailyPnLPct: dailyPct, RiskScaler: riskScaler, HWMEquity: hwm, HWMDrawdownPct: hwmDDPct}
	}

	actualRR := math.Abs(req.TakeProfit-req.EntryPrice) / stopDist
	effectiveRR := math.Min(req.ExpectedRR, actualRR)
	if req.ExpectedRR < m.cfg.MinExpectedRR || actualRR < m.cfg.MinExpectedRR-1e-9 {
		return OrderCheckResult{
			Approved:       false,
			Reason:         fmt.Sprintf("expected R:R %.2f below minimum %.2f", effectiveRR, m.cfg.MinExpectedRR),
			DailyPnLPct:    dailyPct,
			RiskScaler:     riskScaler,
			HWMEquity:      hwm,
			HWMDrawdownPct: hwmDDPct,
		}
	}

	if dailyPct <= -m.cfg.DailyMaxDrawdownPct {
		nextUTC := req.Now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		return OrderCheckResult{
			Approved:              false,
			Reason:                fmt.Sprintf("daily drawdown circuit breaker triggered (%.2f%% <= -%.2f%%); paused until %s", dailyPct, m.cfg.DailyMaxDrawdownPct, nextUTC.Format(time.RFC3339)),
			DailyPnLPct:           dailyPct,
			CircuitBreakerTripped: true,
			RiskScaler:            riskScaler,
			HWMEquity:             hwm,
			HWMDrawdownPct:        hwmDDPct,
		}
	}

	if len(req.OpenPositions) >= m.cfg.MaxOpenPositions {
		return OrderCheckResult{
			Approved:       false,
			Reason:         fmt.Sprintf("max open positions reached (%d/%d)", len(req.OpenPositions), m.cfg.MaxOpenPositions),
			DailyPnLPct:    dailyPct,
			RiskScaler:     riskScaler,
			HWMEquity:      hwm,
			HWMDrawdownPct: hwmDDPct,
		}
	}

	for _, pos := range req.OpenPositions {
		if strings.EqualFold(pos.Symbol.ExchangePair, req.Symbol.ExchangePair) {
			return OrderCheckResult{
				Approved:       false,
				Reason:         fmt.Sprintf("position already open on %s", req.Symbol.ExchangePair),
				DailyPnLPct:    dailyPct,
				RiskScaler:     riskScaler,
				HWMEquity:      hwm,
				HWMDrawdownPct: hwmDDPct,
			}
		}
		if strings.EqualFold(pos.Side, dir) && len(req.CandidateCandles) > 0 && len(pos.Candles) > 0 {
			if corr, ok := ReturnCorrelation30(req.CandidateCandles, pos.Candles); ok && corr > m.cfg.MaxPairCorrelation {
				return OrderCheckResult{
					Approved:          false,
					Reason:            fmt.Sprintf("live 30-bar return correlation %.2f > %.2f with open %s (%s)", corr, m.cfg.MaxPairCorrelation, pos.Symbol.ExchangePair, pos.Side),
					DailyPnLPct:       dailyPct,
					RiskScaler:        riskScaler,
					HWMEquity:         hwm,
					HWMDrawdownPct:    hwmDDPct,
					CorrelationBucket: bucket,
				}
			}
		}
		if CorrelationBucket(pos.Symbol, pos.Side) == bucket {
			return OrderCheckResult{
				Approved:          false,
				Reason:            fmt.Sprintf("correlated %s exposure already open via %s (%s)", bucket, pos.Symbol.ExchangePair, pos.Side),
				DailyPnLPct:       dailyPct,
				RiskScaler:        riskScaler,
				HWMEquity:         hwm,
				HWMDrawdownPct:    hwmDDPct,
				CorrelationBucket: bucket,
			}
		}
	}

	// Fixed fractional ATR-aware sizing bounded strictly to [0.5%, 1.0%],
	// then scaled by the HWM equity-curve risk throttle (0.5x when drawdown >= 5% from HWM).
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

	effectiveRiskFrac := riskFrac * riskScaler
	riskDollars := req.Equity * effectiveRiskFrac
	qty := riskDollars / unitRisk

	return OrderCheckResult{
		Approved:          true,
		Reason:            "approved",
		Quantity:          qty,
		RiskDollars:       riskDollars,
		RiskPct:           effectiveRiskFrac * 100.0,
		RiskScaler:        riskScaler,
		HWMEquity:         hwm,
		HWMDrawdownPct:    hwmDDPct,
		DailyPnLPct:       dailyPct,
		CorrelationBucket: bucket,
	}
}
