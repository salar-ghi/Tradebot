package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/microsoft/go-mssqldb"

	"tradebot/internal/config"
	"tradebot/internal/models"
)

type Store struct {
	DB *sql.DB
}

func Connect(cfg config.Config) (*Store, error) {
	conn, err := sql.Open("sqlserver", cfg.ConnectionString())
	if err != nil {
		return nil, fmt.Errorf("open sqlserver: %w", err)
	}
	conn.SetMaxOpenConns(20)
	conn.SetMaxIdleConns(5)
	conn.SetConnMaxLifetime(30 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := conn.PingContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ping sqlserver: %w", err)
	}
	return &Store{DB: conn}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	stmts := []string{
		`IF OBJECT_ID('dbo.Symbols', 'U') IS NULL
		CREATE TABLE dbo.Symbols (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			QueryName NVARCHAR(100) NOT NULL,
			DisplayName NVARCHAR(150) NOT NULL,
			ExchangePair NVARCHAR(50) NOT NULL,
			AssetClass NVARCHAR(20) NOT NULL,
			CreatedAt DATETIME2 NOT NULL CONSTRAINT DF_Symbols_CreatedAt DEFAULT SYSUTCDATETIME(),
			CONSTRAINT UQ_Symbols_ExchangePair UNIQUE (ExchangePair)
		);`,
		`IF OBJECT_ID('dbo.Candles', 'U') IS NULL
		CREATE TABLE dbo.Candles (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			OpenTime DATETIME2 NOT NULL,
			[Open] FLOAT NOT NULL,
			High FLOAT NOT NULL,
			Low FLOAT NOT NULL,
			[Close] FLOAT NOT NULL,
			Volume FLOAT NOT NULL,
			CONSTRAINT FK_Candles_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id),
			CONSTRAINT UQ_Candles_Symbol_TF_Time UNIQUE (SymbolId, Timeframe, OpenTime)
		);`,
		`IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = 'IX_Candles_Symbol_TF_OpenTime' AND object_id = OBJECT_ID('dbo.Candles'))
		CREATE INDEX IX_Candles_Symbol_TF_OpenTime ON dbo.Candles (SymbolId, Timeframe, OpenTime);`,
		`IF OBJECT_ID('dbo.DatasetMeta', 'U') IS NULL
		CREATE TABLE dbo.DatasetMeta (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			CandleCount INT NOT NULL,
			FirstOpenTime DATETIME2 NULL,
			LastOpenTime DATETIME2 NULL,
			Source NVARCHAR(50) NOT NULL,
			FetchedAt DATETIME2 NOT NULL CONSTRAINT DF_DatasetMeta_FetchedAt DEFAULT SYSUTCDATETIME(),
			CONSTRAINT FK_DatasetMeta_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id),
			CONSTRAINT UQ_DatasetMeta_Symbol_TF UNIQUE (SymbolId, Timeframe)
		);`,
		`IF OBJECT_ID('dbo.Predictions', 'U') IS NULL
		CREATE TABLE dbo.Predictions (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			StrategyId NVARCHAR(60) NOT NULL,
			Regime NVARCHAR(30) NOT NULL,
			Direction NVARCHAR(10) NOT NULL,
			EntryPrice FLOAT NOT NULL,
			StopLoss FLOAT NOT NULL,
			TakeProfit FLOAT NOT NULL,
			ExpectedRR FLOAT NOT NULL,
			Confidence FLOAT NOT NULL,
			ReasonJSON NVARCHAR(MAX) NOT NULL,
			FeaturesJSON NVARCHAR(MAX) NOT NULL CONSTRAINT DF_Predictions_FeaturesJSON DEFAULT '{}',
			Status NVARCHAR(20) NOT NULL CONSTRAINT DF_Predictions_Status DEFAULT 'PENDING',
			ActualR FLOAT NULL,
			MFE FLOAT NULL,
			MAE FLOAT NULL,
			CreatedAt DATETIME2 NOT NULL CONSTRAINT DF_Predictions_CreatedAt DEFAULT SYSUTCDATETIME(),
			ExpiresAt DATETIME2 NULL,
			ResolvedAt DATETIME2 NULL,
			CONSTRAINT FK_Predictions_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id)
		);`,
		`IF EXISTS (SELECT 1 FROM sys.tables WHERE name = 'Predictions' AND schema_id = SCHEMA_ID('dbo'))
		   AND NOT EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Predictions') AND name = 'ExpiresAt')
		ALTER TABLE dbo.Predictions ADD ExpiresAt DATETIME2 NULL;`,
		`IF EXISTS (SELECT 1 FROM sys.tables WHERE name = 'Predictions' AND schema_id = SCHEMA_ID('dbo'))
		   AND NOT EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Predictions') AND name = 'FeaturesJSON')
		ALTER TABLE dbo.Predictions ADD FeaturesJSON NVARCHAR(MAX) NOT NULL CONSTRAINT DF_Predictions_FeaturesJSON DEFAULT '{}';`,
		`IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = 'IX_Predictions_Symbol_TF_Strategy' AND object_id = OBJECT_ID('dbo.Predictions'))
		CREATE INDEX IX_Predictions_Symbol_TF_Strategy ON dbo.Predictions (SymbolId, Timeframe, StrategyId, CreatedAt);`,
		`IF OBJECT_ID('dbo.Trades', 'U') IS NULL
		CREATE TABLE dbo.Trades (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			PredictionId BIGINT NULL,
			ClientOrderID NVARCHAR(80) NULL,
			Mode NVARCHAR(20) NOT NULL,
			SymbolId BIGINT NOT NULL,
			Side NVARCHAR(10) NOT NULL,
			Quantity FLOAT NOT NULL,
			EntryPrice FLOAT NOT NULL,
			ExitPrice FLOAT NULL,
			Fees FLOAT NOT NULL,
			Slippage FLOAT NOT NULL,
			PnL FLOAT NOT NULL,
			PnLR FLOAT NOT NULL,
			OpenedAt DATETIME2 NOT NULL,
			ClosedAt DATETIME2 NULL,
			CONSTRAINT FK_Trades_Predictions FOREIGN KEY (PredictionId) REFERENCES dbo.Predictions(Id),
			CONSTRAINT FK_Trades_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id)
		);`,
		`IF EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Trades') AND name = 'ExitPrice' AND is_nullable = 0)
		ALTER TABLE dbo.Trades ALTER COLUMN ExitPrice FLOAT NULL;`,
		`IF EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Trades') AND name = 'ClosedAt' AND is_nullable = 0)
		ALTER TABLE dbo.Trades ALTER COLUMN ClosedAt DATETIME2 NULL;`,
		`IF EXISTS (SELECT 1 FROM sys.tables WHERE name = 'Trades' AND schema_id = SCHEMA_ID('dbo'))
		   AND NOT EXISTS (SELECT 1 FROM sys.columns WHERE object_id = OBJECT_ID('dbo.Trades') AND name = 'ClientOrderID')
		ALTER TABLE dbo.Trades ADD ClientOrderID NVARCHAR(80) NULL;`,
		`IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = 'UX_Trades_ClientOrderId' AND object_id = OBJECT_ID('dbo.Trades'))
		CREATE UNIQUE INDEX UX_Trades_ClientOrderId ON dbo.Trades (ClientOrderID) WHERE ClientOrderID IS NOT NULL;`,
		`IF OBJECT_ID('dbo.StrategyStats', 'U') IS NULL
		CREATE TABLE dbo.StrategyStats (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			StrategyId NVARCHAR(60) NOT NULL,
			Regime NVARCHAR(30) NOT NULL,
			SampleSize INT NOT NULL,
			WinRate FLOAT NOT NULL,
			AvgWinR FLOAT NOT NULL,
			AvgLossR FLOAT NOT NULL,
			ExpectancyR FLOAT NOT NULL,
			ProfitFactor FLOAT NOT NULL,
			MaxDrawdownR FLOAT NOT NULL,
			IsEnabled BIT NOT NULL CONSTRAINT DF_StrategyStats_IsEnabled DEFAULT 1,
			UpdatedAt DATETIME2 NOT NULL CONSTRAINT DF_StrategyStats_UpdatedAt DEFAULT SYSUTCDATETIME(),
			CONSTRAINT FK_StrategyStats_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id),
			CONSTRAINT UQ_StrategyStats_Key UNIQUE (SymbolId, Timeframe, StrategyId, Regime)
		);`,
		`IF OBJECT_ID('dbo.BacktestRuns', 'U') IS NULL
		CREATE TABLE dbo.BacktestRuns (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			StrategyId NVARCHAR(60) NOT NULL,
			StartDate DATETIME2 NOT NULL,
			EndDate DATETIME2 NOT NULL,
			TotalTrades INT NOT NULL,
			WinRate FLOAT NOT NULL,
			ExpectancyR FLOAT NOT NULL,
			ProfitFactor FLOAT NOT NULL,
			MaxDrawdownPct FLOAT NOT NULL,
			NetPnLPct FLOAT NOT NULL,
			CreatedAt DATETIME2 NOT NULL CONSTRAINT DF_BacktestRuns_CreatedAt DEFAULT SYSUTCDATETIME(),
			CONSTRAINT FK_BacktestRuns_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id)
		);`,
		`IF OBJECT_ID('dbo.CoinMetrics', 'U') IS NULL
		CREATE TABLE dbo.CoinMetrics (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			ExchangePair NVARCHAR(50) NOT NULL,
			CoinGeckoId NVARCHAR(100) NOT NULL,
			Currency NVARCHAR(20) NOT NULL,
			CurrentPrice FLOAT NULL,
			MarketCap FLOAT NULL,
			MarketCapRank INT NULL,
			CirculatingSupply FLOAT NULL,
			ATH FLOAT NULL,
			ATHChangePct FLOAT NULL,
			ATHDate DATETIME2 NULL,
			ATL FLOAT NULL,
			ATLChangePct FLOAT NULL,
			ATLDate DATETIME2 NULL,
			FetchedAt DATETIME2 NOT NULL,
			CONSTRAINT UQ_CoinMetrics_ExchangePair UNIQUE (ExchangePair)
		);`,
		`IF OBJECT_ID('dbo.ValidationRuns', 'U') IS NULL
		CREATE TABLE dbo.ValidationRuns (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			StrategyId NVARCHAR(60) NOT NULL,
			Folds INT NOT NULL,
			OOSSampleSize INT NOT NULL,
			OOSSharpe FLOAT NOT NULL,
			OOSProfitFactor FLOAT NOT NULL,
			OOSExpectancyR FLOAT NOT NULL,
			OOSWinRate FLOAT NOT NULL,
			OOSNetReturnPct FLOAT NOT NULL,
			OOSMaxDrawdownPct FLOAT NOT NULL,
			MonteCarloRuns INT NOT NULL,
			MonteCarloP95Drawdown FLOAT NOT NULL,
			MonteCarloP5Return FLOAT NOT NULL,
			Approved BIT NOT NULL,
			RejectionReasonFA NVARCHAR(MAX) NOT NULL CONSTRAINT DF_ValidationRuns_RejectionReasonFA DEFAULT '',
			ResultJSON NVARCHAR(MAX) NOT NULL,
			CreatedAt DATETIME2 NOT NULL CONSTRAINT DF_ValidationRuns_CreatedAt DEFAULT SYSUTCDATETIME(),
			CONSTRAINT FK_ValidationRuns_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id)
		);`,
		`IF OBJECT_ID('dbo.StrategyLifecycleEvents', 'U') IS NULL
		CREATE TABLE dbo.StrategyLifecycleEvents (
			Id BIGINT IDENTITY(1,1) PRIMARY KEY,
			SymbolId BIGINT NOT NULL,
			Timeframe NVARCHAR(10) NOT NULL,
			StrategyId NVARCHAR(60) NOT NULL,
			Regime NVARCHAR(30) NOT NULL CONSTRAINT DF_Lifecycle_Regime DEFAULT '',
			FromState NVARCHAR(20) NOT NULL,
			ToState NVARCHAR(20) NOT NULL,
			Reason NVARCHAR(MAX) NOT NULL,
			ExpectancyR FLOAT NOT NULL,
			DrawdownPct FLOAT NOT NULL,
			MCP95DDPct FLOAT NOT NULL,
			SampleSize INT NOT NULL,
			CreatedAt DATETIME2 NOT NULL CONSTRAINT DF_Lifecycle_CreatedAt DEFAULT SYSUTCDATETIME(),
			CONSTRAINT FK_Lifecycle_Symbols FOREIGN KEY (SymbolId) REFERENCES dbo.Symbols(Id)
		);`,
		`IF NOT EXISTS (SELECT 1 FROM sys.indexes WHERE name = 'IX_StrategyLifecycleEvents_Key' AND object_id = OBJECT_ID('dbo.StrategyLifecycleEvents'))
		CREATE INDEX IX_StrategyLifecycleEvents_Key ON dbo.StrategyLifecycleEvents (SymbolId, Timeframe, StrategyId, CreatedAt DESC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func (s *Store) UpsertSymbol(ctx context.Context, sym models.Symbol) (models.Symbol, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `
		MERGE dbo.Symbols AS target
		USING (SELECT @p1 AS QueryName, @p2 AS DisplayName, @p3 AS ExchangePair, @p4 AS AssetClass) AS source
		ON target.ExchangePair = source.ExchangePair
		WHEN MATCHED THEN
			UPDATE SET QueryName = source.QueryName, DisplayName = source.DisplayName, AssetClass = source.AssetClass
		WHEN NOT MATCHED THEN
			INSERT (QueryName, DisplayName, ExchangePair, AssetClass)
			VALUES (source.QueryName, source.DisplayName, source.ExchangePair, source.AssetClass)
		OUTPUT inserted.Id;`,
		sql.Named("p1", sym.QueryName),
		sql.Named("p2", sym.DisplayName),
		sql.Named("p3", sym.ExchangePair),
		sql.Named("p4", string(sym.AssetClass)),
	).Scan(&id)
	if err != nil {
		return models.Symbol{}, err
	}
	sym.ID = id
	return sym, nil
}

func (s *Store) FindSymbolByQuery(ctx context.Context, query string) (*models.Symbol, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT TOP 1 Id, QueryName, DisplayName, ExchangePair, AssetClass, CreatedAt
		FROM dbo.Symbols
		WHERE LOWER(QueryName) = LOWER(@q)
		   OR LOWER(DisplayName) = LOWER(@q)
		   OR LOWER(ExchangePair) = LOWER(@q)
		   OR LOWER(ExchangePair) = LOWER(@q) + 'USDT'
		   OR LOWER(
				CASE
					WHEN LEN(ExchangePair) > 4 AND (UPPER(ExchangePair) LIKE '%USDT' OR UPPER(ExchangePair) LIKE '%USDC')
					THEN LEFT(ExchangePair, LEN(ExchangePair) - 4)
					ELSE NULL
				END
		   ) = LOWER(@q)`,
		sql.Named("q", query),
	)
	var sym models.Symbol
	var asset string
	if err := row.Scan(&sym.ID, &sym.QueryName, &sym.DisplayName, &sym.ExchangePair, &asset, &sym.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	sym.AssetClass = models.AssetClass(asset)
	return &sym, nil
}

func (s *Store) GetDatasetMeta(ctx context.Context, symbolID int64, timeframe string) (*models.DatasetMeta, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT Id, SymbolId, Timeframe, CandleCount, FirstOpenTime, LastOpenTime, Source, FetchedAt
		FROM dbo.DatasetMeta
		WHERE SymbolId = @sid AND Timeframe = @tf`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
	)
	var meta models.DatasetMeta
	var first, last sql.NullTime
	if err := row.Scan(&meta.ID, &meta.SymbolID, &meta.Timeframe, &meta.CandleCount, &first, &last, &meta.Source, &meta.FetchedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if first.Valid {
		meta.FirstOpenTime = &first.Time
	}
	if last.Valid {
		meta.LastOpenTime = &last.Time
	}
	return &meta, nil
}

func (s *Store) CountCandles(ctx context.Context, symbolID int64, timeframe string) (int, error) {
	var count int
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM dbo.Candles WHERE SymbolId = @sid AND Timeframe = @tf`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
	).Scan(&count)
	return count, err
}

