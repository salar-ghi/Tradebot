package market

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"tradebot/internal/models"
)

type fakePersister struct {
	mu      sync.Mutex
	saved   []models.Candle
	sources []string
}

func (f *fakePersister) UpsertSymbol(_ context.Context, sym models.Symbol) (models.Symbol, error) {
	if sym.ID == 0 {
		sym.ID = 1
	}
	return sym, nil
}

func (f *fakePersister) UpsertCandle(_ context.Context, _ int64, _ string, candle models.Candle, source string) error {
	f.mu.Lock()
	f.saved = append(f.saved, candle)
	f.sources = append(f.sources, source)
	f.mu.Unlock()
	return nil
}

func (f *fakePersister) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saved)
}

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn, 8),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr("mem-ws") }

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	c1, c2 := net.Pipe()
	select {
	case l.conns <- c1:
		return c2, nil
	case <-l.closed:
		_ = c1.Close()
		_ = c2.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = c1.Close()
		_ = c2.Close()
		return nil, ctx.Err()
	}
}

func TestStreamHub_BinanceWSReconnectAndClosedPersist(t *testing.T) {
	var connCount atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	listener := newPipeListener()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()

		n := connCount.Add(1)
		if n == 1 {
			// First connection: send open tick then drop connection to force reconnect.
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"s":"SOLUSDT","k":{"t":1700000000000,"o":"100.0","h":"102.0","l":"99.5","c":"101.2","v":"500","x":false}}`))
			time.Sleep(30 * time.Millisecond)
			return
		}
		// Second connection (after backoff): send closed candle.
		_ = c.WriteMessage(websocket.TextMessage, []byte(`{"s":"SOLUSDT","k":{"t":1700000000000,"o":"100.0","h":"103.5","l":"99.5","c":"103.1","v":"900","x":true}}`))
		time.Sleep(150 * time.Millisecond)
	}))
	srv.Listener = listener
	srv.Start()
	defer srv.Close()

	persister := &fakePersister{}
	hub := NewStreamHub(nil, persister, StreamConfig{
		DialTimeout:    2 * time.Second,
		InitialBackoff: 25 * time.Millisecond,
		MaxBackoff:     50 * time.Millisecond,
		WSURLBuilder: func(pair, interval string) []string {
			return []string{"ws://mem-ws/ws/" + strings.ToLower(pair) + "@kline_" + interval}
		},
		NetDialContext: listener.dial,
	})
	defer hub.Close()

	res, ok := Resolve("SOLUSDT")
	if !ok {
		t.Fatalf("Resolve(SOLUSDT) failed")
	}

	ch, unsub, err := hub.Subscribe(res, "1h")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()

	var events []LiveCandleEvent
	deadline := time.After(3 * time.Second)
	for len(events) < 2 {
		select {
		case ev := <-ch:
			events = append(events, ev)
		case <-deadline:
			t.Fatalf("timed out waiting for 2 WS events, got %d (%+v)", len(events), events)
		}
	}

	if events[0].IsClosed || events[0].Close != 101.2 {
		t.Fatalf("first event = %+v, want IsClosed=false Close=101.2", events[0])
	}
	if !events[1].IsClosed || events[1].Close != 103.1 {
		t.Fatalf("second event = %+v, want IsClosed=true Close=103.1", events[1])
	}
	if connCount.Load() < 2 {
		t.Fatalf("expected reconnect attempt >= 2, got %d", connCount.Load())
	}

	for i := 0; i < 40 && persister.count() == 0; i++ {
		time.Sleep(15 * time.Millisecond)
	}
	if persister.count() != 1 || persister.saved[0].Close != 103.1 || persister.sources[0] != SourceBinance {
		t.Fatalf("expected 1 persisted closed candle (Close=103.1, source=binance), got %+v", persister.saved)
	}
}

type fakeYahooLive struct {
	calls atomic.Int32
	t0    time.Time
}

func (f *fakeYahooLive) FetchLatest(_ context.Context, _ string, tf string) ([]models.Candle, error) {
	n := f.calls.Add(1)
	if n == 1 {
		return []models.Candle{
			{Timeframe: tf, OpenTime: f.t0, Open: 2600, High: 2610, Low: 2595, Close: 2605, Volume: 10},
		}, nil
	}
	return []models.Candle{
		{Timeframe: tf, OpenTime: f.t0, Open: 2600, High: 2612, Low: 2595, Close: 2609, Volume: 15},
		{Timeframe: tf, OpenTime: f.t0.Add(time.Hour), Open: 2609, High: 2615, Low: 2608, Close: 2614, Volume: 5},
	}, nil
}

func TestStreamHub_YahooPollDetectsClosedBar(t *testing.T) {
	persister := &fakePersister{}
	yf := &fakeYahooLive{t0: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}

	hub := NewStreamHub(yf, persister, StreamConfig{
		YahooPollInterval: 35 * time.Millisecond,
	})
	defer hub.Close()

	res, _ := Resolve("GC=F")
	ch, unsub, err := hub.Subscribe(res, "1h")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()

	var events []LiveCandleEvent
	deadline := time.After(2 * time.Second)
	for len(events) < 3 {
		select {
		case ev := <-ch:
			events = append(events, ev)
		case <-deadline:
			t.Fatalf("timed out waiting for 3 Yahoo poll events, got %d (%+v)", len(events), events)
		}
	}

	if events[0].IsClosed || events[0].Close != 2605 {
		t.Fatalf("poll 1 = %+v, want open 2605", events[0])
	}
	if !events[1].IsClosed || events[1].Close != 2609 {
		t.Fatalf("poll 2 closed bar = %+v, want closed 2609", events[1])
	}
	if events[2].IsClosed || events[2].Close != 2614 {
		t.Fatalf("poll 2 new bar = %+v, want open 2614", events[2])
	}

	for i := 0; i < 40 && persister.count() == 0; i++ {
		time.Sleep(15 * time.Millisecond)
	}
	if persister.count() != 1 || persister.sources[0] != SourceYahoo {
		t.Fatalf("expected 1 persisted yahoo candle, got count=%d sources=%v", persister.count(), persister.sources)
	}
}

func TestParseBinanceKlineEvent_FullPayload(t *testing.T) {
	raw := []byte(`{"e":"kline","E":1797393610814,"s":"SOLUSDT","k":{"t":1797393600000,"T":1797393659999,"s":"SOLUSDT","i":"1m","f":2120958173,"L":2120958264,"o":"55.84000000","c":"55.90000000","h":"55.92000000","l":"55.81000000","v":"66.48800000","n":92,"x":true,"q":"3714.40530000","V":"62.40000000","Q":"3485.98822000","B":"0"}}`)
	ev, ok := parseBinanceKlineEvent(raw, "SOLUSDT", "1m")
	if !ok {
		t.Fatalf("expected full Binance kline payload with uppercase sibling keys (L/T/V) to parse cleanly")
	}
	if ev.Symbol != "SOLUSDT" || ev.Timeframe != "1m" {
		t.Fatalf("unexpected symbol/tf: %+v", ev)
	}
	if ev.OpenTime.UnixMilli() != 1797393600000 {
		t.Fatalf("expected OpenTime from lowercase 't' (1797393600000), got %d", ev.OpenTime.UnixMilli())
	}
	if ev.Open != 55.84 || ev.High != 55.92 || ev.Low != 55.81 || ev.Close != 55.9 || ev.Volume != 66.488 {
		t.Fatalf("unexpected OHLCV: %+v", ev)
	}
	if !ev.IsClosed {
		t.Fatalf("expected IsClosed=true")
	}
}
