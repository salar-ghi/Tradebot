package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"tradebot/internal/backtest"
	"tradebot/internal/models"
)

// DeterministicClientOrderID returns a stable, collision-resistant order ID derived from PredictionID.
func DeterministicClientOrderID(predictionID int64) string {
	sum := sha256.Sum256([]byte("tradebot:pred:" + strconv.FormatInt(predictionID, 10)))
	return "tb-" + hex.EncodeToString(sum[:12])
}

type OrderRequest struct {
	PredictionID *int64
	Symbol       models.Symbol
	Side         string // "LONG" | "SHORT"
	Quantity     float64
	EntryPrice   float64
	StopLoss     float64
	TakeProfit   float64
	OpenedAt     time.Time
}

type Position struct {
	TradeID       int64         `json:"tradeId"`
	PredictionID  *int64        `json:"predictionId,omitempty"`
	ClientOrderID string        `json:"clientOrderId,omitempty"`
	Symbol        models.Symbol `json:"symbol"`
	Side          string        `json:"side"`
	Quantity      float64       `json:"quantity"`
	EntryPrice    float64       `json:"entryPrice"`
	StopLoss      float64       `json:"stopLoss"`
	TakeProfit    float64       `json:"takeProfit"`
	Fees          float64       `json:"fees"`
	Slippage      float64       `json:"slippage"`
	OpenedAt      time.Time     `json:"openedAt"`
	CurrentPrice  float64       `json:"currentPrice,omitempty"`
	UnrealizedPnL float64       `json:"unrealizedPnl"`
	StrategyID    string        `json:"strategyId,omitempty"`
	Timeframe     string        `json:"timeframe,omitempty"`
	Regime        string        `json:"regime,omitempty"`
}

type Balance struct {
	InitialEquity  float64 `json:"initialEquity"`
	CashEquity     float64 `json:"cashEquity"`
	UnrealizedPnL  float64 `json:"unrealizedPnl"`
	Equity         float64 `json:"equity"`
	DailyClosedPnL float64 `json:"dailyClosedPnl"`
}

type Broker interface {
	PlaceOrder(ctx context.Context, req OrderRequest) (Position, error)
	ClosePosition(ctx context.Context, tradeID int64, exitPrice float64, closedAt time.Time, reason string) (models.Trade, error)
	GetOpenPositions(ctx context.Context) ([]Position, error)
	GetBalance(ctx context.Context) (Balance, error)
	Reconcile(ctx context.Context) ([]Position, error)
}

type TradeStore interface {
	OpenPaperTrade(ctx context.Context, t models.Trade) (int64, error)
	ClosePaperTrade(ctx context.Context, id int64, exitPrice, fees, slippage, pnl, pnlR float64, closedAt time.Time) error
	ListOpenPaperTrades(ctx context.Context) ([]models.OpenPaperTrade, error)
	GetPaperPnLSummary(ctx context.Context, dayStartUTC time.Time) (totalClosedPnL, dailyClosedPnL float64, err error)
}

type PaperBroker struct {
	store               TradeStore
	initialEquity       float64
	mu                  sync.RWMutex
	markPrices          map[string]float64
	knownClientOrderIDs map[string]int64
}

func NewPaperBroker(store TradeStore, initialEquity float64) *PaperBroker {
	if initialEquity <= 0 {
		initialEquity = 10000.0
	}
	return &PaperBroker{
		store:               store,
		initialEquity:       initialEquity,
		markPrices:          make(map[string]float64),
		knownClientOrderIDs: make(map[string]int64),
	}
}

func (b *PaperBroker) SetMarkPrice(exchangePair string, price float64) {
	if price <= 0 {
		return
	}
	b.mu.Lock()
	b.markPrices[strings.ToUpper(exchangePair)] = price
	b.mu.Unlock()
}

func (b *PaperBroker) MarkPrice(exchangePair string) (float64, bool) {
	b.mu.RLock()
	p, ok := b.markPrices[strings.ToUpper(exchangePair)]
	b.mu.RUnlock()
	return p, ok
}

