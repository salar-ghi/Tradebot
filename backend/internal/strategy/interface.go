package strategy

import (
	"fmt"
	"math"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
)

type StrategyCategory string

const (
	CategoryTechnical    StrategyCategory = "technical"
	CategoryFundamental  StrategyCategory = "fundamental"
	CategoryQuantitative StrategyCategory = "quantitative"
	CategoryOnChain      StrategyCategory = "onchain"
)

type VoteSignal string

const (
	SignalLong    VoteSignal = "LONG"
	SignalShort   VoteSignal = "SHORT"
	SignalNeutral VoteSignal = "NEUTRAL"
)

// PluggableStrategy defines a 100% stateless, self-describing market strategy
// that reads pre-fetched multi-source telemetry from DataSnapshot and produces
// an explainable directional vote with Persian metadata and rationale.
type PluggableStrategy interface {
	ID() string
	Name() string
	NameFA() string
	Category() StrategyCategory
	DescriptionFA() string
	AllowedRegimes() []Regime
	Evaluate(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regime Regime) StrategyVote
}

type StrategyVote struct {
	StrategyID     string           `json:"strategyId"`
	Name           string           `json:"name"`
	NameFA         string           `json:"nameFa"`
	Category       StrategyCategory `json:"category"`
	DescriptionFA  string           `json:"descriptionFa"`
	AllowedRegimes []Regime         `json:"allowedRegimes"`
	RegimeAllowed  bool             `json:"regimeAllowed"`
	Signal         VoteSignal       `json:"signal"`
	Confidence     float64          `json:"confidence"` // 0..100
	Entry          float64          `json:"entry"`
	StopLoss       float64          `json:"stopLoss"`
	TakeProfit     float64          `json:"takeProfit"`
	ExpectedRR     float64          `json:"expectedRR"`
	ReasonFA       string           `json:"reasonFa"`
}

type VoteConsensus struct {
	Signal            VoteSignal `json:"signal"`
	LongVotes         int        `json:"longVotes"`
	ShortVotes        int        `json:"shortVotes"`
	NeutralVotes      int        `json:"neutralVotes"`
	TotalVotes        int        `json:"totalVotes"`
	AverageConfidence float64    `json:"averageConfidence"`
	SummaryFA         string     `json:"summaryFa"`
}

type MultiStrategyResult struct {
	Regime     RegimeResult                        `json:"regime"`
	Votes      []StrategyVote                      `json:"votes"`
	Categories map[StrategyCategory][]StrategyVote `json:"categories"`
	Consensus  VoteConsensus                       `json:"consensus"`
}

// AllPluggableStrategies returns all 16 orthogonal stateless strategies grouped across
// technical (6), fundamental (3), quantitative (5), and onchain/derivatives (2).
func AllPluggableStrategies() []PluggableStrategy {
	return []PluggableStrategy{
		// Technical (6)
		&EMACrossStrategy{},
		&RSIMeanReversionStrategy{},
		&DonchianBreakoutStrategy{},
		&BollingerSqueezeStrategy{},
		&VWAPReversionStrategy{},
		&MTFEMAAlignmentStrategy{},
		// Fundamental (3)
		&MacroNewsFilterStrategy{},
		&MacroTrendBiasStrategy{},
		&InflationTrendBiasStrategy{},
		// Quantitative (5)
		&VolatilityRegimeBreakStrategy{},
		&MarketStructureOBFVGStrategy{},
		&MomentumFactorStrategy{},
		&CorrelationBreakdownStrategy{},
		&ZScoreMeanReversionStrategy{},
		// On-Chain / Derivatives (2)
		&FundingOISentimentStrategy{},
		&OnChainActivitySpikeStrategy{},
	}
}

// LookupPluggableStrategy finds a pluggable strategy by its unique ID.
func LookupPluggableStrategy(id string) (PluggableStrategy, bool) {
	for _, s := range AllPluggableStrategies() {
		if s.ID() == id {
			return s, true
		}
	}
	return nil, false
}

