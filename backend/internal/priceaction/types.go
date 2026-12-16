package priceaction

import "time"

type Direction string

const (
	DirectionBullish Direction = "bullish"
	DirectionBearish Direction = "bearish"
	DirectionNeutral Direction = "neutral"
)

type SwingType string

const (
	SwingHigh SwingType = "high"
	SwingLow  SwingType = "low"
)

type StructureType string

const (
	StructureBOS   StructureType = "BOS"
	StructureCHoCH StructureType = "CHoCH"
)

type LiquidityType string

const (
	LiquidityEQH LiquidityType = "EQH"
	LiquidityEQL LiquidityType = "EQL"
)

type Config struct {
	PivotLeft             int
	PivotRight            int
	ATRPeriod             int
	LiquidityATRTolerance float64
	SRATRTolerance        float64
	MaxSRZones            int
	MaxLiquidityLevels    int
}

func DefaultConfig() Config {
	return Config{
		PivotLeft:             3,
		PivotRight:            3,
		ATRPeriod:             14,
		LiquidityATRTolerance: 0.15,
		SRATRTolerance:        0.35,
		MaxSRZones:            5,
		MaxLiquidityLevels:    6,
	}
}

// FilterOptions controls post-analysis pruning for clean UI visualization.
type FilterOptions struct {
	OnlyActive bool `json:"onlyActive"`
	MaxZones   int  `json:"maxZones"`
}

func DefaultFilterOptions() FilterOptions {
	return FilterOptions{
		OnlyActive: true,
		MaxZones:   3,
	}
}

type Swing struct {
	Type  SwingType `json:"type"`
	Label string    `json:"label"`
	Price float64   `json:"price"`
	Time  time.Time `json:"time"`
	Index int       `json:"index"`
}

type StructureEvent struct {
	Type      StructureType `json:"type"`
	Direction Direction     `json:"direction"`
	Price     float64       `json:"price"`
	Time      time.Time     `json:"time"`
	SwingTime time.Time     `json:"swingTime"`
	Index     int           `json:"index"`
}

type FVG struct {
	Direction Direction  `json:"direction"`
	Top       float64    `json:"top"`
	Bottom    float64    `json:"bottom"`
	StartTime time.Time  `json:"startTime"`
	EndTime   *time.Time `json:"endTime,omitempty"`
	Mitigated bool       `json:"mitigated"`
}

type OrderBlock struct {
	Top       float64    `json:"top"`
	Bottom    float64    `json:"bottom"`
	StartTime time.Time  `json:"startTime"`
	EndTime   *time.Time `json:"endTime,omitempty"`
	Direction Direction  `json:"direction"`
	Mitigated bool       `json:"mitigated"`
}

type LiquidityLevel struct {
	Type    LiquidityType `json:"type"`
	Price   float64       `json:"price"`
	Touches int           `json:"touches"`
	Times   []time.Time   `json:"times"`
	Swept   bool          `json:"swept"`
}

type SRZone struct {
	Kind      string    `json:"kind"` // "support" | "resistance"
	Price     float64   `json:"price"`
	Top       float64   `json:"top"`
	Bottom    float64   `json:"bottom"`
	Touches   int       `json:"touches"`
	LastTouch time.Time `json:"lastTouch"`
}

type PriceRangeLevel struct {
	Label     string    `json:"label"`
	High      float64   `json:"high"`
	Low       float64   `json:"low"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
}

type SessionLevels struct {
	PDH      *float64         `json:"pdh,omitempty"`
	PDL      *float64         `json:"pdl,omitempty"`
	PrevDate string           `json:"prevDate,omitempty"`
	London   *PriceRangeLevel `json:"london,omitempty"`
	NewYork  *PriceRangeLevel `json:"newYork,omitempty"`
}

type Analysis struct {
	Bias            Direction        `json:"bias"`
	ATR             float64          `json:"atr"`
	Swings          []Swing          `json:"swings"`
	StructureEvents []StructureEvent `json:"structureEvents"`
	FVGs            []FVG            `json:"fvgs"`
	OrderBlocks     []OrderBlock     `json:"orderBlocks"`
	LiquidityLevels []LiquidityLevel `json:"liquidityLevels"`
	SRZones         []SRZone         `json:"srZones"`
	SessionLevels   SessionLevels    `json:"sessionLevels"`
}
