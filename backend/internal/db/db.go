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
		   OR LOWER(LEFT(ExchangePair, LEN(ExchangePair)-4)) = LOWER(@q)`,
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
