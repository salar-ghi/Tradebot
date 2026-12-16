package market

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFundingClient_ParseAndCache(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			if !strings.Contains(req.URL.RawQuery, "symbol=SOLUSDT") {
				t.Fatalf("unexpected query: %s", req.URL.RawQuery)
			}
			body := `{"symbol":"SOLUSDT","markPrice":"56.10","lastFundingRate":"0.00125000","time":1797393600000}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	fc := NewFundingClientWithBaseURL("https://fapi.mock.local", client)
	rate1, err := fc.FetchFundingRate(context.Background(), "SOLUSDT")
	if err != nil {
		t.Fatalf("FetchFundingRate: %v", err)
	}
	if rate1 != 0.00125 {
		t.Fatalf("rate = %f, want 0.00125", rate1)
	}

	rate2, err := fc.FetchFundingRate(context.Background(), "solusdt")
	if err != nil {
		t.Fatalf("second FetchFundingRate: %v", err)
	}
	if rate2 != 0.00125 || calls.Load() != 1 {
		t.Fatalf("expected 5m cache hit without second HTTP call, got rate=%f calls=%d", rate2, calls.Load())
	}
}
