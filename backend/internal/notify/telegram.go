package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const DefaultTelegramBaseURL = "https://api.telegram.org"

type TradeOpenedAlert struct {
	Symbol     string
	Timeframe  string
	StrategyID string
	Side       string
	Entry      float64
	StopLoss   float64
	TakeProfit float64
	ExpectedRR float64
	ReasonFA   string
}

type TradeClosedAlert struct {
	Symbol     string
	Timeframe  string
	StrategyID string
	Side       string
	Status     string
	PnLR       float64
	PnL        float64
}

type QuarantineAlert struct {
	Symbol     string
	Timeframe  string
	StrategyID string
	Regime     string
	Reason     string
}

type KillSwitchAlert struct {
	ClosedPositions int
	Equity          float64
}

type DailyDigest struct {
	Date          string
	Equity        float64
	DailyPnL      float64
	DailyPnLPct   float64
	ClosedTrades  int
	Wins          int
	Losses        int
	OpenPositions int
}

type TelegramConfig struct {
	BotToken   string
	ChatID     string
	BaseURL    string
	HTTPClient *http.Client
}

// TelegramNotifier sends concise Persian alerts to a Telegram chat via the Bot API.
// When TELEGRAM_BOT_TOKEN or TELEGRAM_CHAT_ID is unset, all notifications degrade to safe no-ops.
type TelegramNotifier struct {
	botToken   string
	chatID     string
	baseURL    string
	httpClient *http.Client
}

func NewTelegramNotifier(cfg TelegramConfig) *TelegramNotifier {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultTelegramBaseURL
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 8 * time.Second}
	}
	return &TelegramNotifier{
		botToken:   strings.TrimSpace(cfg.BotToken),
		chatID:     strings.TrimSpace(cfg.ChatID),
		baseURL:    base,
		httpClient: hc,
	}
}

func NewTelegramNotifierFromEnv() *TelegramNotifier {
	return NewTelegramNotifier(TelegramConfig{
		BotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		ChatID:   os.Getenv("TELEGRAM_CHAT_ID"),
	})
}

func (n *TelegramNotifier) Enabled() bool {
	return n != nil && n.botToken != "" && n.chatID != ""
}

func (n *TelegramNotifier) SendMessage(ctx context.Context, text string) error {
	if !n.Enabled() {
		return nil
	}
	payload := struct {
		ChatID string `json:"chat_id"`
		Text   string `json:"text"`
	}{
		ChatID: n.chatID,
		Text:   text,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", n.baseURL, n.botToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram sendMessage status %d", resp.StatusCode)
	}
	return nil
}

func (n *TelegramNotifier) NotifyTradeOpened(ctx context.Context, a TradeOpenedAlert) error {
	if !n.Enabled() {
		return nil
	}
	sideFA := "خرید (LONG)"
	if strings.EqualFold(a.Side, "SHORT") {
		sideFA = "فروش (SHORT)"
	}
	reason := strings.TrimSpace(a.ReasonFA)
	if reason == "" {
		reason = "تایید متا-استراتژی"
	}
	msg := fmt.Sprintf(
		"معامله جدید باز شد\nنماد: %s (%s)\nجهت: %s\nاستراتژی: %s\nورود: %.4f | SL: %.4f | TP: %.4f (R:R 1:%.2f)\nدلیل: %s",
		a.Symbol, a.Timeframe, sideFA, a.StrategyID, a.Entry, a.StopLoss, a.TakeProfit, a.ExpectedRR, reason,
	)
	return n.SendMessage(ctx, msg)
}

func (n *TelegramNotifier) NotifyTradeClosed(ctx context.Context, a TradeClosedAlert) error {
	if !n.Enabled() {
		return nil
	}
	msg := fmt.Sprintf(
		"معامله بسته شد\nنماد: %s (%s)\nاستراتژی: %s | جهت: %s\nوضعیت: %s\nنتیجه: %+.2fR ($%+.2f)",
		a.Symbol, a.Timeframe, a.StrategyID, a.Side, a.Status, a.PnLR, a.PnL,
	)
	return n.SendMessage(ctx, msg)
}

func (n *TelegramNotifier) NotifyStrategyQuarantined(ctx context.Context, a QuarantineAlert) error {
	if !n.Enabled() {
		return nil
	}
	pair := a.Symbol
	if pair == "" {
		pair = "ALL"
	}
	msg := fmt.Sprintf(
		"قرنطینه خودکار استراتژی\nنماد: %s (%s)\nاستراتژی: %s | رژیم: %s\nدلیل: %s",
		pair, a.Timeframe, a.StrategyID, a.Regime, a.Reason,
	)
	return n.SendMessage(ctx, msg)
}

func (n *TelegramNotifier) NotifyKillSwitch(ctx context.Context, a KillSwitchAlert) error {
	if !n.Enabled() {
		return nil
	}
	msg := fmt.Sprintf(
		"توقف اضطراری (Kill Switch) فعال شد\nتعداد پوزیشن‌های بسته‌شده: %d\nموجودی فعلی: $%.2f",
		a.ClosedPositions, a.Equity,
	)
	return n.SendMessage(ctx, msg)
}

func (n *TelegramNotifier) NotifyDailyDigest(ctx context.Context, d DailyDigest) error {
	if !n.Enabled() {
		return nil
	}
	msg := fmt.Sprintf(
		"گزارش روزانه تریدبات (%s UTC)\nموجودی: $%.2f\nسود/زیان روزانه: $%+.2f (%+.2f%%)\nمعاملات بسته‌شده: %d (برد: %d | باخت: %d)\nپوزیشن‌های باز: %d",
		d.Date, d.Equity, d.DailyPnL, d.DailyPnLPct, d.ClosedTrades, d.Wins, d.Losses, d.OpenPositions,
	)
	return n.SendMessage(ctx, msg)
}