// PluggableRegimeAllowed reports whether regime is among s.AllowedRegimes().
func PluggableRegimeAllowed(s PluggableStrategy, regime Regime) bool {
	for _, r := range s.AllowedRegimes() {
		if r == regime {
			return true
		}
	}
	return false
}

// EvaluateAll runs every registered pluggable strategy against snapshot, pa, and regimeRes
// without side effects, returning individual votes, category buckets, and overall consensus.
func EvaluateAll(snapshot *data.DataSnapshot, pa *priceaction.Analysis, regimeRes RegimeResult) MultiStrategyResult {
	if pa == nil && snapshot != nil && len(snapshot.Candles) >= 15 {
		computed := priceaction.AnalyzeDefault(snapshot.Candles, snapshot.Timeframe)
		pa = &computed
	}
	strategies := AllPluggableStrategies()
	votes := make([]StrategyVote, 0, len(strategies))
	grouped := map[StrategyCategory][]StrategyVote{
		CategoryTechnical:    {},
		CategoryFundamental:  {},
		CategoryQuantitative: {},
		CategoryOnChain:      {},
	}

	var longCnt, shortCnt, neutralCnt int
	var confSum float64

	for _, strat := range strategies {
		vote := strat.Evaluate(snapshot, pa, regimeRes.Regime)
		votes = append(votes, vote)
		grouped[vote.Category] = append(grouped[vote.Category], vote)

		switch vote.Signal {
		case SignalLong:
			longCnt++
		case SignalShort:
			shortCnt++
		default:
			neutralCnt++
		}
		confSum += vote.Confidence
	}

	avgConf := 0.0
	if len(votes) > 0 {
		avgConf = round1(confSum / float64(len(votes)))
	}

	consensusSig := SignalNeutral
	summaryFA := fmt.Sprintf("توافق خنثی (%d خرید، %d فروش، %d خنثی)", longCnt, shortCnt, neutralCnt)
	if longCnt > shortCnt && longCnt >= 2 {
		consensusSig = SignalLong
		summaryFA = fmt.Sprintf("برتری نسبی سیگنال خرید (%d خرید در برابر %d فروش و %d خنثی)", longCnt, shortCnt, neutralCnt)
	} else if shortCnt > longCnt && shortCnt >= 2 {
		consensusSig = SignalShort
		summaryFA = fmt.Sprintf("برتری نسبی سیگنال فروش (%d فروش در برابر %d خرید و %d خنثی)", shortCnt, longCnt, neutralCnt)
	}

	return MultiStrategyResult{
		Regime:     regimeRes,
		Votes:      votes,
		Categories: grouped,
		Consensus: VoteConsensus{
			Signal:            consensusSig,
			LongVotes:         longCnt,
			ShortVotes:        shortCnt,
			NeutralVotes:      neutralCnt,
			TotalVotes:        len(votes),
			AverageConfidence: avgConf,
			SummaryFA:         summaryFA,
		},
	}
}

func neutralVote(s PluggableStrategy, regime Regime, conf float64, reasonFA string) StrategyVote {
	allowed := append([]Regime(nil), s.AllowedRegimes()...)
	return StrategyVote{
		StrategyID:     s.ID(),
		Name:           s.Name(),
		NameFA:         s.NameFA(),
		Category:       s.Category(),
		DescriptionFA:  s.DescriptionFA(),
		AllowedRegimes: allowed,
		RegimeAllowed:  PluggableRegimeAllowed(s, regime),
		Signal:         SignalNeutral,
		Confidence:     clampConf(conf),
		ReasonFA:       reasonFA,
	}
}

