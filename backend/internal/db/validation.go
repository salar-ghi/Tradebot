package db

import (
	"context"
	"database/sql"
	"time"
)

type ValidationRun struct {
	ID                    int64     `json:"id"`
	SymbolID              int64     `json:"symbolId"`
	ExchangePair          string    `json:"exchangePair,omitempty"`
	Timeframe             string    `json:"timeframe"`
	StrategyID            string    `json:"strategyId"`
	Folds                 int       `json:"folds"`
	OOSSampleSize         int       `json:"oosSampleSize"`
	OOSSharpe             float64   `json:"oosSharpe"`
	OOSProfitFactor       float64   `json:"oosProfitFactor"`
	OOSExpectancyR        float64   `json:"oosExpectancyR"`
	OOSWinRate            float64   `json:"oosWinRate"`
	OOSNetReturnPct       float64   `json:"oosNetReturnPct"`
	OOSMaxDrawdownPct     float64   `json:"oosMaxDrawdownPct"`
	MonteCarloRuns        int       `json:"monteCarloRuns"`
	MonteCarloP95Drawdown float64   `json:"monteCarloP95Drawdown"`
	MonteCarloP5Return    float64   `json:"monteCarloP5Return"`
	Approved              bool      `json:"approved"`
	RejectionReasonFA     string    `json:"rejectionReasonFa"`
	ResultJSON            string    `json:"-"`
	CreatedAt             time.Time `json:"createdAt"`
}

func (s *Store) InsertValidationRun(ctx context.Context, run ValidationRun) (ValidationRun, error) {
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO dbo.ValidationRuns (
			SymbolId, Timeframe, StrategyId, Folds,
			OOSSampleSize, OOSSharpe, OOSProfitFactor, OOSExpectancyR,
			OOSWinRate, OOSNetReturnPct, OOSMaxDrawdownPct,
			MonteCarloRuns, MonteCarloP95Drawdown, MonteCarloP5Return,
			Approved, RejectionReasonFA, ResultJSON
		)
		OUTPUT inserted.Id, inserted.CreatedAt
		VALUES (
			@sid, @tf, @strat, @folds,
			@sampleSize, @sharpe, @pf, @expR,
			@winRate, @netRet, @maxDD,
			@mcRuns, @mcP95DD, @mcP5Ret,
			@approved, @rej, @json
		);`,
		sql.Named("sid", run.SymbolID),
		sql.Named("tf", run.Timeframe),
		sql.Named("strat", run.StrategyID),
		sql.Named("folds", run.Folds),
		sql.Named("sampleSize", run.OOSSampleSize),
		sql.Named("sharpe", run.OOSSharpe),
		sql.Named("pf", run.OOSProfitFactor),
		sql.Named("expR", run.OOSExpectancyR),
		sql.Named("winRate", run.OOSWinRate),
		sql.Named("netRet", run.OOSNetReturnPct),
		sql.Named("maxDD", run.OOSMaxDrawdownPct),
		sql.Named("mcRuns", run.MonteCarloRuns),
		sql.Named("mcP95DD", run.MonteCarloP95Drawdown),
		sql.Named("mcP5Ret", run.MonteCarloP5Return),
		sql.Named("approved", run.Approved),
		sql.Named("rej", run.RejectionReasonFA),
		sql.Named("json", run.ResultJSON),
	).Scan(&run.ID, &run.CreatedAt)
	if err != nil {
		return ValidationRun{}, err
	}
	return run, nil
}

func (s *Store) ListValidationRuns(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]ValidationRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT TOP (@lim)
			v.Id, v.SymbolId, s.ExchangePair, v.Timeframe, v.StrategyId, v.Folds,
			v.OOSSampleSize, v.OOSSharpe, v.OOSProfitFactor, v.OOSExpectancyR,
			v.OOSWinRate, v.OOSNetReturnPct, v.OOSMaxDrawdownPct,
			v.MonteCarloRuns, v.MonteCarloP95Drawdown, v.MonteCarloP5Return,
			v.Approved, v.RejectionReasonFA, v.ResultJSON, v.CreatedAt
		FROM dbo.ValidationRuns v
		INNER JOIN dbo.Symbols s ON s.Id = v.SymbolId
		WHERE (@sid = 0 OR v.SymbolId = @sid)
		  AND (@tf = '' OR v.Timeframe = @tf)
		  AND (@strat = '' OR v.StrategyId = @strat)
		ORDER BY v.CreatedAt DESC, v.Id DESC`,
		sql.Named("lim", limit),
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ValidationRun, 0)
	for rows.Next() {
		var r ValidationRun
		if err := rows.Scan(
			&r.ID, &r.SymbolID, &r.ExchangePair, &r.Timeframe, &r.StrategyID, &r.Folds,
			&r.OOSSampleSize, &r.OOSSharpe, &r.OOSProfitFactor, &r.OOSExpectancyR,
			&r.OOSWinRate, &r.OOSNetReturnPct, &r.OOSMaxDrawdownPct,
			&r.MonteCarloRuns, &r.MonteCarloP95Drawdown, &r.MonteCarloP5Return,
			&r.Approved, &r.RejectionReasonFA, &r.ResultJSON, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
