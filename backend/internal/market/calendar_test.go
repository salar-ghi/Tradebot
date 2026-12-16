package market

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCalendarClient_FilterSourcesAndCache(t *testing.T) {
	dir := t.TempDir()
	calFile := filepath.Join(dir, "events.json")
	filePayload := `[
		{"title":"FOMC Rate Decision","currency":"USD","impact":"HIGH","eventTime":"2026-12-16T19:00:00Z"},
		{"title":"Minor Retail Tick","currency":"AUD","impact":"LOW","eventTime":"2026-12-16T10:00:00Z"}
	]`
	if err := os.WriteFile(calFile, []byte(filePayload), 0o644); err != nil {
		t.Fatalf("write temp calendar file: %v", err)
	}

	var feedHits atomic.Int32
	hc := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			feedHits.Add(1)
			payload := `[
				{"title":"US CPI m/m","currency":"USD","impact":"HIGH","eventTime":"2026-12-16T13:30:00Z"},
				{"title":"ECB Press Conference","currency":"EUR","impact":"HIGH","eventTime":"2026-12-17T13:45:00Z"}
			]`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(payload)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	cc := NewCalendarClient(CalendarConfig{
		FilePath:   calFile,
		FeedURL:    "https://calendar.mock.local/events.json",
		CacheTTL:   15 * time.Minute,
		HTTPClient: hc,
	})

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	events1, err := cc.GetMacroEvents(context.Background(), now)
	if err != nil {
		t.Fatalf("GetMacroEvents: %v", err)
	}
	if len(events1) != 3 {
		t.Fatalf("expected 3 high-impact USD/EUR/FOMC/CPI events (excluding LOW AUD), got %d (%+v)", len(events1), events1)
	}
	if !events1[0].EventTime.Before(events1[1].EventTime) {
		t.Fatalf("expected events sorted ascending by EventTime")
	}

	events2, err := cc.GetMacroEvents(context.Background(), now.Add(5*time.Minute))
	if err != nil || len(events2) != 3 || feedHits.Load() != 1 {
		t.Fatalf("expected 15m cache hit without refetching feed, got len=%d hits=%d err=%v", len(events2), feedHits.Load(), err)
	}
}
