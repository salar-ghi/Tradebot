package meta

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/models"
	"tradebot/internal/priceaction"
	"tradebot/internal/strategy"
)

const (
	MinRollingExpectancyR   = 0.15
	MinConsensusMargin      = 0.15
	MinStatsSampleSize      = 10
	ProvisionalWeightFactor = 0.5
)

type Store interface {
	GetStrategyStat(ctx context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyStat, error)
	ListValidationRuns(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error)
}

type DecisionSignal string

const (
	DecisionLong    DecisionSignal = "LONG"
	DecisionShort   DecisionSignal = "SHORT"
	DecisionNoTrade DecisionSignal = "NO_TRADE"
)

type StrategyTrustStatus string

const (
	StatusTrusted  StrategyTrustStatus = "TRUSTED"
	StatusDisabled StrategyTrustStatus = "DISABLED"
)

type StrategyDecision struct {
	StrategyID            string                    `json:"strategyId"`
	Name                  string                    `json:"name"`
	NameFA                string                    `json:"nameFa"`
	Category              strategy.StrategyCategory `json:"category"`
	DescriptionFA         string                    `json:"descriptionFa"`
	Status                StrategyTrustStatus       `json:"status"`
	Provisional           bool                      `json:"provisional"`
	LivePaperRequired     bool                      `json:"livePaperRequired,omitempty"`
	Vote                  strategy.VoteSignal       `json:"vote"`
	RawConfidence         float64                   `json:"rawConfidence"`
	Weight                float64                   `json:"weight"`
	RegimeMatched         bool                      `json:"regimeMatched"`
	StatisticallyApproved bool                      `json:"statisticallyApproved"`
	OOSSharpe             float64                   `json:"oosSharpe"`
	OOSProfitFactor       float64                   `json:"oosProfitFactor"`
	MonteCarloP95DD       float64                   `json:"monteCarloP95Drawdown"`
	RollingSampleSize     int                       `json:"rollingSampleSize"`
	RollingExpectancyR    float64                   `json:"rollingExpectancyR"`
	Entry                 float64                   `json:"entry,omitempty"`
	StopLoss              float64                   `json:"stopLoss,omitempty"`
	TakeProfit            float64                   `json:"takeProfit,omitempty"`
	ExpectedRR            float64                   `json:"expectedRR,omitempty"`
	StrategyReasonFA      string                    `json:"strategyReasonFa"`
	ReasonFA              string                    `json:"reasonFa"`
}

type ConsensusDecision struct {
	Symbol             models.Symbol                                        `json:"symbol"`
	Timeframe          string                                               `json:"timeframe"`
	Regime             strategy.RegimeResult                                `json:"regime"`
	RegimeGroup        string                                               `json:"regimeGroup"`
	PriceActionBias    priceaction.Direction                                `json:"priceActionBias"`
	Decision           DecisionSignal                                       `json:"decision"`
	Confidence         float64                                              `json:"confidence"` // 0..100
	Entry              float64                                              `json:"entry,omitempty"`
	StopLoss           float64                                              `json:"stopLoss,omitempty"`
	TakeProfit         float64                                              `json:"takeProfit,omitempty"`
	ExpectedRR         float64                                              `json:"expectedRR,omitempty"`
	LongWeight         float64                                              `json:"longWeight"`
	ShortWeight        float64                                              `json:"shortWeight"`
	TrustedCount       int                                                  `json:"trustedCount"`
	DisabledCount      int                                                  `json:"disabledCount"`
	TrustedStrategies  []string                                             `json:"trustedStrategies"`
	DisabledStrategies []string                                             `json:"disabledStrategies"`
	WinningStrategyID  string                                               `json:"winningStrategyId,omitempty"`
	ReasonFA           string                                               `json:"reasonFa"`
	Strategies         []StrategyDecision                                   `json:"strategies"`
	Votes              []strategy.StrategyVote                              `json:"votes"`
	Categories         map[strategy.StrategyCategory][]strategy.StrategyVote `json:"categories"`
	EvaluatedAt        time.Time                                            `json:"evaluatedAt"`
}

type Selector struct {
	store Store
}

func NewSelector(store Store) *Selector {
	return &Selector{store: store}
}

func RegimeGroup(r strategy.Regime) string {
	switch r {
	case strategy.RegimeTrendingUp, strategy.RegimeTrendingDown:
		return "TRENDING"
	case strategy.RegimeHighVolatility:
		return "HIGH_VOLATILITY"
	default:
		return "RANGING"
	}
}

func RegimeFA(r strategy.Regime) string {
	switch r {
	case strategy.RegimeTrendingUp:
		return "روند صعودی"
	case strategy.RegimeTrendingDown:
		return "روند نزولی"
	case strategy.RegimeHighVolatility:
		return "نوسان شدید"
	default:
		return "رنج / خنثی"
	}
}

