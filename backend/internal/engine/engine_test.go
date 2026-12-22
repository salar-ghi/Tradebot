package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"tradebot/internal/data"
	"tradebot/internal/db"
	"tradebot/internal/market"
	"tradebot/internal/models"
	"tradebot/internal/risk"
	"tradebot/internal/strategy"
)

type memStore struct {
	symbols     map[string]models.Symbol
	candles     map[string][]models.Candle
	metas       map[string]models.DatasetMeta
	predictions []models.Prediction
	stats       map[string]models.StrategyStat
	valRuns     []db.ValidationRun
	openTrades  map[int64]models.OpenPaperTrade
	closedPnLs  []struct {
		pnl    float64
		closed time.Time
	}
	nextID int64
}

func newMemStore() *memStore {
	return &memStore{
		symbols:    make(map[string]models.Symbol),
		candles:    make(map[string][]models.Candle),
		metas:      make(map[string]models.DatasetMeta),
		stats:      make(map[string]models.StrategyStat),
		openTrades: make(map[int64]models.OpenPaperTrade),
		nextID:     1,
	}
}

func (m *memStore) FindSymbolByQuery(_ context.Context, query string) (*models.Symbol, error) {
	for _, s := range m.symbols {
		if s.ExchangePair == query || s.QueryName == query {
			cp := s
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *memStore) GetCandles(_ context.Context, symbolID int64, timeframe string) ([]models.Candle, error) {
	return m.candles[fmt.Sprintf("%d:%s", symbolID, timeframe)], nil
}

func (m *memStore) GetDatasetMeta(_ context.Context, symbolID int64, timeframe string) (*models.DatasetMeta, error) {
	if meta, ok := m.metas[fmt.Sprintf("%d:%s", symbolID, timeframe)]; ok {
		cp := meta
		return &cp, nil
	}
	return nil, nil
}

func (m *memStore) InsertPrediction(_ context.Context, p models.Prediction) (models.Prediction, error) {
	p.ID = m.nextID
	m.nextID++
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}
	for _, s := range m.symbols {
		if s.ID == p.SymbolID {
			p.ExchangePair = s.ExchangePair
		}
	}
	m.predictions = append(m.predictions, p)
	return p, nil
}

func (m *memStore) ResolvePrediction(_ context.Context, id int64, status string, actualR, mfe, mae float64, resolvedAt time.Time) error {
	for i := range m.predictions {
		if m.predictions[i].ID == id {
			m.predictions[i].Status = status
			m.predictions[i].ActualR = &actualR
			m.predictions[i].MFE = &mfe
			m.predictions[i].MAE = &mae
			t := resolvedAt
			m.predictions[i].ResolvedAt = &t
			break
		}
	}
	return nil
}

func (m *memStore) ListPendingPredictions(_ context.Context) ([]models.Prediction, error) {
	var out []models.Prediction
	for _, p := range m.predictions {
		if p.Status == "PENDING" {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *memStore) ListPredictions(_ context.Context, symbolID int64, timeframe, strategyID, status string, limit int) ([]models.Prediction, error) {
	var out []models.Prediction
	for i := len(m.predictions) - 1; i >= 0; i-- {
		p := m.predictions[i]
		if symbolID != 0 && p.SymbolID != symbolID {
			continue
		}
		if timeframe != "" && p.Timeframe != timeframe {
			continue
		}
		if strategyID != "" && p.StrategyID != strategyID {
			continue
		}
		if status != "" && p.Status != status {
			continue
		}
		out = append(out, p)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *memStore) ListResolvedPredictionsWindow(_ context.Context, symbolID int64, timeframe, strategyID, regime string, limit int) ([]models.Prediction, error) {
	var out []models.Prediction
	for i := len(m.predictions) - 1; i >= 0; i-- {
		p := m.predictions[i]
		if p.SymbolID == symbolID && p.Timeframe == timeframe && p.StrategyID == strategyID && p.Regime == regime && p.Status != "PENDING" {
			out = append(out, p)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func statMapKey(sid int64, tf, strat, reg string) string {
	return fmt.Sprintf("%d:%s:%s:%s", sid, tf, strat, reg)
}

func (m *memStore) GetStrategyStat(_ context.Context, symbolID int64, timeframe, strategyID, regime string) (*models.StrategyStat, error) {
	if st, ok := m.stats[statMapKey(symbolID, timeframe, strategyID, regime)]; ok {
		cp := st
		return &cp, nil
	}
	return nil, nil
}

func (m *memStore) UpsertStrategyStat(_ context.Context, st models.StrategyStat) (models.StrategyStat, error) {
	if st.ID == 0 {
		st.ID = m.nextID
		m.nextID++
	}
	st.UpdatedAt = time.Now().UTC()
	m.stats[statMapKey(st.SymbolID, st.Timeframe, st.StrategyID, st.Regime)] = st
	return st, nil
}

func (m *memStore) ListStrategyStats(_ context.Context, symbolID int64, timeframe, strategyID string) ([]models.StrategyStat, error) {
	var out []models.StrategyStat
	for _, st := range m.stats {
		if symbolID != 0 && st.SymbolID != symbolID {
			continue
		}
		if timeframe != "" && st.Timeframe != timeframe {
			continue
		}
		if strategyID != "" && st.StrategyID != strategyID {
			continue
		}
		out = append(out, st)
	}
	return out, nil
}

func (m *memStore) ListValidationRuns(_ context.Context, symbolID int64, timeframe, strategyID string, limit int) ([]db.ValidationRun, error) {
	out := make([]db.ValidationRun, 0)
	for i := len(m.valRuns) - 1; i >= 0; i-- {
		r := m.valRuns[i]
		if symbolID != 0 && r.SymbolID != symbolID {
			continue
		}
		if timeframe != "" && r.Timeframe != timeframe {
			continue
		}
		if strategyID != "" && r.StrategyID != strategyID {
			continue
		}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *memStore) OpenPaperTrade(_ context.Context, t models.Trade) (int64, error) {
	id := m.nextID
	m.nextID++
	var sym models.Symbol
	for _, s := range m.symbols {
		if s.ID == t.SymbolID {
			sym = s
		}
	}
	m.openTrades[id] = models.OpenPaperTrade{
		ID:            id,
		PredictionID:  t.PredictionID,
		ClientOrderID: t.ClientOrderID,
		Symbol:        sym,
		Side:         t.Side,
		Quantity:     t.Quantity,
		EntryPrice:   t.EntryPrice,
		Fees:         t.Fees,
		Slippage:     t.Slippage,
		OpenedAt:     t.OpenedAt,
	}
	for _, p := range m.predictions {
		if t.PredictionID != nil && p.ID == *t.PredictionID {
			tr := m.openTrades[id]
			tr.StopLoss = p.StopLoss
			tr.TakeProfit = p.TakeProfit
			tr.StrategyID = p.StrategyID
			tr.Timeframe = p.Timeframe
			tr.Regime = p.Regime
			m.openTrades[id] = tr
		}
	}
	return id, nil
}

func (m *memStore) ClosePaperTrade(_ context.Context, id int64, _ float64, _ float64, _ float64, pnl, _ float64, closedAt time.Time) error {
	delete(m.openTrades, id)
	m.closedPnLs = append(m.closedPnLs, struct {
		pnl    float64
		closed time.Time
	}{pnl: pnl, closed: closedAt})
	return nil
}

func (m *memStore) ListOpenPaperTrades(_ context.Context) ([]models.OpenPaperTrade, error) {
	out := make([]models.OpenPaperTrade, 0, len(m.openTrades))
	for _, t := range m.openTrades {
		out = append(out, t)
	}
	return out, nil
}

func (m *memStore) GetPaperPnLSummary(_ context.Context, dayStartUTC time.Time) (totalClosedPnL, dailyClosedPnL float64, err error) {
	for _, c := range m.closedPnLs {
		totalClosedPnL += c.pnl
		if !c.closed.Before(dayStartUTC) {
			dailyClosedPnL += c.pnl
		}
	}
	return totalClosedPnL, dailyClosedPnL, nil
}

type memFeed struct {
	store *memStore
}

func (f *memFeed) GetOrDownload(_ context.Context, query, timeframe string, _ bool) (*models.HistoryResponse, error) {
	for _, s := range f.store.symbols {
		if s.ExchangePair == query || s.QueryName == query {
			c := f.store.candles[fmt.Sprintf("%d:%s", s.ID, timeframe)]
			return &models.HistoryResponse{Symbol: s, Timeframe: timeframe, Source: "cache", Candles: c, CandleCount: len(c)}, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func TestEngine_GradingRollingStatsAndAutoDisable(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	// Seed 19 resolved losing predictions + 1 PENDING prediction that hits SL on next candle.
	for i := 0; i < 19; i++ {
		r := -1.0
		rt := base.Add(time.Duration(i) * time.Hour)
		_, _ = store.InsertPrediction(ctx, models.Prediction{
			SymbolID:   1,
			Timeframe:  "1h",
			StrategyID: "trend_ob_fvg",
			Regime:     string(strategy.RegimeTrendingUp),
			Direction:  "LONG",
			EntryPrice: 100,
			StopLoss:   95,
			TakeProfit: 112.5,
			ExpectedRR: 2.5,
			Status:     "LOSS",
			ActualR:    &r,
			ResolvedAt: &rt,
		})
	}

	// 20th prediction is PENDING at sigTime = base + 20h, and candle at base + 21h drops below SL=95.
	sigBytes, _ := json.Marshal(reasonPayload{SignalTime: base.Add(20 * time.Hour)})
	p20, _ := store.InsertPrediction(ctx, models.Prediction{
		SymbolID:   1,
		Timeframe:  "1h",
		StrategyID: "trend_ob_fvg",
		Regime:     string(strategy.RegimeTrendingUp),
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   95,
		TakeProfit: 112.5,
		ExpectedRR: 2.5,
		ReasonJSON: string(sigBytes),
		Status:     "PENDING",
	})
	pid := p20.ID
	broker := NewPaperBroker(store, 10000.0)
	_, err := broker.PlaceOrder(ctx, OrderRequest{
		PredictionID: &pid,
		Symbol:       sol,
		Side:         "LONG",
		Quantity:     15,
		EntryPrice:   100,
		StopLoss:     95,
		TakeProfit:   112.5,
		OpenedAt:     base.Add(20 * time.Hour),
	})
	if err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	store.candles["1:1h"] = []models.Candle{
		{Timeframe: "1h", OpenTime: base.Add(20 * time.Hour), Open: 100, High: 101, Low: 99, Close: 100},
		{Timeframe: "1h", OpenTime: base.Add(21 * time.Hour), Open: 99, High: 100, Low: 94, Close: 95}, // SL hit
	}

	eng := NewEngine(store, &memFeed{store: store}, broker, risk.NewManager(risk.DefaultConfig()))
	eng.nowFn = func() time.Time { return base.Add(22 * time.Hour) }

	if err := eng.gradePendingPredictions(ctx, base.Add(22*time.Hour)); err != nil {
		t.Fatalf("gradePendingPredictions: %v", err)
	}

	// Check 20th prediction was graded LOSS and closed open trade.
	preds, _ := store.ListPredictions(ctx, 1, "1h", "trend_ob_fvg", "", 1)
	if preds[0].Status != "LOSS" || preds[0].ActualR == nil || *preds[0].ActualR >= 0 {
		t.Fatalf("expected 20th prediction graded LOSS with negative ActualR, got %+v", preds[0])
	}
	openPos, _ := broker.GetOpenPositions(ctx)
	if len(openPos) != 0 {
		t.Fatalf("expected 0 open positions after SL hit, got %d", len(openPos))
	}

	// Check StrategyStats recalculated with SampleSize=20 and IsEnabled=false (ExpectancyR < 0.15).
	stat, err := store.GetStrategyStat(ctx, 1, "1h", "trend_ob_fvg", string(strategy.RegimeTrendingUp))
	if err != nil || stat == nil {
		t.Fatalf("GetStrategyStat err=%v stat=%v", err, stat)
	}
	if stat.SampleSize != 20 || stat.IsEnabled || stat.ExpectancyR >= AutoDisableMinExpectancy {
		t.Fatalf("expected auto-disabled stat (SampleSize=20, ExpectancyR<0.15, IsEnabled=false), got %+v", stat)
	}
}

func TestEngine_KillSwitchStopsAndClosesAll(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	gold := models.Symbol{ID: 2, QueryName: "gold", ExchangePair: "GC=F", AssetClass: models.AssetForex}
	store.symbols["SOLUSDT"] = sol
	store.symbols["GC=F"] = gold

	broker := NewPaperBroker(store, 10000.0)
	_, _ = broker.PlaceOrder(ctx, OrderRequest{Symbol: sol, Side: "LONG", Quantity: 2, EntryPrice: 100, StopLoss: 95, TakeProfit: 115})
	_, _ = broker.PlaceOrder(ctx, OrderRequest{Symbol: gold, Side: "SHORT", Quantity: 1, EntryPrice: 2600, StopLoss: 2620, TakeProfit: 2550})

	eng := NewEngine(store, &memFeed{store: store}, broker, risk.NewManager(risk.DefaultConfig()))
	_, err := eng.Start(StartOptions{Symbols: []string{"SOLUSDT"}, Timeframes: []string{"1h"}, PollIntervalSec: 60})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	ks, err := eng.KillSwitch(ctx)
	if err != nil {
		t.Fatalf("KillSwitch: %v", err)
	}
	if ks.Status.Running || !ks.Status.KillSwitchActive {
		t.Fatalf("expected running=false and killSwitchActive=true, got %+v", ks.Status)
	}
	if ks.ClosedPositions != 2 || ks.Status.OpenPositionsCount != 0 {
		t.Fatalf("expected 2 closed positions and 0 remaining, got closed=%d open=%d", ks.ClosedPositions, ks.Status.OpenPositionsCount)
	}
}

func TestEngine_ProcessLiveTickResolvesPredictionAndBroadcasts(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	sigBytes, _ := json.Marshal(reasonPayload{SignalTime: base})
	pred, err := store.InsertPrediction(ctx, models.Prediction{
		SymbolID:   1,
		Timeframe:  "1h",
		StrategyID: "trend_ob_fvg",
		Regime:     string(strategy.RegimeTrendingUp),
		Direction:  "LONG",
		EntryPrice: 100,
		StopLoss:   95,
		TakeProfit: 112.5,
		ExpectedRR: 2.5,
		ReasonJSON: string(sigBytes),
		Status:     "PENDING",
	})
	if err != nil {
		t.Fatalf("InsertPrediction: %v", err)
	}

	broker := NewPaperBroker(store, 10000.0)
	pid := pred.ID
	if _, err := broker.PlaceOrder(ctx, OrderRequest{
		PredictionID: &pid,
		Symbol:       sol,
		Side:         "LONG",
		Quantity:     15,
		EntryPrice:   100,
		StopLoss:     95,
		TakeProfit:   112.5,
		OpenedAt:     base.Add(time.Hour),
	}); err != nil {
		t.Fatalf("PlaceOrder: %v", err)
	}

	eng := NewEngine(store, &memFeed{store: store}, broker, risk.NewManager(risk.DefaultConfig()))
	eng.nowFn = func() time.Time { return base.Add(75 * time.Minute) }

	subCh, unsub := eng.SubscribePredictions()
	defer unsub()

	// Live unclosed tick hits TakeProfit (113.0 >= 112.5).
	err = eng.ProcessLiveTick(ctx, market.LiveCandleEvent{
		Symbol:    "SOLUSDT",
		Timeframe: "1h",
		OpenTime:  base.Add(time.Hour),
		Open:      100,
		High:      113.0,
		Low:       99.0,
		Close:     112.8,
		Volume:    250,
		IsClosed:  false,
	})
	if err != nil {
		t.Fatalf("ProcessLiveTick: %v", err)
	}

	select {
	case ev := <-subCh:
		if ev.Event != "RESOLVED" || ev.Prediction.Status != "WIN" {
			t.Fatalf("broadcast = %+v, want RESOLVED WIN", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("expected PredictionUpdateEvent broadcast on live TP hit")
	}

	openPos, _ := broker.GetOpenPositions(ctx)
	if len(openPos) != 0 {
		t.Fatalf("expected 0 open positions after live TP hit, got %d", len(openPos))
	}
}

type stubFunding struct {
	rate float64
}

func (f stubFunding) FetchFundingRate(_ context.Context, _ string) (float64, error) {
	return f.rate, nil
}

func TestEngine_ExpiresAtAfter12CandlesOrStructureBreak(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	base := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	exp12 := base.Add(12 * time.Hour)
	sigBytes, _ := json.Marshal(reasonPayload{SignalTime: base})

	// Case 1: Untriggered setup (entry=95 never reached while price chops at 100..102) expires on 12th bar.
	p1, err := store.InsertPrediction(ctx, models.Prediction{
		SymbolID:   1,
		Timeframe:  "1h",
		StrategyID: "breakout_retest",
		Regime:     string(strategy.RegimeTrendingUp),
		Direction:  "LONG",
		EntryPrice: 95.0,
		StopLoss:   90.0,
		TakeProfit: 105.0,
		ExpectedRR: 2.0,
		Confidence: 78.0,
		ReasonJSON: string(sigBytes),
		Status:     "PENDING",
		ExpiresAt:  &exp12,
	})
	if err != nil {
		t.Fatalf("InsertPrediction p1: %v", err)
	}

	candles := make([]models.Candle, 14)
	candles[0] = models.Candle{Timeframe: "1h", OpenTime: base, Open: 100, High: 101, Low: 99, Close: 100}
	for i := 1; i <= 13; i++ {
		candles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      100,
			High:      102,
			Low:       98,
			Close:     101,
		}
	}
	store.candles["1:1h"] = candles

	broker := NewPaperBroker(store, 10000.0)
	eng := NewEngine(store, &memFeed{store: store}, broker, risk.NewManager(risk.DefaultConfig()))
	eng.nowFn = func() time.Time { return base.Add(13 * time.Hour) }

	if err := eng.gradePendingPredictions(ctx, base.Add(13*time.Hour)); err != nil {
		t.Fatalf("gradePendingPredictions 12-bar expiry: %v", err)
	}
	preds, _ := store.ListPredictions(ctx, 1, "1h", "breakout_retest", "", 5)
	if len(preds) == 0 || preds[0].ID != p1.ID || preds[0].Status != "EXPIRED" {
		t.Fatalf("expected p1 auto-expired after 12 untriggered candles, got %+v", preds)
	}

	// Case 2: Untriggered setup expires immediately when market structure breaks bearish against LONG.
	base2 := base.Add(48 * time.Hour)
	exp2 := base2.Add(12 * time.Hour)
	sig2Bytes, _ := json.Marshal(reasonPayload{SignalTime: base2.Add(10 * time.Hour)})
	p2, _ := store.InsertPrediction(ctx, models.Prediction{
		SymbolID:   1,
		Timeframe:  "1h",
		StrategyID: "trend_ob_fvg",
		Regime:     string(strategy.RegimeTrendingUp),
		Direction:  "LONG",
		EntryPrice: 104.0,
		StopLoss:   98.0,
		TakeProfit: 116.0,
		ExpectedRR: 2.0,
		Confidence: 82.0,
		ReasonJSON: string(sig2Bytes),
		Status:     "PENDING",
		ExpiresAt:  &exp2,
	})

	// Build left=3/right=3 swing low at 105 (index 6) followed by bearish break close below 105 (at index 13).
	var structCandles []models.Candle
	for i := 0; i < 16; i++ {
		o, h, l, c := 110.0, 112.0, 108.0, 111.0
		if i == 6 {
			l = 105.0
			o, h, c = 107, 108, 107
		}
		if i == 10 {
			o, h, l, c = 112, 115, 110, 111 // confirmed swing high / HL setup
		}
		if i == 13 {
			o, h, l, c = 107, 107.5, 102, 103 // closes below 105 (structure break), entry 104 touched only on break or after! Wait keep entry=114 above range so untriggered!
		}
		structCandles = append(structCandles, models.Candle{
			Timeframe: "1h",
			OpenTime:  base2.Add(time.Duration(i) * time.Hour),
			Open:      o, High: h, Low: l, Close: c,
		})
	}
	p2EntryHigh := 120.0
	for i := range store.predictions {
		if store.predictions[i].ID == p2.ID {
			store.predictions[i].EntryPrice = p2EntryHigh
		}
	}
	store.candles["1:1h"] = structCandles

	if err := eng.gradePendingPredictions(ctx, base2.Add(16*time.Hour)); err != nil {
		t.Fatalf("gradePendingPredictions structure break: %v", err)
	}
	preds2, _ := store.ListPredictions(ctx, 1, "1h", "trend_ob_fvg", "", 5)
	if len(preds2) == 0 || preds2[0].ID != p2.ID || preds2[0].Status != "EXPIRED" {
		t.Fatalf("expected p2 auto-expired on opposite structure break, got %+v", preds2)
	}
}

type stubDataService struct {
	calls int
	snap  *data.DataSnapshot
}

func (s *stubDataService) GetSnapshot(_ context.Context, _, _ string) (*data.DataSnapshot, error) {
	s.calls++
	return s.snap, nil
}

func TestEngine_RunTickUsesDataServiceSnapshot(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 40)
	for i := range candles {
		candles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  base.Add(time.Duration(i) * time.Hour),
			Open:      100, High: 102, Low: 99, Close: 101, Volume: 1000,
		}
	}
	store.candles["1:1h"] = candles
	store.metas["1:1h"] = models.DatasetMeta{LastOpenTime: &candles[len(candles)-1].OpenTime}
	store.metas["1:1d"] = models.DatasetMeta{LastOpenTime: &candles[len(candles)-1].OpenTime}

	imb := 0.25
	spread := 5.0
	fund := 0.0001
	oi := 500000.0
	ds := &stubDataService{
		snap: &data.DataSnapshot{
			Symbol:             sol,
			Timeframe:          "1h",
			Candles:            candles,
			OrderBookImbalance: &imb,
			SpreadBps:          &spread,
			FundingRate:        &fund,
			OpenInterest:       &oi,
		},
	}

	eng := NewEngine(store, &memFeed{store: store}, NewPaperBroker(store, 10000), risk.NewManager(risk.DefaultConfig()))
	eng.SetDataService(ds)
	eng.nowFn = func() time.Time { return candles[len(candles)-1].OpenTime.Add(2 * time.Hour) }
	eng.watchedSymbols = []string{"SOLUSDT"}
	eng.watchedTimeframes = []string{"1h"}
	if err := eng.RunTick(ctx); err != nil {
		t.Fatalf("RunTick: %v", err)
	}

	if ds.calls == 0 {
		t.Fatalf("expected Engine.RunTick to call DataService.GetSnapshot")
	}
	if st, err := eng.Status(ctx); err != nil || st.ActiveRegimes["SOLUSDT:1h"] == "" {
		t.Fatalf("expected active regime computed from DataSnapshot, got %+v err=%v", st.ActiveRegimes, err)
	}
}

func TestEngine_MetaSelectorGatesExecution(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", DisplayName: "سولانا", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 0, 45)
	for i := 0; i < 30; i++ {
		p := 100.0
		if i%2 == 0 {
			p = 100.1
		}
		candles = append(candles, models.Candle{
			Timeframe: "1h", OpenTime: base.Add(time.Duration(i) * time.Hour),
			Open: 100.0, High: 100.4, Low: 99.6, Close: p, Volume: 1000,
		})
	}
	for i := 0; i < 15; i++ {
		c := 101.0 + float64(i)*2.0
		candles = append(candles, models.Candle{
			Timeframe: "1h", OpenTime: base.Add(time.Duration(30+i) * time.Hour),
			Open: c - 0.8, High: c + 1.0, Low: c - 1.0, Close: c, Volume: 3000,
		})
	}
	store.candles["1:1h"] = candles
	store.metas["1:1h"] = models.DatasetMeta{LastOpenTime: &candles[len(candles)-1].OpenTime}

	// Donchian breakout passes Statistical Validation + matches TRENDING_UP + rolling Expectancy >= 0.15R.
	store.valRuns = []db.ValidationRun{{
		ID: 1, SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout",
		OOSSharpe: 2.0, OOSProfitFactor: 1.8, MonteCarloP95Drawdown: 8.5, Approved: true,
	}}
	store.stats[statMapKey(1, "1h", "donchian_breakout", string(strategy.RegimeTrendingUp))] = models.StrategyStat{
		SymbolID: 1, Timeframe: "1h", StrategyID: "donchian_breakout", Regime: string(strategy.RegimeTrendingUp),
		SampleSize: 15, ExpectancyR: 0.45, IsEnabled: true,
	}

	eng := NewEngine(store, &memFeed{store: store}, NewPaperBroker(store, 10000), risk.NewManager(risk.DefaultConfig()))
	eng.nowFn = func() time.Time { return candles[len(candles)-1].OpenTime.Add(2 * time.Hour) }
	eng.watchedSymbols = []string{"SOLUSDT"}
	eng.watchedTimeframes = []string{"1h"}
	if err := eng.RunTick(ctx); err != nil {
		t.Fatalf("RunTick: %v", err)
	}

	openPos, err := eng.broker.GetOpenPositions(ctx)
	if err != nil {
		t.Fatalf("GetOpenPositions: %v", err)
	}
	if len(openPos) != 1 || openPos[0].StrategyID != "donchian_breakout" || openPos[0].Side != "LONG" {
		t.Fatalf("expected 1 open LONG position via trusted meta donchian_breakout, got %+v", openPos)
	}
}
