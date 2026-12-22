package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"tradebot/internal/models"
)

// EdgeBreakdownRow represents a resolved prediction joined with its closed trade (when one exists).
type EdgeBreakdownRow struct {
	StrategyID   string
	Regime       string
	Status       string
	FeaturesJSON string
	ActualR      *float64
	HasTrade     bool
	TradePnLR    float64
	TradePnL     float64
	CreatedAt    time.Time
}

func (s *Store) InsertLifecycleEvent(ctx context.Context, ev models.StrategyLifecycleEvent) (models.StrategyLifecycleEvent, error) {
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO dbo.StrategyLifecycleEvents (
			SymbolId, Timeframe, StrategyId, Regime,
			FromState, ToState, Reason,
			ExpectancyR, DrawdownPct, MCP95DDPct, SampleSize
		)
		OUTPUT inserted.Id, inserted.CreatedAt
		VALUES (
			@sid, @tf, @strat, @reg,
			@fromState, @toState, @reason,
			@expR, @ddPct, @mcP95DD, @sampleSize
		);`,
		sql.Named("sid", ev.SymbolID),
		sql.Named("tf", ev.Timeframe),
		sql.Named("strat", ev.StrategyID),
		sql.Named("reg", ev.Regime),
		sql.Named("fromState", ev.FromState),
		sql.Named("toState", ev.ToState),
		sql.Named("reason", ev.Reason),
		sql.Named("expR", ev.ExpectancyR),
		sql.Named("ddPct", ev.DrawdownPct),
		sql.Named("mcP95DD", ev.MCP95DDPct),
		sql.Named("sampleSize", ev.SampleSize),
	).Scan(&ev.ID, &ev.CreatedAt)
	if err != nil {
		return models.StrategyLifecycleEvent{}, err
	}
	return ev, nil
}

func (s *Store) ListLifecycleEvents(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]models.StrategyLifecycleEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT TOP (@lim)
			e.Id, e.SymbolId, s.ExchangePair, e.Timeframe, e.StrategyId, e.Regime,
			e.FromState, e.ToState, e.Reason,
			e.ExpectancyR, e.DrawdownPct, e.MCP95DDPct, e.SampleSize, e.CreatedAt
		FROM dbo.StrategyLifecycleEvents e
		INNER JOIN dbo.Symbols s ON s.Id = e.SymbolId
		WHERE (@sid = 0 OR e.SymbolId = @sid)
		  AND (@tf = '' OR e.Timeframe = @tf)
		  AND (@strat = '' OR e.StrategyId = @strat)
		ORDER BY e.CreatedAt DESC, e.Id DESC`,
		sql.Named("lim", limit),
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.StrategyLifecycleEvent, 0)
	for rows.Next() {
		var ev models.StrategyLifecycleEvent
		if err := rows.Scan(
			&ev.ID, &ev.SymbolID, &ev.ExchangePair, &ev.Timeframe, &ev.StrategyID, &ev.Regime,
			&ev.FromState, &ev.ToState, &ev.Reason,
			&ev.ExpectancyR, &ev.DrawdownPct, &ev.MCP95DDPct, &ev.SampleSize, &ev.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) GetLatestLifecycleEvent(ctx context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyLifecycleEvent, error) {
	var ev models.StrategyLifecycleEvent
	err := s.DB.QueryRowContext(ctx, `
		SELECT TOP (1)
			e.Id, e.SymbolId, s.ExchangePair, e.Timeframe, e.StrategyId, e.Regime,
			e.FromState, e.ToState, e.Reason,
			e.ExpectancyR, e.DrawdownPct, e.MCP95DDPct, e.SampleSize, e.CreatedAt
		FROM dbo.StrategyLifecycleEvents e
		INNER JOIN dbo.Symbols s ON s.Id = e.SymbolId
		WHERE e.SymbolId = @sid
		  AND e.Timeframe = @tf
		  AND e.StrategyId = @strat
		  AND e.Regime = @reg
		ORDER BY e.CreatedAt DESC, e.Id DESC`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
		sql.Named("reg", regime),
	).Scan(
		&ev.ID, &ev.SymbolID, &ev.ExchangePair, &ev.Timeframe, &ev.StrategyID, &ev.Regime,
		&ev.FromState, &ev.ToState, &ev.Reason,
		&ev.ExpectancyR, &ev.DrawdownPct, &ev.MCP95DDPct, &ev.SampleSize, &ev.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ev, nil
}

func (s *Store) QueryEdgeBreakdownRows(ctx context.Context, symbolID int64) ([]EdgeBreakdownRow, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT
			p.StrategyId,
			p.Regime,
			p.Status,
			p.FeaturesJSON,
			p.ActualR,
			CASE WHEN t.Id IS NOT NULL THEN 1 ELSE 0 END AS HasTrade,
			ISNULL(t.PnLR, 0) AS TradePnLR,
			ISNULL(t.PnL, 0) AS TradePnL,
			p.CreatedAt
		FROM dbo.Predictions p
		LEFT JOIN dbo.Trades t ON t.PredictionId = p.Id AND t.ClosedAt IS NOT NULL
		WHERE (@sid = 0 OR p.SymbolId = @sid)
		  AND (p.Status IN ('WIN', 'LOSS') OR (t.Id IS NOT NULL AND t.ClosedAt IS NOT NULL))
		ORDER BY p.CreatedAt ASC, p.Id ASC`,
		sql.Named("sid", symbolID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]EdgeBreakdownRow, 0)
	for rows.Next() {
		var r EdgeBreakdownRow
		var actualR sql.NullFloat64
		var hasTradeInt int
		if err := rows.Scan(
			&r.StrategyID, &r.Regime, &r.Status, &r.FeaturesJSON,
			&actualR, &hasTradeInt, &r.TradePnLR, &r.TradePnL, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		if actualR.Valid {
			v := actualR.Float64
			r.ActualR = &v
		}
		r.HasTrade = hasTradeInt == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetEdgeBreakdown(ctx context.Context, symbolID int64, symbolLabel string) (models.EdgeBreakdownResponse, error) {
	rows, err := s.QueryEdgeBreakdownRows(ctx, symbolID)
	if err != nil {
		return models.EdgeBreakdownResponse{}, err
	}
	return BuildEdgeBreakdown(symbolLabel, rows), nil
}

// ListResolvedPredictionsForExport returns all WIN/LOSS predictions in chronological order
// without the 500-row UI limit so ML Meta-Labeling datasets can grow beyond 500+ trades.
func (s *Store) ListResolvedPredictionsForExport(ctx context.Context, symbolID int64) ([]models.Prediction, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT
			p.Id, p.SymbolId, s.ExchangePair, p.Timeframe, p.StrategyId, p.Regime, p.Direction,
			p.EntryPrice, p.StopLoss, p.TakeProfit, p.ExpectedRR, p.Confidence, p.ReasonJSON, p.FeaturesJSON,
			p.Status, p.ActualR, p.MFE, p.MAE, p.CreatedAt, p.ExpiresAt, p.ResolvedAt
		FROM dbo.Predictions p
		INNER JOIN dbo.Symbols s ON s.Id = p.SymbolId
		WHERE (@sid = 0 OR p.SymbolId = @sid)
		  AND p.Status IN ('WIN', 'LOSS')
		ORDER BY p.CreatedAt ASC, p.Id ASC`,
		sql.Named("sid", symbolID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPredictions(rows)
}

// SessionFromUTCTime classifies a UTC timestamp into ASIA, LONDON, or NY trading sessions.
// 00:00–07:59 & 22:00–23:59 -> ASIA, 08:00–12:59 -> LONDON, 13:00–21:59 -> NY.
func SessionFromUTCTime(t time.Time) string {
	hour := t.UTC().Hour()
	switch {
	case hour >= 8 && hour < 13:
		return "LONDON"
	case hour >= 13 && hour < 22:
		return "NY"
	default:
		return "ASIA"
	}
}

type edgeAccum struct {
	wins        int
	losses      int
	sumWinR     float64
	sumAbsLossR float64
	totalPnLR   float64
	totalPnL    float64
}

func (a *edgeAccum) add(r, pnl float64) {
	if r > 0 {
		a.wins++
		a.sumWinR += r
	} else {
		a.losses++
		a.sumAbsLossR += math.Abs(r)
	}
	a.totalPnLR += r
	a.totalPnL += pnl
}

func (a *edgeAccum) finalize(key string) models.EdgeBucket {
	n := a.wins + a.losses
	if n == 0 {
		return models.EdgeBucket{Key: key}
	}
	pWin := float64(a.wins) / float64(n)
	pLoss := float64(a.losses) / float64(n)
	avgWin := 0.0
	if a.wins > 0 {
		avgWin = a.sumWinR / float64(a.wins)
	}
	avgLoss := 0.0
	if a.losses > 0 {
		avgLoss = a.sumAbsLossR / float64(a.losses)
	}
	expR := pWin*avgWin - pLoss*avgLoss
	pf := 0.0
	if a.sumAbsLossR > 0 {
		pf = a.sumWinR / a.sumAbsLossR
	} else if a.sumWinR > 0 {
		pf = 99.99
	}
	return models.EdgeBucket{
		Key:          key,
		SampleSize:   n,
		Wins:         a.wins,
		Losses:       a.losses,
		WinRate:      roundEdge4(pWin),
		AvgWinR:      roundEdge4(avgWin),
		AvgLossR:     roundEdge4(avgLoss),
		ExpectancyR:  roundEdge4(expR),
		TotalPnLR:    roundEdge4(a.totalPnLR),
		TotalPnL:     roundEdge2(a.totalPnL),
		ProfitFactor: roundEdge4(pf),
	}
}

// BuildEdgeBreakdown groups resolved prediction/trade outcomes by session, regime, and strategyId.
func BuildEdgeBreakdown(symbolLabel string, rows []EdgeBreakdownRow) models.EdgeBreakdownResponse {
	var overall edgeAccum
	bySession := make(map[string]*edgeAccum)
	byRegime := make(map[string]*edgeAccum)
	byStrategy := make(map[string]*edgeAccum)

	getAcc := func(m map[string]*edgeAccum, k string) *edgeAccum {
		acc, ok := m[k]
		if !ok {
			acc = &edgeAccum{}
			m[k] = acc
		}
		return acc
	}

	for _, row := range rows {
		var r float64
		var pnl float64
		if row.HasTrade {
			r = row.TradePnLR
			pnl = row.TradePnL
		} else if row.ActualR != nil {
			r = *row.ActualR
		} else {
			continue
		}

		session := extractSession(row.FeaturesJSON, row.CreatedAt)
		regime := strings.TrimSpace(row.Regime)
		if regime == "" {
			regime = "UNKNOWN"
		}
		stratID := strings.TrimSpace(row.StrategyID)
		if stratID == "" {
			stratID = "UNKNOWN"
		}

		overall.add(r, pnl)
		getAcc(bySession, session).add(r, pnl)
		getAcc(byRegime, regime).add(r, pnl)
		getAcc(byStrategy, stratID).add(r, pnl)
	}

	toSortedSlice := func(m map[string]*edgeAccum) []models.EdgeBucket {
		out := make([]models.EdgeBucket, 0, len(m))
		for k, acc := range m {
			out = append(out, acc.finalize(k))
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].ExpectancyR == out[j].ExpectancyR {
				return out[i].Key < out[j].Key
			}
			return out[i].ExpectancyR > out[j].ExpectancyR
		})
		return out
	}

	overallBucket := overall.finalize("ALL")
	return models.EdgeBreakdownResponse{
		Symbol:       symbolLabel,
		TotalSamples: overallBucket.SampleSize,
		Overall:      overallBucket,
		BySession:    toSortedSlice(bySession),
		ByRegime:     toSortedSlice(byRegime),
		ByStrategy:   toSortedSlice(byStrategy),
	}
}

func extractSession(featuresJSON string, fallbackTime time.Time) string {
	raw := strings.TrimSpace(featuresJSON)
	if raw != "" && raw != "{}" {
		var feat struct {
			Session string `json:"session"`
		}
		if err := json.Unmarshal([]byte(raw), &feat); err == nil {
			switch strings.ToUpper(strings.TrimSpace(feat.Session)) {
			case "ASIA", "LONDON", "NY":
				return strings.ToUpper(strings.TrimSpace(feat.Session))
			}
		}
	}
	return SessionFromUTCTime(fallbackTime)
}

func roundEdge4(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}

func roundEdge2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}