func (b *PaperBroker) PlaceOrder(ctx context.Context, req OrderRequest) (Position, error) {
	side := strings.ToUpper(strings.TrimSpace(req.Side))
	if side != "LONG" && side != "SHORT" {
		return Position{}, fmt.Errorf("invalid order side %q", req.Side)
	}
	if req.Quantity <= 0 || req.EntryPrice <= 0 {
		return Position{}, fmt.Errorf("quantity and entry price must be positive")
	}

	clientOrderID := ""
	if req.PredictionID != nil && *req.PredictionID > 0 {
		clientOrderID = DeterministicClientOrderID(*req.PredictionID)
		// Idempotent guard: never double-open an existing order with the same PredictionID/ClientOrderID.
		existingPositions, err := b.GetOpenPositions(ctx)
		if err != nil {
			return Position{}, err
		}
		for _, p := range existingPositions {
			if (p.ClientOrderID != "" && p.ClientOrderID == clientOrderID) ||
				(p.PredictionID != nil && *p.PredictionID == *req.PredictionID) {
				b.mu.Lock()
				b.knownClientOrderIDs[clientOrderID] = p.TradeID
				b.mu.Unlock()
				return p, nil
			}
		}
	}

	cost := backtest.DefaultCostModel(req.Symbol.AssetClass)
	adverseRate := ((cost.SpreadBps / 2.0) + cost.SlippageBps) / 10000.0
	feeRate := cost.FeeBps / 10000.0

	actualEntry := req.EntryPrice * (1.0 + adverseRate)
	if side == "SHORT" {
		actualEntry = req.EntryPrice * (1.0 - adverseRate)
	}
	entrySlip := req.Quantity * math.Abs(actualEntry-req.EntryPrice)
	entryFee := req.Quantity * actualEntry * feeRate
	openedAt := req.OpenedAt.UTC()
	if openedAt.IsZero() {
		openedAt = time.Now().UTC()
	}

	id, err := b.store.OpenPaperTrade(ctx, models.Trade{
		PredictionID:  req.PredictionID,
		ClientOrderID: clientOrderID,
		Mode:          "PAPER",
		SymbolID:      req.Symbol.ID,
		Side:          side,
		Quantity:      req.Quantity,
		EntryPrice:    actualEntry,
		Fees:          entryFee,
		Slippage:      entrySlip,
		OpenedAt:      openedAt,
	})
	if err != nil {
		return Position{}, err
	}

	if clientOrderID != "" {
		b.mu.Lock()
		b.knownClientOrderIDs[clientOrderID] = id
		b.mu.Unlock()
	}
	b.SetMarkPrice(req.Symbol.ExchangePair, actualEntry)

	return Position{
		TradeID:       id,
		PredictionID:  req.PredictionID,
		ClientOrderID: clientOrderID,
		Symbol:        req.Symbol,
		Side:          side,
		Quantity:      req.Quantity,
		EntryPrice:    actualEntry,
		StopLoss:      req.StopLoss,
		TakeProfit:    req.TakeProfit,
		Fees:          entryFee,
		Slippage:      entrySlip,
		OpenedAt:      openedAt,
		CurrentPrice:  actualEntry,
	}, nil
}

func (b *PaperBroker) ClosePosition(ctx context.Context, tradeID int64, exitPrice float64, closedAt time.Time, _ string) (models.Trade, error) {
	openTrades, err := b.store.ListOpenPaperTrades(ctx)
	if err != nil {
		return models.Trade{}, err
	}
	var target *models.OpenPaperTrade
	for i := range openTrades {
		if openTrades[i].ID == tradeID {
			target = &openTrades[i]
			break
		}
	}
	if target == nil {
		return models.Trade{}, fmt.Errorf("open paper trade %d not found", tradeID)
	}
	if exitPrice <= 0 {
		if mp, ok := b.MarkPrice(target.Symbol.ExchangePair); ok {
			exitPrice = mp
		} else {
			exitPrice = target.EntryPrice
		}
	}

	cost := backtest.DefaultCostModel(target.Symbol.AssetClass)
	adverseRate := ((cost.SpreadBps / 2.0) + cost.SlippageBps) / 10000.0
	feeRate := cost.FeeBps / 10000.0

	actualExit := exitPrice * (1.0 - adverseRate)
	grossPnL := target.Quantity * (actualExit - target.EntryPrice)
	if target.Side == "SHORT" {
		actualExit = exitPrice * (1.0 + adverseRate)
		grossPnL = target.Quantity * (target.EntryPrice - actualExit)
	}

	exitFee := target.Quantity * actualExit * feeRate
	exitSlip := target.Quantity * math.Abs(actualExit-exitPrice)
	totalFees := target.Fees + exitFee
	totalSlip := target.Slippage + exitSlip
	// Entry fee wasn't deducted yet; deduct totalFees so net PnL matches backtester accounting.
	netPnL := grossPnL - totalFees

	riskDollars := 0.0
	if target.StopLoss > 0 {
		riskDollars = target.Quantity * math.Abs(target.EntryPrice-target.StopLoss)
	}
	pnlR := 0.0
	if riskDollars > 0 {
		pnlR = netPnL / riskDollars
	}

	if closedAt.IsZero() {
		closedAt = time.Now().UTC()
	}

	if err := b.store.ClosePaperTrade(ctx, tradeID, actualExit, totalFees, totalSlip, netPnL, pnlR, closedAt); err != nil {
		return models.Trade{}, err
	}

	return models.Trade{
		ID:           tradeID,
		PredictionID: target.PredictionID,
		Mode:         "PAPER",
		SymbolID:     target.Symbol.ID,
		Side:         target.Side,
		Quantity:     target.Quantity,
		EntryPrice:   target.EntryPrice,
		ExitPrice:    actualExit,
		Fees:         totalFees,
		Slippage:     totalSlip,
		PnL:          netPnL,
		PnLR:         pnlR,
		OpenedAt:     target.OpenedAt,
		ClosedAt:     closedAt.UTC(),
		Regime:       target.Regime,
	}, nil
}

