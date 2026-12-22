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

type Prediction struct {
	ID           int64      `json:"id"`
	SymbolID     int64      `json:"symbolId"`
	ExchangePair string     `json:"exchangePair,omitempty"`
	Timeframe    string     `json:"timeframe"`
	StrategyID   string     `json:"strategyId"`
	Regime       string     `json:"regime"`
	Direction    string     `json:"direction"` // "LONG" | "SHORT"
	EntryPrice   float64    `json:"entryPrice"`
	StopLoss     float64    `json:"stopLoss"`
	TakeProfit   float64    `json:"takeProfit"`
	ExpectedRR   float64    `json:"expectedRR"`
	Confidence   float64    `json:"confidence"`
	ReasonJSON   string     `json:"reasonJson"`
	FeaturesJSON string     `json:"featuresJson,omitempty"`
	Status       string     `json:"status"` // "PENDING" | "WIN" | "LOSS" | "EXPIRED"
	ActualR      *float64   `json:"actualR,omitempty"`
	MFE          *float64   `json:"mfe,omitempty"`
	MAE          *float64   `json:"mae,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	ResolvedAt   *time.Time `json:"resolvedAt,omitempty"`
}

type CoinMetrics struct {
	ExchangePair      string     `json:"exchangePair"`
	CoinGeckoID       string     `json:"coinGeckoId"`
	Currency          string     `json:"currency"`
	CurrentPrice      *float64   `json:"currentPrice,omitempty"`
	MarketCap         *float64   `json:"marketCap,omitempty"`
	MarketCapRank     *int       `json:"marketCapRank,omitempty"`
	CirculatingSupply *float64   `json:"circulatingSupply,omitempty"`
	ATH               *float64   `json:"ath,omitempty"`
	ATHChangePct      *float64   `json:"athChangePercentage,omitempty"`
	ATHDate           *time.Time `json:"athDate,omitempty"`
	ATL               *float64   `json:"atl,omitempty"`
	ATLChangePct      *float64   `json:"atlChangePercentage,omitempty"`
	ATLDate           *time.Time `json:"atlDate,omitempty"`
	FetchedAt         time.Time  `json:"fetchedAt"`
}

type DatasetPriceStats struct {
	CandleCount   int        `json:"candleCount"`
	High          *float64   `json:"high,omitempty"`
	Low           *float64   `json:"low,omitempty"`
	LatestClose   *float64   `json:"latestClose,omitempty"`
	FirstOpenTime *time.Time `json:"firstOpenTime,omitempty"`
	LastOpenTime  *time.Time `json:"lastOpenTime,omitempty"`
}

type EconomicEvent struct {
	Title     string    `json:"title"`
	Currency  string    `json:"currency"` // e.g. "USD", "EUR"
	Impact    string    `json:"impact"`   // "HIGH", "MEDIUM", "LOW"
	EventTime time.Time `json:"eventTime"`
}

type OpenPaperTrade struct {
	ID            int64
	PredictionID  *int64
	ClientOrderID string
	Symbol        Symbol
	Side          string
	Quantity      float64
	EntryPrice    float64
	StopLoss      float64
	TakeProfit    float64
	Fees          float64
	Slippage      float64
	OpenedAt      time.Time
	StrategyID    string
	Timeframe     string
	Regime        string
}

type Trade struct {
	ID            int64     `json:"id,omitempty"`
	PredictionID  *int64    `json:"predictionId,omitempty"`
	ClientOrderID string    `json:"clientOrderId,omitempty"`
	Mode          string    `json:"mode"` // "BACKTEST" | "PAPER" | "LIVE"
	SymbolID     int64     `json:"symbolId"`
	Side         string    `json:"side"` // "LONG" | "SHORT"
	Quantity     float64   `json:"quantity"`
	EntryPrice   float64   `json:"entryPrice"`
	ExitPrice    float64   `json:"exitPrice"`
	Fees         float64   `json:"fees"`
	Slippage     float64   `json:"slippage"`
	PnL          float64   `json:"pnl"`
	PnLR         float64   `json:"pnlR"`
	OpenedAt     time.Time `json:"openedAt"`
	ClosedAt     time.Time `json:"closedAt"`
	Regime       string    `json:"regime,omitempty"`
	MFE          float64   `json:"mfe,omitempty"`
	MAE          float64   `json:"mae,omitempty"`
}

type StrategyStat struct {
	ID           int64     `json:"id"`
	SymbolID     int64     `json:"symbolId"`
	ExchangePair string    `json:"exchangePair,omitempty"`
	Timeframe    string    `json:"timeframe"`
	StrategyID   string    `json:"strategyId"`
	Regime       string    `json:"regime"`
	SampleSize   int       `json:"sampleSize"`
	WinRate      float64   `json:"winRate"`
	AvgWinR      float64   `json:"avgWinR"`
	AvgLossR     float64   `json:"avgLossR"`
	ExpectancyR  float64   `json:"expectancyR"`
	ProfitFactor float64   `json:"profitFactor"`
	MaxDrawdownR float64   `json:"maxDrawdownR"`
	IsEnabled    bool      `json:"isEnabled"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type BacktestRun struct {
	ID             int64     `json:"id"`
	SymbolID       int64     `json:"symbolId"`
	ExchangePair   string    `json:"exchangePair,omitempty"`
	Timeframe      string    `json:"timeframe"`
	StrategyID     string    `json:"strategyId"`
	StartDate      time.Time `json:"startDate"`
	EndDate        time.Time `json:"endDate"`
	TotalTrades    int       `json:"totalTrades"`
	WinRate        float64   `json:"winRate"`
	ExpectancyR    float64   `json:"expectancyR"`
	ProfitFactor   float64   `json:"profitFactor"`
	MaxDrawdownPct float64   `json:"maxDrawdownPct"`
	NetPnLPct      float64   `json:"netPnlPct"`
	CreatedAt      time.Time `json:"createdAt"`
}

// PredictionFeatures is a flat, ML-ready snapshot of market conditions captured at decision time.
type PredictionFeatures struct {
	Regime       string   `json:"regime"`
	ADX14        float64  `json:"adx14"`
	ATRPct       float64  `json:"atrPct"`
	RSI14        float64  `json:"rsi14"`
	VolumeZScore *float64 `json:"volumeZScore"`
	HTFBias      string   `json:"htfBias"`
	DXYTrend     string   `json:"dxyTrend"`
	BTCCorr      *float64 `json:"btcCorr"`
	FundingRate  *float64 `json:"fundingRate"`
	UTCHour      int      `json:"utcHour"`
	DayOfWeek    int      `json:"dayOfWeek"` // 0=Sunday .. 6=Saturday
	Session      string   `json:"session"`   // "ASIA" | "LONDON" | "NY"
}

type EdgeBucket struct {
	Key          string  `json:"key"`
	SampleSize   int     `json:"sampleSize"`
	Wins         int     `json:"wins"`
	Losses       int     `json:"losses"`
	WinRate      float64 `json:"winRate"`
	AvgWinR      float64 `json:"avgWinR"`
	AvgLossR     float64 `json:"avgLossR"`
	ExpectancyR  float64 `json:"expectancyR"`
	TotalPnLR    float64 `json:"totalPnlR"`
	TotalPnL     float64 `json:"totalPnl"`
	ProfitFactor float64 `json:"profitFactor"`
}

type EdgeBreakdownResponse struct {
	Symbol       string       `json:"symbol,omitempty"`
	TotalSamples int          `json:"totalSamples"`
	Overall      EdgeBucket   `json:"overall"`
	BySession    []EdgeBucket `json:"bySession"`
	ByRegime     []EdgeBucket `json:"byRegime"`
	ByStrategy   []EdgeBucket `json:"byStrategy"`
}

const (
	LifecycleProvisional = "PROVISIONAL"
	LifecycleActive      = "ACTIVE"
	LifecycleQuarantined = "QUARANTINED"
)

type StrategyLifecycleEvent struct {
	ID           int64     `json:"id"`
	SymbolID     int64     `json:"symbolId"`
	ExchangePair string    `json:"exchangePair,omitempty"`
	Timeframe    string    `json:"timeframe"`
	StrategyID   string    `json:"strategyId"`
	Regime       string    `json:"regime"`
	FromState    string    `json:"fromState"`
	ToState      string    `json:"toState"`
	Reason       string    `json:"reason"`
	ExpectancyR  float64   `json:"expectancyR"`
	DrawdownPct  float64   `json:"drawdownPct"`
	MCP95DDPct   float64   `json:"mcP95DdPct"`
	SampleSize   int       `json:"sampleSize"`
	CreatedAt    time.Time `json:"createdAt"`
}
