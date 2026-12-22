package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestTelegramNotifier_GracefullyDisabledWhenUnset(t *testing.T) {
	n := NewTelegramNotifier(TelegramConfig{})
	if n.Enabled() {
		t.Fatalf("expected notifier disabled when token/chatID are empty")
	}
	ctx := context.Background()
	if err := n.NotifyTradeOpened(ctx, TradeOpenedAlert{Symbol: "SOLUSDT"}); err != nil {
		t.Fatalf("disabled NotifyTradeOpened returned error: %v", err)
	}
	if err := n.NotifyTradeClosed(ctx, TradeClosedAlert{Symbol: "SOLUSDT"}); err != nil {
		t.Fatalf("disabled NotifyTradeClosed returned error: %v", err)
	}
	if err := n.NotifyStrategyQuarantined(ctx, QuarantineAlert{StrategyID: "ema_cross"}); err != nil {
		t.Fatalf("disabled NotifyStrategyQuarantined returned error: %v", err)
	}
	if err := n.NotifyKillSwitch(ctx, KillSwitchAlert{ClosedPositions: 1}); err != nil {
		t.Fatalf("disabled NotifyKillSwitch returned error: %v", err)
	}
	if err := n.NotifyDailyDigest(ctx, DailyDigest{Date: "2026-12-22"}); err != nil {
		t.Fatalf("disabled NotifyDailyDigest returned error: %v", err)
	}
}

func TestTelegramNotifier_SendsAllPersianAlerts(t *testing.T) {
	var (
		mu       sync.Mutex
		messages []string
	)
	hc := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/botTEST_TOKEN/sendMessage" {
				t.Errorf("unexpected path: %s", r.URL.Path)
			}
			var payload struct {
				ChatID string `json:"chat_id"`
				Text   string `json:"text"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode payload: %v", err)
			}
			if payload.ChatID != "123456" {
				t.Errorf("unexpected chat_id: %s", payload.ChatID)
			}
			mu.Lock()
			messages = append(messages, payload.Text)
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	n := NewTelegramNotifier(TelegramConfig{
		BotToken:   "TEST_TOKEN",
		ChatID:     "123456",
		BaseURL:    "https://telegram.local",
		HTTPClient: hc,
	})
	if !n.Enabled() {
		t.Fatalf("expected notifier enabled")
	}

	ctx := context.Background()
	if err := n.NotifyTradeOpened(ctx, TradeOpenedAlert{
		Symbol: "SOLUSDT", Timeframe: "1h", StrategyID: "donchian_breakout", Side: "LONG",
		Entry: 150, StopLoss: 145, TakeProfit: 162.5, ExpectedRR: 2.5, ReasonFA: "اجماع صعودی",
	}); err != nil {
		t.Fatalf("NotifyTradeOpened: %v", err)
	}
	if err := n.NotifyTradeClosed(ctx, TradeClosedAlert{
		Symbol: "SOLUSDT", Timeframe: "1h", StrategyID: "donchian_breakout", Side: "LONG", Status: "WIN", PnLR: 2.4, PnL: 180,
	}); err != nil {
		t.Fatalf("NotifyTradeClosed: %v", err)
	}
	if err := n.NotifyStrategyQuarantined(ctx, QuarantineAlert{
		Symbol: "SOLUSDT", Timeframe: "1h", StrategyID: "ema_cross", Regime: "TRENDING_UP", Reason: "DD exceeded",
	}); err != nil {
		t.Fatalf("NotifyStrategyQuarantined: %v", err)
	}
	if err := n.NotifyKillSwitch(ctx, KillSwitchAlert{ClosedPositions: 2, Equity: 9850}); err != nil {
		t.Fatalf("NotifyKillSwitch: %v", err)
	}
	if err := n.NotifyDailyDigest(ctx, DailyDigest{
		Date: "2026-12-22", Equity: 10120, DailyPnL: 120, DailyPnLPct: 1.2, ClosedTrades: 3, Wins: 2, Losses: 1, OpenPositions: 1,
	}); err != nil {
		t.Fatalf("NotifyDailyDigest: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(messages) != 5 {
		t.Fatalf("expected 5 Telegram messages, got %d", len(messages))
	}
	if !strings.Contains(messages[0], "معامله جدید") || !strings.Contains(messages[1], "+2.40R") ||
		!strings.Contains(messages[2], "قرنطینه") || !strings.Contains(messages[3], "Kill Switch") ||
		!strings.Contains(messages[4], "گزارش روزانه") {
		t.Fatalf("unexpected alert bodies: %#v", messages)
	}
}