func (s *Store) GetCandles(ctx context.Context, symbolID int64, timeframe string) ([]models.Candle, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT Id, SymbolId, Timeframe, OpenTime, [Open], High, Low, [Close], Volume
		FROM dbo.Candles
		WHERE SymbolId = @sid AND Timeframe = @tf
		ORDER BY OpenTime ASC`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	candles := make([]models.Candle, 0, 1024)
	for rows.Next() {
		var c models.Candle
		if err := rows.Scan(&c.ID, &c.SymbolID, &c.Timeframe, &c.OpenTime, &c.Open, &c.High, &c.Low, &c.Close, &c.Volume); err != nil {
			return nil, err
		}
		candles = append(candles, c)
	}
	return candles, rows.Err()
}

func (s *Store) ReplaceCandles(ctx context.Context, symbolID int64, timeframe string, candles []models.Candle, source string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM dbo.Candles WHERE SymbolId = @sid AND Timeframe = @tf`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
	); err != nil {
		return err
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO dbo.Candles (SymbolId, Timeframe, OpenTime, [Open], High, Low, [Close], Volume)
		VALUES (@sid, @tf, @ot, @o, @h, @l, @c, @v)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	var first, last *time.Time
	for i, c := range candles {
		ot := c.OpenTime.UTC()
		if _, err := stmt.ExecContext(ctx,
			sql.Named("sid", symbolID),
			sql.Named("tf", timeframe),
			sql.Named("ot", ot),
			sql.Named("o", c.Open),
			sql.Named("h", c.High),
			sql.Named("l", c.Low),
			sql.Named("c", c.Close),
			sql.Named("v", c.Volume),
		); err != nil {
			return err
		}
		if i == 0 {
			t := ot
			first = &t
		}
		t := ot
		last = &t
	}

	if _, err := tx.ExecContext(ctx, `
		MERGE dbo.DatasetMeta AS target
		USING (SELECT @sid AS SymbolId, @tf AS Timeframe) AS source
		ON target.SymbolId = source.SymbolId AND target.Timeframe = source.Timeframe
		WHEN MATCHED THEN
			UPDATE SET CandleCount = @cnt, FirstOpenTime = @first, LastOpenTime = @last, Source = @src, FetchedAt = SYSUTCDATETIME()
		WHEN NOT MATCHED THEN
			INSERT (SymbolId, Timeframe, CandleCount, FirstOpenTime, LastOpenTime, Source)
			VALUES (@sid, @tf, @cnt, @first, @last, @src);`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("cnt", len(candles)),
		sql.Named("first", first),
		sql.Named("last", last),
		sql.Named("src", source),
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) UpsertCandle(ctx context.Context, symbolID int64, timeframe string, candle models.Candle, source string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	ot := candle.OpenTime.UTC()
	if _, err := tx.ExecContext(ctx, `
		MERGE dbo.Candles AS target
		USING (SELECT @sid AS SymbolId, @tf AS Timeframe, @ot AS OpenTime) AS source
		ON target.SymbolId = source.SymbolId AND target.Timeframe = source.Timeframe AND target.OpenTime = source.OpenTime
		WHEN MATCHED THEN
			UPDATE SET [Open] = @o, High = @h, Low = @l, [Close] = @c, Volume = @v
		WHEN NOT MATCHED THEN
			INSERT (SymbolId, Timeframe, OpenTime, [Open], High, Low, [Close], Volume)
			VALUES (@sid, @tf, @ot, @o, @h, @l, @c, @v);`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("ot", ot),
		sql.Named("o", candle.Open),
		sql.Named("h", candle.High),
		sql.Named("l", candle.Low),
		sql.Named("c", candle.Close),
		sql.Named("v", candle.Volume),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		DECLARE @cnt INT, @first DATETIME2, @last DATETIME2;
		SELECT @cnt = COUNT(1), @first = MIN(OpenTime), @last = MAX(OpenTime)
		FROM dbo.Candles
		WHERE SymbolId = @sid AND Timeframe = @tf;

		MERGE dbo.DatasetMeta AS target
		USING (SELECT @sid AS SymbolId, @tf AS Timeframe) AS source
		ON target.SymbolId = source.SymbolId AND target.Timeframe = source.Timeframe
		WHEN MATCHED THEN
			UPDATE SET CandleCount = @cnt, FirstOpenTime = @first, LastOpenTime = @last, Source = @src, FetchedAt = SYSUTCDATETIME()
		WHEN NOT MATCHED THEN
			INSERT (SymbolId, Timeframe, CandleCount, FirstOpenTime, LastOpenTime, Source)
			VALUES (@sid, @tf, @cnt, @first, @last, @src);`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("src", source),
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) ListCachedSymbols(ctx context.Context) ([]models.SymbolSummary, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT s.Id, s.QueryName, s.DisplayName, s.ExchangePair, s.AssetClass, s.CreatedAt, m.Timeframe
		FROM dbo.Symbols s
		INNER JOIN dbo.DatasetMeta m ON m.SymbolId = s.Id
		ORDER BY s.DisplayName, m.Timeframe`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := map[int64]*models.SymbolSummary{}
	order := make([]int64, 0)
	for rows.Next() {
		var sym models.Symbol
		var asset, tf string
		if err := rows.Scan(&sym.ID, &sym.QueryName, &sym.DisplayName, &sym.ExchangePair, &asset, &sym.CreatedAt, &tf); err != nil {
			return nil, err
		}
		sym.AssetClass = models.AssetClass(asset)
		if _, ok := byID[sym.ID]; !ok {
			byID[sym.ID] = &models.SymbolSummary{Symbol: sym, CachedTimeframes: []string{}}
			order = append(order, sym.ID)
		}
		byID[sym.ID].CachedTimeframes = append(byID[sym.ID].CachedTimeframes, tf)
	}
	out := make([]models.SymbolSummary, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out, rows.Err()
}

func (s *Store) InsertPrediction(ctx context.Context, p models.Prediction) (models.Prediction, error) {
	status := p.Status
	if status == "" {
		status = "PENDING"
	}
	featuresJSON := p.FeaturesJSON
	if featuresJSON == "" {
		featuresJSON = "{}"
	}
	var expAt sql.NullTime
	if p.ExpiresAt != nil {
		expAt = sql.NullTime{Time: p.ExpiresAt.UTC(), Valid: true}
	}
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO dbo.Predictions (
			SymbolId, Timeframe, StrategyId, Regime, Direction,
			EntryPrice, StopLoss, TakeProfit, ExpectedRR, Confidence,
			ReasonJSON, FeaturesJSON, Status, ActualR, MFE, MAE, ExpiresAt, ResolvedAt
		)
		OUTPUT inserted.Id, inserted.CreatedAt
		VALUES (
			@sid, @tf, @strat, @reg, @dir,
			@entry, @sl, @tp, @rr, @conf,
			@reason, @features, @status, @actualR, @mfe, @mae, @expiresAt, @resolvedAt
		);`,
		sql.Named("sid", p.SymbolID),
		sql.Named("tf", p.Timeframe),
		sql.Named("strat", p.StrategyID),
		sql.Named("reg", p.Regime),
		sql.Named("dir", p.Direction),
		sql.Named("entry", p.EntryPrice),
		sql.Named("sl", p.StopLoss),
		sql.Named("tp", p.TakeProfit),
		sql.Named("rr", p.ExpectedRR),
		sql.Named("conf", p.Confidence),
		sql.Named("reason", p.ReasonJSON),
		sql.Named("features", featuresJSON),
		sql.Named("status", status),
		sql.Named("actualR", p.ActualR),
		sql.Named("mfe", p.MFE),
		sql.Named("mae", p.MAE),
		sql.Named("expiresAt", expAt),
		sql.Named("resolvedAt", p.ResolvedAt),
	).Scan(&p.ID, &p.CreatedAt)
	if err != nil {
		return models.Prediction{}, err
	}
	p.Status = status
	p.FeaturesJSON = featuresJSON
	return p, nil
}

func (s *Store) ResolvePrediction(ctx context.Context, id int64, status string, actualR, mfe, mae float64, resolvedAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE dbo.Predictions
		SET Status = @status, ActualR = @actualR, MFE = @mfe, MAE = @mae, ResolvedAt = @resolvedAt
		WHERE Id = @id`,
		sql.Named("id", id),
		sql.Named("status", status),
		sql.Named("actualR", actualR),
		sql.Named("mfe", mfe),
		sql.Named("mae", mae),
		sql.Named("resolvedAt", resolvedAt.UTC()),
	)
	return err
}

func (s *Store) InsertTrade(ctx context.Context, t models.Trade) (models.Trade, error) {
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO dbo.Trades (
			PredictionId, Mode, SymbolId, Side, Quantity,
			EntryPrice, ExitPrice, Fees, Slippage, PnL, PnLR, OpenedAt, ClosedAt
		)
		OUTPUT inserted.Id
		VALUES (
			@pid, @mode, @sid, @side, @qty,
			@entry, @exit, @fees, @slip, @pnl, @pnlR, @opened, @closed
		);`,
		sql.Named("pid", t.PredictionID),
		sql.Named("mode", t.Mode),
		sql.Named("sid", t.SymbolID),
		sql.Named("side", t.Side),
		sql.Named("qty", t.Quantity),
		sql.Named("entry", t.EntryPrice),
		sql.Named("exit", t.ExitPrice),
		sql.Named("fees", t.Fees),
		sql.Named("slip", t.Slippage),
		sql.Named("pnl", t.PnL),
		sql.Named("pnlR", t.PnLR),
		sql.Named("opened", t.OpenedAt.UTC()),
		sql.Named("closed", t.ClosedAt.UTC()),
	).Scan(&t.ID)
	if err != nil {
		return models.Trade{}, err
	}
	return t, nil
}

func (s *Store) UpsertStrategyStat(ctx context.Context, st models.StrategyStat) (models.StrategyStat, error) {
	err := s.DB.QueryRowContext(ctx, `
		MERGE dbo.StrategyStats AS target
		USING (SELECT @sid AS SymbolId, @tf AS Timeframe, @strat AS StrategyId, @reg AS Regime) AS source
		ON target.SymbolId = source.SymbolId
		   AND target.Timeframe = source.Timeframe
		   AND target.StrategyId = source.StrategyId
		   AND target.Regime = source.Regime
		WHEN MATCHED THEN
			UPDATE SET
				SampleSize = @sample,
				WinRate = @winRate,
				AvgWinR = @avgWinR,
				AvgLossR = @avgLossR,
				ExpectancyR = @expR,
				ProfitFactor = @pf,
				MaxDrawdownR = @maxDDR,
				IsEnabled = @enabled,
				UpdatedAt = SYSUTCDATETIME()
		WHEN NOT MATCHED THEN
			INSERT (
				SymbolId, Timeframe, StrategyId, Regime,
				SampleSize, WinRate, AvgWinR, AvgLossR, ExpectancyR, ProfitFactor, MaxDrawdownR, IsEnabled
			)
			VALUES (
				@sid, @tf, @strat, @reg,
				@sample, @winRate, @avgWinR, @avgLossR, @expR, @pf, @maxDDR, @enabled
			)
		OUTPUT inserted.Id, inserted.UpdatedAt;`,
		sql.Named("sid", st.SymbolID),
		sql.Named("tf", st.Timeframe),
		sql.Named("strat", st.StrategyID),
		sql.Named("reg", st.Regime),
		sql.Named("sample", st.SampleSize),
		sql.Named("winRate", st.WinRate),
		sql.Named("avgWinR", st.AvgWinR),
		sql.Named("avgLossR", st.AvgLossR),
		sql.Named("expR", st.ExpectancyR),
		sql.Named("pf", st.ProfitFactor),
		sql.Named("maxDDR", st.MaxDrawdownR),
		sql.Named("enabled", st.IsEnabled),
	).Scan(&st.ID, &st.UpdatedAt)
	if err != nil {
		return models.StrategyStat{}, err
	}
	return st, nil
}

func (s *Store) InsertBacktestRun(ctx context.Context, run models.BacktestRun) (models.BacktestRun, error) {
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO dbo.BacktestRuns (
			SymbolId, Timeframe, StrategyId, StartDate, EndDate,
			TotalTrades, WinRate, ExpectancyR, ProfitFactor, MaxDrawdownPct, NetPnLPct
		)
		OUTPUT inserted.Id, inserted.CreatedAt
		VALUES (
			@sid, @tf, @strat, @startDate, @endDate,
			@trades, @winRate, @expR, @pf, @ddPct, @netPct
		);`,
		sql.Named("sid", run.SymbolID),
		sql.Named("tf", run.Timeframe),
		sql.Named("strat", run.StrategyID),
		sql.Named("startDate", run.StartDate.UTC()),
		sql.Named("endDate", run.EndDate.UTC()),
		sql.Named("trades", run.TotalTrades),
		sql.Named("winRate", run.WinRate),
		sql.Named("expR", run.ExpectancyR),
		sql.Named("pf", run.ProfitFactor),
		sql.Named("ddPct", run.MaxDrawdownPct),
		sql.Named("netPct", run.NetPnLPct),
	).Scan(&run.ID, &run.CreatedAt)
	if err != nil {
		return models.BacktestRun{}, err
	}
	return run, nil
}

func (s *Store) ListBacktestRuns(ctx context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]models.BacktestRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT TOP (@lim)
			r.Id, r.SymbolId, s.ExchangePair, r.Timeframe, r.StrategyId,
			r.StartDate, r.EndDate, r.TotalTrades, r.WinRate, r.ExpectancyR,
			r.ProfitFactor, r.MaxDrawdownPct, r.NetPnLPct, r.CreatedAt
		FROM dbo.BacktestRuns r
		INNER JOIN dbo.Symbols s ON s.Id = r.SymbolId
		WHERE (@sid = 0 OR r.SymbolId = @sid)
		  AND (@tf = '' OR r.Timeframe = @tf)
		  AND (@strat = '' OR r.StrategyId = @strat)
		ORDER BY r.CreatedAt DESC, r.Id DESC`,
		sql.Named("lim", limit),
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.BacktestRun, 0)
	for rows.Next() {
		var r models.BacktestRun
		if err := rows.Scan(
			&r.ID, &r.SymbolID, &r.ExchangePair, &r.Timeframe, &r.StrategyID,
			&r.StartDate, &r.EndDate, &r.TotalTrades, &r.WinRate, &r.ExpectancyR,
			&r.ProfitFactor, &r.MaxDrawdownPct, &r.NetPnLPct, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListStrategyStats(ctx context.Context, symbolID int64, timeframe, strategyID string) ([]models.StrategyStat, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT st.Id, st.SymbolId, s.ExchangePair, st.Timeframe, st.StrategyId, st.Regime,
			st.SampleSize, st.WinRate, st.AvgWinR, st.AvgLossR, st.ExpectancyR, st.ProfitFactor, st.MaxDrawdownR, st.IsEnabled, st.UpdatedAt
		FROM dbo.StrategyStats st
		INNER JOIN dbo.Symbols s ON s.Id = st.SymbolId
		WHERE (@sid = 0 OR st.SymbolId = @sid)
		  AND (@tf = '' OR st.Timeframe = @tf)
		  AND (@strat = '' OR st.StrategyId = @strat)
		ORDER BY st.UpdatedAt DESC, st.Id DESC`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.StrategyStat, 0)
	for rows.Next() {
		var st models.StrategyStat
		if err := rows.Scan(
			&st.ID, &st.SymbolID, &st.ExchangePair, &st.Timeframe, &st.StrategyID, &st.Regime,
			&st.SampleSize, &st.WinRate, &st.AvgWinR, &st.AvgLossR, &st.ExpectancyR,
			&st.ProfitFactor, &st.MaxDrawdownR, &st.IsEnabled, &st.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) GetStrategyStat(ctx context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyStat, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT st.Id, st.SymbolId, s.ExchangePair, st.Timeframe, st.StrategyId, st.Regime,
			st.SampleSize, st.WinRate, st.AvgWinR, st.AvgLossR, st.ExpectancyR, st.ProfitFactor, st.MaxDrawdownR, st.IsEnabled, st.UpdatedAt
		FROM dbo.StrategyStats st
		INNER JOIN dbo.Symbols s ON s.Id = st.SymbolId
		WHERE st.SymbolId = @sid AND st.Timeframe = @tf AND st.StrategyId = @strat AND st.Regime = @reg`,
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
		sql.Named("reg", regime),
	)
	var st models.StrategyStat
	if err := row.Scan(
		&st.ID, &st.SymbolID, &st.ExchangePair, &st.Timeframe, &st.StrategyID, &st.Regime,
		&st.SampleSize, &st.WinRate, &st.AvgWinR, &st.AvgLossR, &st.ExpectancyR,
		&st.ProfitFactor, &st.MaxDrawdownR, &st.IsEnabled, &st.UpdatedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &st, nil
}

func (s *Store) ListPendingPredictions(ctx context.Context) ([]models.Prediction, error) {
	return s.ListPredictions(ctx, 0, "", "", "PENDING", 200)
}

func (s *Store) ListPredictions(ctx context.Context, symbolID int64, timeframe, strategyID, status string, limit int) ([]models.Prediction, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT TOP (@lim)
			p.Id, p.SymbolId, s.ExchangePair, p.Timeframe, p.StrategyId, p.Regime, p.Direction,
			p.EntryPrice, p.StopLoss, p.TakeProfit, p.ExpectedRR, p.Confidence, p.ReasonJSON, p.FeaturesJSON,
			p.Status, p.ActualR, p.MFE, p.MAE, p.CreatedAt, p.ExpiresAt, p.ResolvedAt
		FROM dbo.Predictions p
		INNER JOIN dbo.Symbols s ON s.Id = p.SymbolId
		WHERE (@sid = 0 OR p.SymbolId = @sid)
		  AND (@tf = '' OR p.Timeframe = @tf)
		  AND (@strat = '' OR p.StrategyId = @strat)
		  AND (@status = '' OR p.Status = @status)
		ORDER BY p.CreatedAt DESC, p.Id DESC`,
		sql.Named("lim", limit),
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
		sql.Named("status", status),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPredictions(rows)
}

func (s *Store) ListResolvedPredictionsWindow(ctx context.Context, symbolID int64, timeframe, strategyID, regime string, limit int) ([]models.Prediction, error) {
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT TOP (@lim)
			p.Id, p.SymbolId, s.ExchangePair, p.Timeframe, p.StrategyId, p.Regime, p.Direction,
			p.EntryPrice, p.StopLoss, p.TakeProfit, p.ExpectedRR, p.Confidence, p.ReasonJSON, p.FeaturesJSON,
			p.Status, p.ActualR, p.MFE, p.MAE, p.CreatedAt, p.ExpiresAt, p.ResolvedAt
		FROM dbo.Predictions p
		INNER JOIN dbo.Symbols s ON s.Id = p.SymbolId
		WHERE p.SymbolId = @sid
		  AND p.Timeframe = @tf
		  AND p.StrategyId = @strat
		  AND p.Regime = @reg
		  AND p.Status IN ('WIN', 'LOSS', 'EXPIRED')
		ORDER BY p.ResolvedAt DESC, p.Id DESC`,
		sql.Named("lim", limit),
		sql.Named("sid", symbolID),
		sql.Named("tf", timeframe),
		sql.Named("strat", strategyID),
		sql.Named("reg", regime),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPredictions(rows)
}

func scanPredictions(rows *sql.Rows) ([]models.Prediction, error) {
	out := make([]models.Prediction, 0)
	for rows.Next() {
		var p models.Prediction
		var actualR, mfe, mae sql.NullFloat64
		var expiresAt, resolvedAt sql.NullTime
		if err := rows.Scan(
			&p.ID, &p.SymbolID, &p.ExchangePair, &p.Timeframe, &p.StrategyID, &p.Regime, &p.Direction,
			&p.EntryPrice, &p.StopLoss, &p.TakeProfit, &p.ExpectedRR, &p.Confidence, &p.ReasonJSON, &p.FeaturesJSON,
			&p.Status, &actualR, &mfe, &mae, &p.CreatedAt, &expiresAt, &resolvedAt,
		); err != nil {
			return nil, err
		}
		if actualR.Valid {
			v := actualR.Float64
			p.ActualR = &v
		}
		if mfe.Valid {
			v := mfe.Float64
			p.MFE = &v
		}
		if mae.Valid {
			v := mae.Float64
			p.MAE = &v
		}
		if expiresAt.Valid {
			t := expiresAt.Time
			p.ExpiresAt = &t
		}
		if resolvedAt.Valid {
			t := resolvedAt.Time
			p.ResolvedAt = &t
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) OpenPaperTrade(ctx context.Context, t models.Trade) (int64, error) {
	var cid sql.NullString
	if t.ClientOrderID != "" {
		cid = sql.NullString{String: t.ClientOrderID, Valid: true}
	}
	var id int64
	err := s.DB.QueryRowContext(ctx, `
		IF @cid IS NOT NULL AND EXISTS (SELECT 1 FROM dbo.Trades WHERE ClientOrderID = @cid)
			SELECT Id FROM dbo.Trades WHERE ClientOrderID = @cid;
		ELSE
			INSERT INTO dbo.Trades (
				PredictionId, ClientOrderID, Mode, SymbolId, Side, Quantity,
				EntryPrice, ExitPrice, Fees, Slippage, PnL, PnLR, OpenedAt, ClosedAt
			)
			OUTPUT inserted.Id
			VALUES (
				@pid, @cid, @mode, @sid, @side, @qty,
				@entry, NULL, @fees, @slip, 0, 0, @opened, NULL
			);`,
		sql.Named("pid", t.PredictionID),
		sql.Named("cid", cid),
		sql.Named("mode", t.Mode),
		sql.Named("sid", t.SymbolID),
		sql.Named("side", t.Side),
		sql.Named("qty", t.Quantity),
		sql.Named("entry", t.EntryPrice),
		sql.Named("fees", t.Fees),
		sql.Named("slip", t.Slippage),
		sql.Named("opened", t.OpenedAt.UTC()),
	).Scan(&id)
	return id, err
}

func (s *Store) ClosePaperTrade(ctx context.Context, id int64, exitPrice, fees, slippage, pnl, pnlR float64, closedAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE dbo.Trades
		SET ExitPrice = @exit, Fees = @fees, Slippage = @slip, PnL = @pnl, PnLR = @pnlR, ClosedAt = @closed
		WHERE Id = @id AND ClosedAt IS NULL`,
		sql.Named("id", id),
		sql.Named("exit", exitPrice),
		sql.Named("fees", fees),
		sql.Named("slip", slippage),
		sql.Named("pnl", pnl),
		sql.Named("pnlR", pnlR),
		sql.Named("closed", closedAt.UTC()),
	)
	return err
}

