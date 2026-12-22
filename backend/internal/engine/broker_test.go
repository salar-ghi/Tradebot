package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"tradebot/internal/models"
	"tradebot/internal/notify"
	"tradebot/internal/risk"
)

type spyNotifier struct {
	mu          sync.Mutex
	opened      []notify.TradeOpenedAlert
	closed      []notify.TradeClosedAlert
	quarantined []notify.QuarantineAlert
	killSwitch  []notify.KillSwitchAlert
	digests     []notify.DailyDigest
}

func (s *spyNotifier) NotifyTradeOpened(_ context.Context, a notify.TradeOpenedAlert) error {
	s.mu.Lock()
	s.opened = append(s.opened, a)
	s.mu.Unlock()
	return nil
}
func (s *spyNotifier) NotifyTradeClosed(_ context.Context, a notify.TradeClosedAlert) error {
	s.mu.Lock()
	s.closed = append(s.closed, a)
	s.mu.Unlock()
	return nil
}
func (s *spyNotifier) NotifyStrategyQuarantined(_ context.Context, a notify.QuarantineAlert) error {
	s.mu.Lock()
	s.quarantined = append(s.quarantined, a)
	s.mu.Unlock()
	return nil
}
func (s *spyNotifier) NotifyKillSwitch(_ context.Context, a notify.KillSwitchAlert) error {
	s.mu.Lock()
	s.killSwitch = append(s.killSwitch, a)
	s.mu.Unlock()
	return nil
}
func (s *spyNotifier) NotifyDailyDigest(_ context.Context, d notify.DailyDigest) error {
	s.mu.Lock()
	s.digests = append(s.digests, d)
	s.mu.Unlock()
	return nil
}

func TestPaperBroker_IdempotentClientOrderIDAndReconcile(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	sol := models.Symbol{ID: 1, QueryName: "solana", ExchangePair: "SOLUSDT", AssetClass: models.AssetCrypto}
	store.symbols["SOLUSDT"] = sol

	predID := int64(42)
	cid1 := DeterministicClientOrderID(predID)
	cid2 := DeterministicClientOrderID(predID)
	if cid1 == "" || cid1 != cid2 {
		t.Fatalf("expected deterministic non-empty ClientOrderID, got %q vs %q", cid1, cid2)
	}

	b1 := NewPaperBroker(store, 10000.0)
	req := OrderRequest{
		PredictionID: &predID,
		Symbol:       sol,
		Side:         "LONG",
		Quantity:     1.0,
		EntryPrice:   100.0,
		StopLoss:     95.0,
		TakeProfit:   115.0,
		OpenedAt:     time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC),
	}
	p1, err := b1.PlaceOrder(ctx, req)
	if err != nil {
		t.Fatalf("PlaceOrder #1: %v", err)
	}
	p2, err := b1.PlaceOrder(ctx, req)
	if err != nil {
		t.Fatalf("PlaceOrder retry #2: %v", err)
	}
	if p1.TradeID != p2.TradeID || p1.ClientOrderID != cid1 || len(store.openTrades) != 1 {
		t.Fatalf("expected idempotent single trade open, got p1=%+v p2=%+v open=%d", p1, p2, len(store.openTrades))
	}

	// Simulate restart with a brand-new PaperBroker and Engine calling Start() -> Reconcile().
	b2 := NewPaperBroker(store, 10000.0)
	spy := &spyNotifier{}
	eng := NewEngine(store, &memFeed{store: store}, b2, risk.NewManager(risk.DefaultConfig()))
	eng.SetNotifier(spy)
	if _, err := eng.Start(StartOptions{Symbols: []string{"SOLUSDT"}, Timeframes: []string{"1h"}, PollIntervalSec: 3600}); err != nil {
		t.Fatalf("Engine.Start: %v", err)
	}
	defer eng.Stop()

	if mp, ok := b2.MarkPrice("SOLUSDT"); !ok || mp <= 0 {
		t.Fatalf("expected Reconcile to seed mark price for resumed SOLUSDT position")
	}
	if p3, err := b2.PlaceOrder(ctx, req); err != nil || p3.TradeID != p1.TradeID {
		t.Fatalf("expected post-restart retry to return resumed trade %d, got %+v err=%v", p1.TradeID, p3, err)
	}

	// Trigger daily digest explicitly on UTC day rollover.
	eng.lastDigestDate = "2026-12-21"
	if err := eng.maybeSendDailyDigest(ctx, time.Date(2026, 12, 22, 0, 1, 0, 0, time.UTC)); err != nil {
		t.Fatalf("maybeSendDailyDigest: %v", err)
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.digests) != 1 || spy.digests[0].Date != "2026-12-21" || spy.digests[0].OpenPositions != 1 {
		t.Fatalf("expected 1 daily digest for 2026-12-21 with 1 open pos, got %+v", spy.digests)
	}
}
