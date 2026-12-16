package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"tradebot/internal/models"
)

type fakeStore struct {
	symbols   map[string]models.Symbol
	candles   map[string][]models.Candle
	metas     map[string]models.DatasetMeta
	nextID    int64
	findErr   error
	countErr  error
	upsertErr error
	saveErr   error
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		symbols: make(map[string]models.Symbol),
		candles: make(map[string][]models.Candle),
		metas:   make(map[string]models.DatasetMeta),
		nextID:  1,
	}
}

func cacheKey(symbolID int64, tf string) string {
	return string(rune('0'+symbolID)) + ":" + tf
}

func (f *fakeStore) FindSymbolByQuery(_ context.Context, query string) (*models.Symbol, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	for _, s := range f.symbols {
		if s.ExchangePair == query || s.QueryName == query || s.DisplayName == query {
			cp := s
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *fakeStore) UpsertSymbol(_ context.Context, sym models.Symbol) (models.Symbol, error) {
	if f.upsertErr != nil {
		return models.Symbol{}, f.upsertErr
	}
	if existing, ok := f.symbols[sym.ExchangePair]; ok {
		sym.ID = existing.ID
		sym.CreatedAt = existing.CreatedAt
		f.symbols[sym.ExchangePair] = sym
		return sym, nil
	}
	sym.ID = f.nextID
	f.nextID++
	sym.CreatedAt = time.Now().UTC()
	f.symbols[sym.ExchangePair] = sym
	return sym, nil
}

func (f *fakeStore) CountCandles(_ context.Context, symbolID int64, timeframe string) (int, error) {
	if f.countErr != nil {
		return 0, f.countErr
	}
	return len(f.candles[cacheKey(symbolID, timeframe)]), nil
}

func (f *fakeStore) GetCandles(_ context.Context, symbolID int64, timeframe string) ([]models.Candle, error) {
	list := f.candles[cacheKey(symbolID, timeframe)]
	out := make([]models.Candle, len(list))
	copy(out, list)
	return out, nil
}

func (f *fakeStore) GetDatasetMeta(_ context.Context, symbolID int64, timeframe string) (*models.DatasetMeta, error) {
	m, ok := f.metas[cacheKey(symbolID, timeframe)]
	if !ok {
		return nil, nil
	}
	cp := m
	return &cp, nil
}

func (f *fakeStore) ReplaceCandles(_ context.Context, symbolID int64, timeframe string, candles []models.Candle, source string) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	k := cacheKey(symbolID, timeframe)
	cp := make([]models.Candle, len(candles))
	copy(cp, candles)
	f.candles[k] = cp
	var first, last *time.Time
	if len(cp) > 0 {
		t0 := cp[0].OpenTime
		t1 := cp[len(cp)-1].OpenTime
		first = &t0
		last = &t1
	}
	f.metas[k] = models.DatasetMeta{
		SymbolID:      symbolID,
		Timeframe:     timeframe,
		CandleCount:   len(cp),
		FirstOpenTime: first,
		LastOpenTime:  last,
		Source:        source,
		FetchedAt:     time.Now().UTC(),
	}
	return nil
}

func (f *fakeStore) ListCachedSymbols(_ context.Context) ([]models.SymbolSummary, error) {
	return nil, nil
}

func (f *fakeStore) InsertBacktestRun(_ context.Context, run models.BacktestRun) (models.BacktestRun, error) {
	run.ID = 1
	return run, nil
}

func (f *fakeStore) UpsertStrategyStat(_ context.Context, st models.StrategyStat) (models.StrategyStat, error) {
	st.ID = 1
	return st, nil
}

func (f *fakeStore) ListBacktestRuns(_ context.Context, _ int64, _, _ string, _ int) ([]models.BacktestRun, error) {
	return []models.BacktestRun{}, nil
}

func (f *fakeStore) ListStrategyStats(_ context.Context, _ int64, _, _ string) ([]models.StrategyStat, error) {
	return []models.StrategyStat{}, nil
}

func (f *fakeStore) GetDatasetPriceStats(_ context.Context, symbolID int64) (*models.DatasetPriceStats, error) {
	stats := &models.DatasetPriceStats{}
	var latest time.Time
	for _, candles := range f.candles {
		for _, c := range candles {
			if c.SymbolID != 0 && c.SymbolID != symbolID {
				continue
			}
			stats.CandleCount++
			if stats.High == nil || c.High > *stats.High {
				v := c.High
				stats.High = &v
			}
			if stats.Low == nil || c.Low < *stats.Low {
				v := c.Low
				stats.Low = &v
			}
			if latest.IsZero() || !c.OpenTime.Before(latest) {
				latest = c.OpenTime
				v := c.Close
				stats.LatestClose = &v
			}
		}
	}
	return stats, nil
}

type fakeBinance struct {
	valid       bool
	validateErr error
	candles     []models.Candle
	fetchErr    error
	validateHit int
	fetchHit    int
}

func (f *fakeBinance) ValidatePair(_ context.Context, _ string) (bool, error) {
	f.validateHit++
	return f.valid, f.validateErr
}

func (f *fakeBinance) FetchHistory(_ context.Context, _, _ string) ([]models.Candle, error) {
	f.fetchHit++
	return f.candles, f.fetchErr
}

type fakeYahoo struct {
	candles  []models.Candle
	fetchErr error
	fetchHit int
}

func (f *fakeYahoo) FetchHistory(_ context.Context, _, _ string) ([]models.Candle, error) {
	f.fetchHit++
	return f.candles, f.fetchErr
}

func TestGetOrDownload_CacheHitSkipsExternalHTTP(t *testing.T) {
	store := newFakeStore()
	sym, _ := store.UpsertSymbol(context.Background(), models.Symbol{
		QueryName:    "solana",
		DisplayName:  "سولانا",
		ExchangePair: "SOLUSDT",
		AssetClass:   models.AssetCrypto,
	})
	_ = store.ReplaceCandles(context.Background(), sym.ID, "1d", []models.Candle{
		{Timeframe: "1d", OpenTime: time.Unix(1700000000, 0).UTC(), Open: 50, High: 55, Low: 49, Close: 54, Volume: 1000},
	}, "binance")

	binance := &fakeBinance{valid: true}
	yahoo := &fakeYahoo{}
	svc := NewHistoryServiceWithDeps(store, binance, yahoo)

	resp, err := svc.GetOrDownload(context.Background(), "SOLUSDT", "1d", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Source != "cache" {
		t.Fatalf("Source = %q, want cache", resp.Source)
	}
	if binance.validateHit != 0 || binance.fetchHit != 0 || yahoo.fetchHit != 0 {
		t.Fatalf("expected 0 upstream calls on cache hit, got validate=%d binanceFetch=%d yahooFetch=%d",
			binance.validateHit, binance.fetchHit, yahoo.fetchHit)
	}
}

func TestGetOrDownload_YahooDownloadThenCache(t *testing.T) {
	store := newFakeStore()
	binance := &fakeBinance{valid: true}
	t1 := time.Unix(1700000000, 0).UTC()
	t2 := time.Unix(1700086400, 0).UTC()
	yahoo := &fakeYahoo{
		candles: []models.Candle{
			{Timeframe: "1d", OpenTime: t2, Open: 2010, High: 2020, Low: 2005, Close: 2015, Volume: 100},
			{Timeframe: "1d", OpenTime: t1, Open: 2000, High: 2012, Low: 1995, Close: 2010, Volume: 80},
			{Timeframe: "1d", OpenTime: t2, Open: 2010, High: 2025, Low: 2005, Close: 2020, Volume: 120}, // duplicate timestamp
		},
	}
	svc := NewHistoryServiceWithDeps(store, binance, yahoo)

	resp, err := svc.GetOrDownload(context.Background(), "GC=F", "1d", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Source != "download" {
		t.Fatalf("Source = %q, want download", resp.Source)
	}
	if resp.Meta == nil || resp.Meta.Source != "yahoo" {
		t.Fatalf("Meta.Source = %+v, want yahoo", resp.Meta)
	}
	if resp.CandleCount != 2 {
		t.Fatalf("CandleCount = %d, want 2 deduplicated candles", resp.CandleCount)
	}
	if !resp.Candles[0].OpenTime.Before(resp.Candles[1].OpenTime) {
		t.Fatalf("expected ascending candle order")
	}
	if binance.validateHit != 0 || binance.fetchHit != 0 {
		t.Fatalf("expected no binance calls for Yahoo pair")
	}
	if yahoo.fetchHit != 1 {
		t.Fatalf("yahoo fetchHit = %d, want 1", yahoo.fetchHit)
	}

	// Second call using alias "gold" should hit cache without calling Yahoo again.
	cachedResp, err := svc.GetOrDownload(context.Background(), "gold", "1d", false)
	if err != nil {
		t.Fatalf("unexpected cache error: %v", err)
	}
	if cachedResp.Source != "cache" {
		t.Fatalf("second Source = %q, want cache", cachedResp.Source)
	}
	if yahoo.fetchHit != 1 {
		t.Fatalf("yahoo fetchHit after cache read = %d, want 1", yahoo.fetchHit)
	}

	// Force refresh hits Yahoo again.
	forcedResp, err := svc.GetOrDownload(context.Background(), "GC=F", "1d", true)
	if err != nil {
		t.Fatalf("unexpected force error: %v", err)
	}
	if forcedResp.Source != "download" || yahoo.fetchHit != 2 {
		t.Fatalf("expected force download with yahoo fetchHit=2, got source=%q hit=%d", forcedResp.Source, yahoo.fetchHit)
	}
}

func TestGetOrDownload_ErrorKinds(t *testing.T) {
	ctx := context.Background()

	svcBadTF := NewHistoryServiceWithDeps(newFakeStore(), &fakeBinance{}, &fakeYahoo{})
	if _, err := svcBadTF.GetOrDownload(ctx, "SOLUSDT", "2h", false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad timeframe err = %v, want ErrInvalidInput", err)
	}

	if _, err := svcBadTF.GetOrDownload(ctx, "", "1d", false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty symbol err = %v, want ErrInvalidInput", err)
	}

	svcInvalidPair := NewHistoryServiceWithDeps(newFakeStore(), &fakeBinance{valid: false}, &fakeYahoo{})
	if _, err := svcInvalidPair.GetOrDownload(ctx, "FAKECOIN", "1d", false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unavailable pair err = %v, want ErrInvalidInput", err)
	}

	svcUpstream := NewHistoryServiceWithDeps(newFakeStore(), &fakeBinance{validateErr: errors.New("timeout")}, &fakeYahoo{})
	if _, err := svcUpstream.GetOrDownload(ctx, "SOLUSDT", "1d", false); !errors.Is(err, ErrUpstream) {
		t.Fatalf("upstream err = %v, want ErrUpstream", err)
	}

	storeErr := newFakeStore()
	storeErr.findErr = errors.New("sql connection refused")
	svcDB := NewHistoryServiceWithDeps(storeErr, &fakeBinance{}, &fakeYahoo{})
	if _, err := svcDB.GetOrDownload(ctx, "SOLUSDT", "1d", false); !errors.Is(err, ErrDatabase) {
		t.Fatalf("db err = %v, want ErrDatabase", err)
	}
}

type fakeFunding struct {
	rate float64
	hits int
}

func (f *fakeFunding) FetchFundingRate(_ context.Context, _ string) (float64, error) {
	f.hits++
	return f.rate, nil
}

func TestRunBacktest_WiresFundingRate(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	sym, _ := store.UpsertSymbol(ctx, models.Symbol{
		QueryName:    "solana",
		DisplayName:  "سولانا",
		ExchangePair: "SOLUSDT",
		AssetClass:   models.AssetCrypto,
	})

	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 90)
	for i := range candles {
		p := 100.0 + float64(i)*0.5
		candles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      p,
			High:      p + 1.5,
			Low:       p - 1.0,
			Close:     p + 0.4,
			Volume:    1000,
		}
	}
	_ = store.ReplaceCandles(ctx, sym.ID, "1h", candles, "binance")

	ff := &fakeFunding{rate: 0.002}
	svc := NewHistoryServiceWithDeps(store, &fakeBinance{}, &fakeYahoo{})
	svc.SetFundingClient(ff)

	resp, err := svc.RunBacktest(ctx, BacktestRequest{
		Symbol:     "SOLUSDT",
		Timeframe:  "1h",
		StrategyID: "trend_ob_fvg",
	})
	if err != nil {
		t.Fatalf("RunBacktest error: %v", err)
	}
	if ff.hits != 1 {
		t.Fatalf("expected FetchFundingRate called once, got %d", ff.hits)
	}
	if len(resp.Results) != 1 || resp.Results[0].Run.TotalTrades != 0 {
		t.Fatalf("expected crowded long funding (0.002) to block LONG trades in backtest, got %+v", resp.Results)
	}
}