func (s *Store) ListOpenPaperTrades(ctx context.Context) ([]models.OpenPaperTrade, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT
			t.Id, t.PredictionId, ISNULL(t.ClientOrderID, ''),
			s.Id, s.QueryName, s.DisplayName, s.ExchangePair, s.AssetClass, s.CreatedAt,
			t.Side, t.Quantity, t.EntryPrice, t.Fees, t.Slippage, t.OpenedAt,
			ISNULL(p.StopLoss, 0), ISNULL(p.TakeProfit, 0), ISNULL(p.StrategyId, ''), ISNULL(p.Timeframe, ''), ISNULL(p.Regime, '')
		FROM dbo.Trades t
		INNER JOIN dbo.Symbols s ON s.Id = t.SymbolId
		LEFT JOIN dbo.Predictions p ON p.Id = t.PredictionId
		WHERE t.Mode = 'PAPER' AND t.ClosedAt IS NULL
		ORDER BY t.OpenedAt ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.OpenPaperTrade, 0)
	for rows.Next() {
		var item models.OpenPaperTrade
		var pid sql.NullInt64
		var asset string
		if err := rows.Scan(
			&item.ID, &pid, &item.ClientOrderID,
			&item.Symbol.ID, &item.Symbol.QueryName, &item.Symbol.DisplayName, &item.Symbol.ExchangePair, &asset, &item.Symbol.CreatedAt,
			&item.Side, &item.Quantity, &item.EntryPrice, &item.Fees, &item.Slippage, &item.OpenedAt,
			&item.StopLoss, &item.TakeProfit, &item.StrategyID, &item.Timeframe, &item.Regime,
		); err != nil {
			return nil, err
		}
		item.Symbol.AssetClass = models.AssetClass(asset)
		if pid.Valid {
			v := pid.Int64
			item.PredictionID = &v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetPaperPnLSummary(ctx context.Context, dayStartUTC time.Time) (totalClosedPnL, dailyClosedPnL float64, err error) {
	err = s.DB.QueryRowContext(ctx, `
		SELECT
			ISNULL(SUM(PnL), 0),
			ISNULL(SUM(CASE WHEN ClosedAt >= @dayStart THEN PnL ELSE 0 END), 0)
		FROM dbo.Trades
		WHERE Mode = 'PAPER' AND ClosedAt IS NOT NULL`,
		sql.Named("dayStart", dayStartUTC.UTC()),
	).Scan(&totalClosedPnL, &dailyClosedPnL)
	return totalClosedPnL, dailyClosedPnL, err
}

func (s *Store) GetDatasetPriceStats(ctx context.Context, symbolID int64) (*models.DatasetPriceStats, error) {
	var (
		count int
		high  sql.NullFloat64
		low   sql.NullFloat64
		first sql.NullTime
		last  sql.NullTime
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*), MAX(High), MIN(Low), MIN(OpenTime), MAX(OpenTime)
		FROM dbo.Candles
		WHERE SymbolId = @sid`,
		sql.Named("sid", symbolID),
	).Scan(&count, &high, &low, &first, &last)
	if err != nil {
		return nil, err
	}

	out := &models.DatasetPriceStats{CandleCount: count}
	if high.Valid {
		v := high.Float64
		out.High = &v
	}
	if low.Valid {
		v := low.Float64
		out.Low = &v
	}
	if first.Valid {
		t := first.Time
		out.FirstOpenTime = &t
	}
	if last.Valid {
		t := last.Time
		out.LastOpenTime = &t
	}

	if count > 0 {
		var latestClose sql.NullFloat64
		err := s.DB.QueryRowContext(ctx, `
			SELECT TOP 1 [Close]
			FROM dbo.Candles
			WHERE SymbolId = @sid
			ORDER BY OpenTime DESC`,
			sql.Named("sid", symbolID),
		).Scan(&latestClose)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if latestClose.Valid {
			v := latestClose.Float64
			out.LatestClose = &v
		}
	}
	return out, nil
}

func (s *Store) GetCoinMetrics(ctx context.Context, exchangePair string) (*models.CoinMetrics, error) {
	var (
		m                                 models.CoinMetrics
		cp, mc, sup, ath, athPct, atl, atlPct sql.NullFloat64
		rank                              sql.NullInt64
		athDate, atlDate                  sql.NullTime
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT
			ExchangePair, CoinGeckoId, Currency,
			CurrentPrice, MarketCap, MarketCapRank, CirculatingSupply,
			ATH, ATHChangePct, ATHDate,
			ATL, ATLChangePct, ATLDate,
			FetchedAt
		FROM dbo.CoinMetrics
		WHERE ExchangePair = @pair`,
		sql.Named("pair", exchangePair),
	).Scan(
		&m.ExchangePair, &m.CoinGeckoID, &m.Currency,
		&cp, &mc, &rank, &sup,
		&ath, &athPct, &athDate,
		&atl, &atlPct, &atlDate,
		&m.FetchedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if cp.Valid {
		v := cp.Float64
		m.CurrentPrice = &v
	}
	if mc.Valid {
		v := mc.Float64
		m.MarketCap = &v
	}
	if rank.Valid {
		v := int(rank.Int64)
		m.MarketCapRank = &v
	}
	if sup.Valid {
		v := sup.Float64
		m.CirculatingSupply = &v
	}
	if ath.Valid {
		v := ath.Float64
		m.ATH = &v
	}
	if athPct.Valid {
		v := athPct.Float64
		m.ATHChangePct = &v
	}
	if athDate.Valid {
		t := athDate.Time
		m.ATHDate = &t
	}
	if atl.Valid {
		v := atl.Float64
		m.ATL = &v
	}
	if atlPct.Valid {
		v := atlPct.Float64
		m.ATLChangePct = &v
	}
	if atlDate.Valid {
		t := atlDate.Time
		m.ATLDate = &t
	}
	return &m, nil
}

func (s *Store) UpsertCoinMetrics(ctx context.Context, m models.CoinMetrics) error {
	toNullFloat := func(p *float64) sql.NullFloat64 {
		if p == nil {
			return sql.NullFloat64{}
		}
		return sql.NullFloat64{Float64: *p, Valid: true}
	}
	toNullInt := func(p *int) sql.NullInt64 {
		if p == nil {
			return sql.NullInt64{}
		}
		return sql.NullInt64{Int64: int64(*p), Valid: true}
	}
	toNullTime := func(p *time.Time) sql.NullTime {
		if p == nil {
			return sql.NullTime{}
		}
		return sql.NullTime{Time: p.UTC(), Valid: true}
	}

	_, err := s.DB.ExecContext(ctx, `
		MERGE dbo.CoinMetrics AS target
		USING (SELECT @pair AS ExchangePair) AS src
		ON target.ExchangePair = src.ExchangePair
		WHEN MATCHED THEN
			UPDATE SET
				CoinGeckoId = @cgid,
				Currency = @cur,
				CurrentPrice = @cp,
				MarketCap = @mc,
				MarketCapRank = @rank,
				CirculatingSupply = @sup,
				ATH = @ath,
				ATHChangePct = @athPct,
				ATHDate = @athDate,
				ATL = @atl,
				ATLChangePct = @atlPct,
				ATLDate = @atlDate,
				FetchedAt = @fetched
		WHEN NOT MATCHED THEN
			INSERT (
				ExchangePair, CoinGeckoId, Currency,
				CurrentPrice, MarketCap, MarketCapRank, CirculatingSupply,
				ATH, ATHChangePct, ATHDate,
				ATL, ATLChangePct, ATLDate,
				FetchedAt
			)
			VALUES (
				@pair, @cgid, @cur,
				@cp, @mc, @rank, @sup,
				@ath, @athPct, @athDate,
				@atl, @atlPct, @atlDate,
				@fetched
			);`,
		sql.Named("pair", m.ExchangePair),
		sql.Named("cgid", m.CoinGeckoID),
		sql.Named("cur", m.Currency),
		sql.Named("cp", toNullFloat(m.CurrentPrice)),
		sql.Named("mc", toNullFloat(m.MarketCap)),
		sql.Named("rank", toNullInt(m.MarketCapRank)),
		sql.Named("sup", toNullFloat(m.CirculatingSupply)),
		sql.Named("ath", toNullFloat(m.ATH)),
		sql.Named("athPct", toNullFloat(m.ATHChangePct)),
		sql.Named("athDate", toNullTime(m.ATHDate)),
		sql.Named("atl", toNullFloat(m.ATL)),
		sql.Named("atlPct", toNullFloat(m.ATLChangePct)),
		sql.Named("atlDate", toNullTime(m.ATLDate)),
		sql.Named("fetched", m.FetchedAt.UTC()),
	)
	return err
}