// Evaluate assesses all pluggable strategies against current Market Regime, latest
// dbo.ValidationRuns approval status, and rolling dbo.StrategyStats in the active regime.
// Strategies approved in ValidationRuns that match the active Regime are provisionally trusted
// with a 0.5x weight during cold start (fewer than 10 resolved trades); once >= 10 trades exist,
// ExpectancyR >= 0.15 is strictly enforced.
func (sel *Selector) Evaluate(
	ctx context.Context,
	snap *data.DataSnapshot,
	pa *priceaction.Analysis,
	regimeRes strategy.RegimeResult,
) (ConsensusDecision, error) {
	now := time.Now().UTC()
	var sym models.Symbol
	tf := ""
	if snap != nil {
		sym = snap.Symbol
		tf = snap.Timeframe
		if !snap.CapturedAt.IsZero() {
			now = snap.CapturedAt.UTC()
		}
	}

	paBias := priceaction.DirectionNeutral
	if pa != nil {
		paBias = pa.Bias
	}

	multi := strategy.EvaluateAll(snap, pa, regimeRes)

	latestValByStrat := make(map[string]db.ValidationRun)
	if sel != nil && sel.store != nil && sym.ID > 0 {
		runs, err := sel.store.ListValidationRuns(ctx, sym.ID, tf, "", 200)
		if err != nil {
			return ConsensusDecision{}, fmt.Errorf("load validation runs: %w", err)
		}
		for _, r := range runs {
			if _, exists := latestValByStrat[r.StrategyID]; !exists {
				latestValByStrat[r.StrategyID] = r
			}
		}
	}

	pluggableByID := make(map[string]strategy.PluggableStrategy, len(multi.Votes))
	for _, s := range strategy.AllPluggableStrategies() {
		pluggableByID[s.ID()] = s
	}

	decisions := make([]StrategyDecision, 0, len(multi.Votes))
	trustedIDs := make([]string, 0)
	disabledIDs := make([]string, 0)

	var (
		longWeight, shortWeight   float64
		longConfW, shortConfW     float64
		bestLongWeight            float64
		bestShortWeight           float64
		bestLongVote              strategy.StrategyVote
		bestShortVote             strategy.StrategyVote
	)

	regNameFA := RegimeFA(regimeRes.Regime)

	for _, vote := range multi.Votes {
		s := pluggableByID[vote.StrategyID]
		regimeMatched := vote.RegimeAllowed
		if s != nil {
			regimeMatched = strategy.PluggableRegimeAllowed(s, regimeRes.Regime)
		}

		valRun, hasVal := latestValByStrat[vote.StrategyID]
		statApproved := hasVal && valRun.Approved
		livePaper := hasVal && (isLivePaperRequiredRun(valRun) || (!valRun.Approved && strings.TrimSpace(valRun.RejectionReasonFA) == "" && isLivePaperRequiredStrategy(vote.StrategyID)))

		var stat *models.StrategyStat
		if sel != nil && sel.store != nil && sym.ID > 0 {
			loaded, err := sel.store.GetStrategyStat(ctx, sym.ID, tf, vote.StrategyID, string(regimeRes.Regime))
			if err != nil {
				return ConsensusDecision{}, fmt.Errorf("load strategy stat %s: %w", vote.StrategyID, err)
			}
			stat = loaded
		}

		var failReasons []string
		if !hasVal {
			failReasons = append(failReasons, "هنوز در آزمون آماری (ValidationRuns) ارزیابی نشده است")
		} else if !valRun.Approved && !livePaper {
			rej := strings.TrimSpace(valRun.RejectionReasonFA)
			if rej == "" {
				rej = "معیارهای آماری اعتبارسنجی را کسب نکرده است"
			}
			failReasons = append(failReasons, "در اعتبارسنجی آماری رد شده ("+rej+")")
		}
		if !regimeMatched {
			failReasons = append(failReasons, fmt.Sprintf("با رژیم فعلی «%s» هم‌خوانی ندارد", regNameFA))
		}

		var sampleSize int
		var expR float64
		provisional := false
		if stat == nil {
			provisional = true
		} else {
			sampleSize = stat.SampleSize
			expR = stat.ExpectancyR
			if !stat.IsEnabled {
				failReasons = append(failReasons, fmt.Sprintf("در جدول StrategyStats برای رژیم «%s» غیرفعال شده است (Expectancy=%.2fR)", regNameFA, stat.ExpectancyR))
			} else if stat.SampleSize < MinStatsSampleSize {
				provisional = true
			} else if stat.ExpectancyR < MinRollingExpectancyR {
				failReasons = append(failReasons, fmt.Sprintf("امید ریاضی غلتان در رژیم «%s» برابر %.2fR و کمتر از حداقل %.2fR است", regNameFA, stat.ExpectancyR, MinRollingExpectancyR))
			}
		}

		sd := StrategyDecision{
			StrategyID:            vote.StrategyID,
			Name:                  vote.Name,
			NameFA:                vote.NameFA,
			Category:              vote.Category,
			DescriptionFA:         vote.DescriptionFA,
			LivePaperRequired:     livePaper,
			Vote:                  vote.Signal,
			RawConfidence:         vote.Confidence,
			RegimeMatched:         regimeMatched,
			StatisticallyApproved: statApproved,
			OOSSharpe:             valRun.OOSSharpe,
			OOSProfitFactor:       valRun.OOSProfitFactor,
			MonteCarloP95DD:       valRun.MonteCarloP95Drawdown,
			RollingSampleSize:     sampleSize,
			RollingExpectancyR:    expR,
			Entry:                 vote.Entry,
			StopLoss:              vote.StopLoss,
			TakeProfit:            vote.TakeProfit,
			ExpectedRR:            vote.ExpectedRR,
			StrategyReasonFA:      vote.ReasonFA,
		}

		if len(failReasons) > 0 {
			sd.Status = StatusDisabled
			sd.Provisional = false
			sd.Weight = 0
			sd.ReasonFA = "غیرفعال توسط متا-استراتژی: " + strings.Join(failReasons, "؛ ")
			disabledIDs = append(disabledIDs, vote.StrategyID)
			decisions = append(decisions, sd)
			continue
		}

		// Trusted: combine Walk-Forward Sharpe, Profit Factor, rolling ExpectancyR (or 0.5x cold-start provisional), and vote confidence.
		sharpeFactor := clampFloat(valRun.OOSSharpe/1.5, 0.8, 2.0)
		pfFactor := clampFloat(valRun.OOSProfitFactor/1.3, 0.8, 1.6)
		expFactor := 1.0
		if !provisional {
			expFactor = clampFloat(expR/MinRollingExpectancyR, 1.0, 2.5)
		}
		confScale := 0.5 + 0.5*(clampFloat(vote.Confidence, 0, 100)/100.0)
		rawWeight := sharpeFactor * pfFactor * expFactor * confScale
		if provisional {
			rawWeight *= ProvisionalWeightFactor
		}
		weight := round2(rawWeight)

		sd.Status = StatusTrusted
		sd.Provisional = provisional
		sd.Weight = weight
		if livePaper && provisional {
			sd.ReasonFA = fmt.Sprintf(
				"مورد اعتماد موقت (LIVE_PAPER_REQUIRED · آزمایشی 0.5x، وزن %.2f): هم‌راستا با رژیم «%s»؛ با %d معامله ثبت‌شده در انتظار تکمیل حداقل %d نمونه برای ارزیابی قطعی Expectancy >= %.2fR.",
				weight, regNameFA, sampleSize, MinStatsSampleSize, MinRollingExpectancyR,
			)
		} else if livePaper {
			sd.ReasonFA = fmt.Sprintf(
				"مورد اعتماد متا-استراتژی (LIVE_PAPER_REQUIRED، وزن %.2f): هم‌راستایی رژیم «%s» و عملکرد زنده/آزمایشی تاییدشده (Expectancy=%.2fR از %d نمونه).",
				weight, regNameFA, expR, sampleSize,
			)
		} else if provisional {
			sd.ReasonFA = fmt.Sprintf(
				"مورد اعتماد موقت متا-استراتژی (Provisional 0.5x، وزن %.2f): تایید آماری (Sharpe=%.2f، PF=%.2f، MC DD=%.1f%%) و هم‌راستایی رژیم «%s»؛ با %d معامله ثبت‌شده در فاز راه‌اندازی سرد (کمتر از %d نمونه لازم برای اعمال آستانه Expectancy).",
				weight, valRun.OOSSharpe, valRun.OOSProfitFactor, valRun.MonteCarloP95Drawdown, regNameFA, sampleSize, MinStatsSampleSize,
			)
		} else {
			sd.ReasonFA = fmt.Sprintf(
				"مورد اعتماد متا-استراتژی (وزن %.2f): تایید آماری (Sharpe=%.2f، PF=%.2f، MC DD=%.1f%%)، هم‌راستایی رژیم «%s» و امید ریاضی %.2fR (%d نمونه).",
				weight, valRun.OOSSharpe, valRun.OOSProfitFactor, valRun.MonteCarloP95Drawdown, regNameFA, expR, sampleSize,
			)
		}
		trustedIDs = append(trustedIDs, vote.StrategyID)
		decisions = append(decisions, sd)

		switch vote.Signal {
		case strategy.SignalLong:
			longWeight += weight
			longConfW += weight * vote.Confidence
			if weight > bestLongWeight {
				bestLongWeight = weight
				bestLongVote = vote
			}
		case strategy.SignalShort:
			shortWeight += weight
			shortConfW += weight * vote.Confidence
			if weight > bestShortWeight {
				bestShortWeight = weight
				bestShortVote = vote
			}
		}
	}

	consensus := ConsensusDecision{
		Symbol:             sym,
		Timeframe:          tf,
		Regime:             regimeRes,
		RegimeGroup:        RegimeGroup(regimeRes.Regime),
		PriceActionBias:    paBias,
		Decision:           DecisionNoTrade,
		LongWeight:         round2(longWeight),
		ShortWeight:        round2(shortWeight),
		TrustedCount:       len(trustedIDs),
		DisabledCount:      len(disabledIDs),
		TrustedStrategies:  trustedIDs,
		DisabledStrategies: disabledIDs,
		Strategies:         decisions,
		Votes:              multi.Votes,
		Categories:         multi.Categories,
		EvaluatedAt:        now,
	}

	if len(trustedIDs) == 0 {
		consensus.ReasonFA = fmt.Sprintf(
			"عدم معامله (NO_TRADE): هیچ‌یک از %d استراتژی هم‌زمان شروط تایید آماری، تطابق با رژیم «%s» و عملکرد لازم (یا فاز موقت) را احراز نکردند.",
			len(multi.Votes), regNameFA,
		)
		return consensus, nil
	}

	totalDirW := longWeight + shortWeight
	if totalDirW <= 0 {
		consensus.ReasonFA = fmt.Sprintf(
			"عدم معامله (NO_TRADE): با وجود %d استراتژی مورد اعتماد در رژیم «%s»، هیچ‌کدام در این کندل سیگنال خرید یا فروش صادر نکردند (رأی خنثی).",
			len(trustedIDs), regNameFA,
		)
		return consensus, nil
	}

	margin := math.Abs(longWeight-shortWeight) / totalDirW
	if margin < MinConsensusMargin {
		consensus.ReasonFA = fmt.Sprintf(
			"عدم معامله (NO_TRADE): تعارض آراء بین استراتژی‌های تاییدشده (وزن خرید %.2f در برابر وزن فروش %.2f در رژیم «%s»).",
			longWeight, shortWeight, regNameFA,
		)
		return consensus, nil
	}

	if longWeight > shortWeight {
		consensus.Decision = DecisionLong
		avgConf := longConfW / longWeight
		consensus.Confidence = round1(clampFloat(avgConf*(0.7+0.3*margin), 0, 100))
		consensus.Entry = bestLongVote.Entry
		consensus.StopLoss = bestLongVote.StopLoss
		consensus.TakeProfit = bestLongVote.TakeProfit
		consensus.ExpectedRR = bestLongVote.ExpectedRR
		consensus.WinningStrategyID = bestLongVote.StrategyID
		consensus.ReasonFA = fmt.Sprintf(
			"تصمیم نهایی خرید (LONG) با اجماع وزنی %.2f در برابر %.2f از %d استراتژی تاییدشده در رژیم «%s» (مبنای اجرا: %s با اعتماد %.0f%%).",
			longWeight, shortWeight, len(trustedIDs), regNameFA, bestLongVote.NameFA, consensus.Confidence,
		)
		return consensus, nil
	}

	consensus.Decision = DecisionShort
	avgConf := shortConfW / shortWeight
	consensus.Confidence = round1(clampFloat(avgConf*(0.7+0.3*margin), 0, 100))
	consensus.Entry = bestShortVote.Entry
	consensus.StopLoss = bestShortVote.StopLoss
	consensus.TakeProfit = bestShortVote.TakeProfit
	consensus.ExpectedRR = bestShortVote.ExpectedRR
	consensus.WinningStrategyID = bestShortVote.StrategyID
	consensus.ReasonFA = fmt.Sprintf(
		"تصمیم نهایی فروش (SHORT) با اجماع وزنی %.2f در برابر %.2f از %d استراتژی تاییدشده در رژیم «%s» (مبنای اجرا: %s با اعتماد %.0f%%).",
		shortWeight, longWeight, len(trustedIDs), regNameFA, bestShortVote.NameFA, consensus.Confidence,
	)
	return consensus, nil
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func isLivePaperRequiredStrategy(strategyID string) bool {
	switch strings.ToLower(strings.TrimSpace(strategyID)) {
	case "funding_oi_sentiment", "onchain_activity_spike", "macro_news_filter":
		return true
	default:
		return false
	}
}

func isLivePaperRequiredRun(run db.ValidationRun) bool {
	return strings.Contains(run.ResultJSON, "\"LIVE_PAPER_REQUIRED\"")
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
