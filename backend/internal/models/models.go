package models

import "time"

type AssetClass string

const (
	AssetCrypto AssetClass = "crypto"
	AssetForex  AssetClass = "forex"
)

type Symbol struct {
	ID           int64      `json:"id"`
	QueryName    string     `json:"queryName"`
	DisplayName  string     `json:"displayName"`
	ExchangePair string     `json:"exchangePair"`
	AssetClass   AssetClass `json:"assetClass"`
	CreatedAt    time.Time  `json:"createdAt"`
}

type Candle struct {
	ID        int64     `json:"id,omitempty"`
	SymbolID  int64     `json:"symbolId,omitempty"`
	Timeframe string    `json:"timeframe"`
	OpenTime  time.Time `json:"openTime"`
	Open      float64   `json:"open"`
	High      float64   `json:"high"`
	Low       float64   `json:"low"`
	Close     float64   `json:"close"`
	Volume    float64   `json:"volume"`
}

type DatasetMeta struct {
	ID           int64     `json:"id"`
	SymbolID     int64     `json:"symbolId"`
	Timeframe    string    `json:"timeframe"`
	CandleCount  int       `json:"candleCount"`
	FirstOpenTime *time.Time `json:"firstOpenTime,omitempty"`
	LastOpenTime  *time.Time `json:"lastOpenTime,omitempty"`
	Source       string    `json:"source"`
	FetchedAt    time.Time `json:"fetchedAt"`
}

type HistoryResponse struct {
	Symbol      Symbol       `json:"symbol"`
	Timeframe   string       `json:"timeframe"`
	Source      string       `json:"source"` // "cache" | "download"
	CandleCount int          `json:"candleCount"`
	Candles     []Candle     `json:"candles"`
	Meta        *DatasetMeta `json:"meta,omitempty"`
}

type SymbolSummary struct {
	Symbol         Symbol   `json:"symbol"`
	CachedTimeframes []string `json:"cachedTimeframes"`
}

type SearchResult struct {
	QueryName    string     `json:"queryName"`
	DisplayName  string     `json:"displayName"`
	ExchangePair string     `json:"exchangePair"`
	AssetClass   AssetClass `json:"assetClass"`
}