func directionalVote(
	s PluggableStrategy,
	regime Regime,
	sig VoteSignal,
	conf, entry, sl, tp float64,
	reasonFA string,
) StrategyVote {
	if sig == SignalNeutral || entry <= 0 || sl <= 0 || tp <= 0 {
		return neutralVote(s, regime, conf, reasonFA)
	}

	var risk, reward float64
	if sig == SignalLong {
		risk = entry - sl
		reward = tp - entry
	} else {
		risk = sl - entry
		reward = entry - tp
	}
	if risk <= 0 || reward <= 0 {
		return neutralVote(s, regime, 25, "پارامترهای ریسک به ریوارد معتبر نیستند و رای به خنثی تغییر یافت")
	}

	rr := math.Round((reward/risk)*100) / 100
	allowed := append([]Regime(nil), s.AllowedRegimes()...)
	return StrategyVote{
		StrategyID:     s.ID(),
		Name:           s.Name(),
		NameFA:         s.NameFA(),
		Category:       s.Category(),
		DescriptionFA:  s.DescriptionFA(),
		AllowedRegimes: allowed,
		RegimeAllowed:  PluggableRegimeAllowed(s, regime),
		Signal:         sig,
		Confidence:     clampConf(conf),
		Entry:          entry,
		StopLoss:       sl,
		TakeProfit:     tp,
		ExpectedRR:     rr,
		ReasonFA:       reasonFA,
	}
}

func clampConf(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return round1(v)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func adjustRegimeConfidence(s PluggableStrategy, regime Regime, base float64) float64 {
	if PluggableRegimeAllowed(s, regime) {
		return clampConf(base)
	}
	if regime == RegimeHighVolatility {
		return clampConf(base - 18)
	}
	return clampConf(base - 10)
}

func snapshotCandles(snapshot *data.DataSnapshot, minBars int) ([]models.Candle, bool) {
	if snapshot == nil || len(snapshot.Candles) < minBars {
		return nil, false
	}
	return snapshot.Candles, true
}

func snapshotPA(snapshot *data.DataSnapshot, pa *priceaction.Analysis) priceaction.Analysis {
	if pa != nil {
		return *pa
	}
	if snapshot != nil && len(snapshot.Candles) >= 15 {
		return priceaction.AnalyzeDefault(snapshot.Candles, snapshot.Timeframe)
	}
	return priceaction.Analysis{Bias: priceaction.DirectionNeutral}
}

func snapshotRefTime(snapshot *data.DataSnapshot) time.Time {
	if snapshot != nil && !snapshot.CapturedAt.IsZero() {
		return snapshot.CapturedAt.UTC()
	}
	if snapshot != nil && len(snapshot.Candles) > 0 {
		return snapshot.Candles[len(snapshot.Candles)-1].OpenTime.UTC()
	}
	return time.Now().UTC()
}

func snapshotATR(candles []models.Candle, pa priceaction.Analysis) float64 {
	if v, ok := ATR(candles, 14); ok && v > 0 {
		return v
	}
	if pa.ATR > 0 {
		return pa.ATR
	}
	if len(candles) == 0 {
		return 0
	}
	last := candles[len(candles)-1]
	return math.Max(last.High-last.Low, last.Close*0.002)
}

func boundedSL(entry, rawSL, atr, minATRMult, maxATRMult float64, dir VoteSignal) float64 {
	if atr <= 0 {
		atr = math.Max(entry*0.005, 1e-6)
	}
	minRisk := minATRMult * atr
	maxRisk := maxATRMult * atr
	if dir == SignalLong {
		risk := entry - rawSL
		if risk < minRisk {
			risk = minRisk
		}
		if risk > maxRisk {
			risk = maxRisk
		}
		return entry - risk
	}
	risk := rawSL - entry
	if risk < minRisk {
		risk = minRisk
	}
	if risk > maxRisk {
		risk = maxRisk
	}
	return entry + risk
}

func targetFromRisk(entry, sl, rr float64, dir VoteSignal) float64 {
	if dir == SignalLong {
		risk := entry - sl
		return entry + rr*risk
	}
	risk := sl - entry
	return entry - rr*risk
}
