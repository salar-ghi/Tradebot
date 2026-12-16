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

func TestFundingClient_OpenInterestAndCache(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			if !strings.Contains(req.URL.Path, "/fapi/v1/openInterest") {
				t.Fatalf("unexpected path: %s", req.URL.Path)
			}
			body := `{"openInterest":"1450230.5","symbol":"SOLUSDT","time":1797393600000}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	fc := NewFundingClientWithBaseURL("https://fapi.mock.local", client)
	oi1, err := fc.FetchOpenInterest(context.Background(), "SOLUSDT")
	if err != nil {
		t.Fatalf("FetchOpenInterest: %v", err)
	}
	if oi1 != 1450230.5 {
		t.Fatalf("oi = %f, want 1450230.5", oi1)
	}
	oi2, err := fc.FetchOpenInterest(context.Background(), "SOLUSDT")
	if err != nil || oi2 != 1450230.5 || calls.Load() != 1 {
		t.Fatalf("expected cached OpenInterest, got oi=%f calls=%d err=%v", oi2, calls.Load(), err)
	}
}

func TestClient_FetchOrderBookDepthImbalanceAndSpread(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			if !strings.Contains(req.URL.Path, "/api/v3/depth") || !strings.Contains(req.URL.RawQuery, "limit=20") {
				t.Fatalf("unexpected depth URL: %s", req.URL.String())
			}
			// Bid volume = 60 + 40 = 100, Ask volume = 25 + 25 = 50 -> imbalance = (100 - 50) / 150 = 1/3
			// BestBid = 99.95, BestAsk = 100.05 -> mid = 100.0, spread = (0.10 / 100.0)*10000 = 10 bps
			body := `{"lastUpdateId":123,"bids":[["99.95","60"],["99.90","40"]],"asks":[["100.05","25"],["100.10","25"]]}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	mc := NewClientWithBaseURL("https://api.mock.local", client)
	ob, err := mc.FetchOrderBookDepth(context.Background(), "SOLUSDT", 20)
	if err != nil {
		t.Fatalf("FetchOrderBookDepth: %v", err)
	}
	if ob.Imbalance < 0.33 || ob.Imbalance > 0.34 {
		t.Fatalf("Imbalance = %f, want ~0.3333", ob.Imbalance)
	}
	if ob.SpreadBps < 9.99 || ob.SpreadBps > 10.01 {
		t.Fatalf("SpreadBps = %f, want ~10.0", ob.SpreadBps)
	}
	_, err = mc.FetchOrderBookDepth(context.Background(), "SOLUSDT", 20)
	if err != nil || calls.Load() != 1 {
		t.Fatalf("expected depth cache hit, got calls=%d err=%v", calls.Load(), err)
	}
}
