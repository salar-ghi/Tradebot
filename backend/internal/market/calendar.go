package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"tradebot/internal/models"
)

const DefaultCalendarTTL = 15 * time.Minute

type EconomicEvent = models.EconomicEvent

// CalendarConfig configures where high-impact macro release timestamps are sourced from.
type CalendarConfig struct {
	FilePath     string
	FeedURL      string
	CacheTTL     time.Duration
	StaticEvents []EconomicEvent
	HTTPClient   *http.Client
}

func DefaultCalendarConfig() CalendarConfig {
	return CalendarConfig{
		FilePath: strings.TrimSpace(os.Getenv("ECONOMIC_CALENDAR_PATH")),
		FeedURL:  strings.TrimSpace(os.Getenv("ECONOMIC_CALENDAR_URL")),
		CacheTTL: DefaultCalendarTTL,
	}
}

// CalendarClient provides cached high-impact USD/EUR/CPI/NFP/FOMC economic calendar timestamps
// so Forex/Gold macro blackout filters avoid blocking engine loops or repeating I/O.
type CalendarClient struct {
	cfg        CalendarConfig
	httpClient *http.Client

	mu        sync.RWMutex
	events    []EconomicEvent
	fetchedAt time.Time
}

func NewCalendarClient(cfg CalendarConfig) *CalendarClient {
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = DefaultCalendarTTL
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	return &CalendarClient{
		cfg:        cfg,
		httpClient: hc,
	}
}

// SetEvents replaces the cached event list explicitly (useful for tests or manual schedule updates).
func (c *CalendarClient) SetEvents(events []EconomicEvent) {
	filtered := filterRelevantEvents(events)
	c.mu.Lock()
	c.events = filtered
	c.fetchedAt = time.Now().UTC()
	c.mu.Unlock()
}

// GetMacroEvents returns cached high-impact USD/EUR/CPI/NFP/FOMC events.
func (c *CalendarClient) GetMacroEvents(ctx context.Context, now time.Time) ([]EconomicEvent, error) {
	nowUTC := now.UTC()
	if nowUTC.IsZero() {
		nowUTC = time.Now().UTC()
	}

	c.mu.RLock()
	cached := c.events
	fetchedAt := c.fetchedAt
	c.mu.RUnlock()

	if !fetchedAt.IsZero() && nowUTC.Sub(fetchedAt) < c.cfg.CacheTTL {
		return cloneEvents(cached), nil
	}

	events, err := c.loadFromSources(ctx)
	if err != nil {
		if !fetchedAt.IsZero() {
			return cloneEvents(cached), nil
		}
		return nil, err
	}

	c.mu.Lock()
	c.events = events
	c.fetchedAt = nowUTC
	c.mu.Unlock()
	return cloneEvents(events), nil
}

func (c *CalendarClient) loadFromSources(ctx context.Context) ([]EconomicEvent, error) {
	var collected []EconomicEvent
	if len(c.cfg.StaticEvents) > 0 {
		collected = append(collected, c.cfg.StaticEvents...)
	}

	if path := strings.TrimSpace(c.cfg.FilePath); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read calendar file %q: %w", path, err)
		}
		var parsed []EconomicEvent
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("decode calendar file %q: %w", path, err)
		}
		collected = append(collected, parsed...)
	}

	if feedURL := strings.TrimSpace(c.cfg.FeedURL); feedURL != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("calendar feed request: %w", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("calendar feed HTTP %d", resp.StatusCode)
		}
		var parsed []EconomicEvent
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("decode calendar feed: %w", err)
		}
		collected = append(collected, parsed...)
	}

	return filterRelevantEvents(collected), nil
}

func filterRelevantEvents(in []EconomicEvent) []EconomicEvent {
	if len(in) == 0 {
		return []EconomicEvent{}
	}
	out := make([]EconomicEvent, 0, len(in))
	for _, ev := range in {
		if !isHighImpactMacroEvent(ev) {
			continue
		}
		ev.EventTime = ev.EventTime.UTC()
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].EventTime.Before(out[j].EventTime)
	})
	return out
}

func isHighImpactMacroEvent(ev EconomicEvent) bool {
	if !strings.EqualFold(strings.TrimSpace(ev.Impact), "HIGH") {
		return false
	}
	ccy := strings.ToUpper(strings.TrimSpace(ev.Currency))
	if ccy == "USD" || ccy == "EUR" {
		return true
	}
	title := strings.ToUpper(ev.Title)
	for _, kw := range []string{"CPI", "NFP", "FOMC", "NON-FARM", "PAYROLL", "FED", "ECB"} {
		if strings.Contains(title, kw) {
			return true
		}
	}
	return false
}

func cloneEvents(in []EconomicEvent) []EconomicEvent {
	out := make([]EconomicEvent, len(in))
	copy(out, in)
	return out
}