func (b *PaperBroker) GetOpenPositions(ctx context.Context) ([]Position, error) {
	rows, err := b.store.ListOpenPaperTrades(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Position, 0, len(rows))
	for _, r := range rows {
		cur := r.EntryPrice
		if mp, ok := b.MarkPrice(r.Symbol.ExchangePair); ok {
			cur = mp
		}
		unrealized := r.Quantity * (cur - r.EntryPrice)
		if r.Side == "SHORT" {
			unrealized = r.Quantity * (r.EntryPrice - cur)
		}
		out = append(out, Position{
			TradeID:       r.ID,
			PredictionID:  r.PredictionID,
			ClientOrderID: r.ClientOrderID,
			Symbol:        r.Symbol,
			Side:          r.Side,
			Quantity:      r.Quantity,
			EntryPrice:    r.EntryPrice,
			StopLoss:      r.StopLoss,
			TakeProfit:    r.TakeProfit,
			Fees:          r.Fees,
			Slippage:      r.Slippage,
			OpenedAt:      r.OpenedAt,
			CurrentPrice:  cur,
			UnrealizedPnL: unrealized,
			StrategyID:    r.StrategyID,
			Timeframe:     r.Timeframe,
			Regime:        r.Regime,
		})
	}
	return out, nil
}

func (b *PaperBroker) GetBalance(ctx context.Context) (Balance, error) {
	dayStart := time.Now().UTC().Truncate(24 * time.Hour)
	totalClosed, dailyClosed, err := b.store.GetPaperPnLSummary(ctx, dayStart)
	if err != nil {
		return Balance{}, err
	}
	openPos, err := b.GetOpenPositions(ctx)
	if err != nil {
		return Balance{}, err
	}
	unrealized := 0.0
	for _, p := range openPos {
		unrealized += p.UnrealizedPnL
	}
	cash := b.initialEquity + totalClosed
	return Balance{
		InitialEquity:  b.initialEquity,
		CashEquity:     cash,
		UnrealizedPnL:  unrealized,
		Equity:         cash + unrealized,
		DailyClosedPnL: dailyClosed,
	}, nil
}

// Reconcile reloads all open paper positions from SQL Server after a restart/crash,
// seeds missing mark prices, and restores the ClientOrderID idempotency index.
func (b *PaperBroker) Reconcile(ctx context.Context) ([]Position, error) {
	positions, err := b.GetOpenPositions(ctx)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.knownClientOrderIDs = make(map[string]int64, len(positions))
	for _, p := range positions {
		pair := strings.ToUpper(p.Symbol.ExchangePair)
		if _, exists := b.markPrices[pair]; !exists && p.EntryPrice > 0 {
			b.markPrices[pair] = p.EntryPrice
		}
		if p.ClientOrderID != "" {
			b.knownClientOrderIDs[p.ClientOrderID] = p.TradeID
		} else if p.PredictionID != nil && *p.PredictionID > 0 {
			b.knownClientOrderIDs[DeterministicClientOrderID(*p.PredictionID)] = p.TradeID
		}
	}
	return positions, nil
}
