package db

import (
	"math"
	"testing"
	"time"
)

func TestSessionFromUTCTime(t *testing.T) {
	cases := []struct {
		hour int
		want string
	}{
		{0, "ASIA"},
		{7, "ASIA"},
		{8, "LONDON"},
		{12, "LONDON"},
		{13, "NY"},
		{21, "NY"},
		{22, "ASIA"},
		{23, "ASIA"},
	}
	for _, tc := range cases {
		ts := time.Date(2026, 12, 22, tc.hour, 30, 0, 0, time.UTC)
		if got := SessionFromUTCTime(ts); got != tc.want {
			t.Fatalf("hour %02d -> %q, want %q", tc.hour, got, tc.want)
		}
	}
}

func TestBuildEdgeBreakdown(t *testing.T) {
	fPtr := func(v float64) *float64 { return &v }
	rows := []EdgeBreakdownRow{
		{
			StrategyID:   "donchian_breakout",
			Regime:       "TRENDING_UP",
			Status:       "WIN",
			FeaturesJSON: `{"session":"NY"}`,
			ActualR:      fPtr(2.0),
			HasTrade:     true,
			TradePnLR:    2.2,
			TradePnL:     220,
			CreatedAt:    time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC), // overridden by FeaturesJSON session=NY
		},
		{
			StrategyID:   "donchian_breakout",
			Regime:       "TRENDING_UP",
			Status:       "LOSS",
			FeaturesJSON: `{}`, // falls back to CreatedAt hour 9 => LONDON
			ActualR:      fPtr(-1.0),
			HasTrade:     false,
			CreatedAt:    time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
		},
		{
			StrategyID:   "rsi_mean_reversion",
			Regime:       "RANGING",
			Status:       "LOSS",
			FeaturesJSON: `{"session":"ASIA"}`,
			ActualR:      fPtr(-1.0),
			HasTrade:     true,
			TradePnLR:    -1.0,
			TradePnL:     -100,
			CreatedAt:    time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC),
		},
	}

	res := BuildEdgeBreakdown("SOLUSDT", rows)
	if res.Symbol != "SOLUSDT" || res.TotalSamples != 3 {
		t.Fatalf("unexpected header: %+v", res)
	}
	if res.Overall.Wins != 1 || res.Overall.Losses != 2 {
		t.Fatalf("unexpected overall win/loss: %+v", res.Overall)
	}
	// Total R = 2.2 - 1.0 - 1.0 = +0.2 => ExpectancyR = 0.2 / 3 ~= 0.0667
	if math.Abs(res.Overall.ExpectancyR-0.0667) > 0.001 {
		t.Fatalf("overall ExpectancyR = %.4f, want ~0.0667", res.Overall.ExpectancyR)
	}
	if math.Abs(res.Overall.TotalPnL-120) > 0.01 {
		t.Fatalf("overall TotalPnL = %.2f, want 120.00", res.Overall.TotalPnL)
	}
	if len(res.BySession) != 3 || res.BySession[0].Key != "NY" {
		t.Fatalf("expected NY ranked first in BySession, got %+v", res.BySession)
	}
	if len(res.ByRegime) != 2 || res.ByRegime[0].Key != "TRENDING_UP" || math.Abs(res.ByRegime[0].ExpectancyR-0.6) > 0.001 {
		t.Fatalf("expected TRENDING_UP ExpectancyR=0.6 first, got %+v", res.ByRegime)
	}
	if len(res.ByStrategy) != 2 || res.ByStrategy[0].Key != "donchian_breakout" {
		t.Fatalf("expected donchian_breakout first in ByStrategy, got %+v", res.ByStrategy)
	}
}
