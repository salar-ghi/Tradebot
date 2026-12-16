package priceaction

import (
	"testing"
	"time"

	"tradebot/internal/models"
)

func makeHourlyCandles(specs [][4]float64, start time.Time) []models.Candle {
	out := make([]models.Candle, len(specs))
	for i, s := range specs {
		out[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      s[0],
			High:      s[1],
			Low:       s[2],
			Close:     s[3],
			Volume:    1000,
		}
	}
	return out
}

func TestAnalyze_SyntheticBOSAndCHoCHAndOrderBlock(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	// Constructed with clear left=3, right=3 pivots:
	// - Index 4: Swing Low  (Low=90)
	// - Index 9: Swing High (High=110)
	// - Index 14: Swing Low / HL (Low=96), bar 14 is bearish (O=101, C=97) right before bullish BOS
	// - Index 16: Bullish BOS close above 110 (Close=114)
	// - Index 18: Swing High / HH (High=122)
	// - Index 22..25: Drop below HL (96) -> Bearish CHoCH at bar 23 (Close=94)
	specs := [][4]float64{
		{102, 105, 100, 101}, // 0
		{101, 103, 97, 98},   // 1
		{98, 100, 94, 95},    // 2
		{95, 97, 92, 93},     // 3
		{93, 96, 90, 95},     // 4  Swing Low (90)
		{95, 99, 93, 98},     // 5
		{98, 102, 96, 101},   // 6
		{101, 105, 99, 104},  // 7
		{104, 108, 102, 107}, // 8
		{107, 110, 105, 106}, // 9  Swing High (110)
		{106, 107, 103, 104}, // 10
		{104, 105, 100, 101}, // 11
		{101, 103, 98, 99},   // 12
		{99, 102, 97, 101},   // 13
		{101, 102, 96, 97},   // 14 Swing Low (96) + Bearish OB candle
		{97, 108, 97, 107},   // 15 Rally
		{107, 116, 106, 114}, // 16 Bullish BOS (>110)
		{114, 119, 112, 118}, // 17
		{118, 122, 115, 117}, // 18 Swing High (122)
		{117, 118, 110, 111}, // 19
		{111, 113, 105, 106}, // 20
		{106, 108, 100, 101}, // 21
		{101, 102, 97, 98},   // 22
		{98, 99, 93, 94},     // 23 Bearish CHoCH (<96)
		{94, 96, 91, 92},     // 24
		{92, 95, 89, 90},     // 25
	}

	candles := makeHourlyCandles(specs, base)
	res := AnalyzeDefault(candles, "1h")

	if len(res.Swings) < 4 {
		t.Fatalf("expected at least 4 swings, got %d (%+v)", len(res.Swings), res.Swings)
	}

	var gotBullBOS, gotBearCHoCH bool
	for _, ev := range res.StructureEvents {
		if ev.Type == StructureBOS && ev.Direction == DirectionBullish && ev.Price == 110 {
			gotBullBOS = true
			if ev.Index != 16 {
				t.Fatalf("bullish BOS index = %d, want 16", ev.Index)
			}
		}
		if ev.Type == StructureCHoCH && ev.Direction == DirectionBearish && ev.Price == 96 {
			gotBearCHoCH = true
			if ev.Index != 23 {
				t.Fatalf("bearish CHoCH index = %d, want 23", ev.Index)
			}
		}
	}
	if !gotBullBOS {
		t.Fatalf("expected bullish BOS at 110, got %+v", res.StructureEvents)
	}
	if !gotBearCHoCH {
		t.Fatalf("expected bearish CHoCH at 96, got %+v", res.StructureEvents)
	}
	if res.Bias != DirectionBearish {
		t.Fatalf("final Bias = %q, want bearish", res.Bias)
	}

	// Bullish Order Block should pick candle 14 (last bearish candle before bullish BOS at 16).
	if len(res.OrderBlocks) == 0 {
		t.Fatalf("expected at least 1 OrderBlock")
	}
	ob := res.OrderBlocks[0]
	if ob.Direction != DirectionBullish || ob.Top != 102 || ob.Bottom != 96 {
		t.Fatalf("OrderBlock = %+v, want bullish [96..102]", ob)
	}
	if !ob.Mitigated {
		t.Fatalf("expected bullish OB to be mitigated by later drop to 93 at bar 23")
	}

	// Determinism check: running again produces identical structure events.
	res2 := AnalyzeDefault(candles, "1h")
	if len(res2.StructureEvents) != len(res.StructureEvents) || res2.Bias != res.Bias {
		t.Fatalf("non-deterministic analysis output")
	}
}

func TestAnalyze_FVGDetectionAndMitigation(t *testing.T) {
	base := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

	// Bullish FVG at index 1: candle[0].High (102) < candle[2].Low (106) -> [102..106]
	// Unmitigated until candle[4] drops to Low=101 (<= 102).
	// Also a second unmitigated bearish FVG at index 5: candle[4].Low (101) > candle[6].High (97) -> [97..101].
	specs := [][4]float64{
		{100, 102, 99, 101},  // 0: High=102
		{101, 109, 101, 108}, // 1: Bullish impulse
		{108, 111, 106, 110}, // 2: Low=106 -> Bullish FVG [102..106]
		{110, 112, 107, 109}, // 3: Low=107 (still unmitigated)
		{109, 110, 101, 102}, // 4: Low=101 (mitigates Bullish FVG; also Low=101 for bearish FVG)
		{102, 108, 95, 96},   // 5: High=108 overlaps bar 3 Low=107; bearish impulse
		{96, 97, 92, 93},     // 6: High=97 -> Bearish FVG [97..101] (unmitigated)
	}

	candles := makeHourlyCandles(specs, base)
	res := AnalyzeDefault(candles, "1h")

	if len(res.FVGs) != 2 {
		t.Fatalf("expected 2 FVGs, got %d (%+v)", len(res.FVGs), res.FVGs)
	}
	if res.FVGs[0].Direction != DirectionBullish || res.FVGs[0].Bottom != 102 || res.FVGs[0].Top != 106 || !res.FVGs[0].Mitigated {
		t.Fatalf("first FVG = %+v, want mitigated bullish [102..106]", res.FVGs[0])
	}
	if res.FVGs[1].Direction != DirectionBearish || res.FVGs[1].Bottom != 97 || res.FVGs[1].Top != 101 || res.FVGs[1].Mitigated {
		t.Fatalf("second FVG = %+v, want unmitigated bearish [97..101]", res.FVGs[1])
	}
}

func TestAnalyze_LiquiditySRAndSessions(t *testing.T) {
	// Two full UTC days of 1h candles (48 bars):
	// Day 1 (Dec 10): High=120, Low=90
	// Day 2 (Dec 11): London (07..15) High=115 Low=95, NY (12..20) High=118 Low=94
	// Includes two equal swing highs around 115.0 (within 0.15 * ATR).
	start := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	candles := make([]models.Candle, 48)
	for i := 0; i < 48; i++ {
		o, h, l, c := 100.0, 102.0, 98.0, 100.5
		if i == 5 {
			h, c = 120.0, 110.0 // Day 1 peak / Swing High 1
		}
		if i == 10 {
			l, c = 90.0, 94.0 // Day 1 low / Swing Low 1
		}
		if i == 20 {
			h, c = 119.9, 111.0 // Equal High with bar 5 (within 0.15 * ATR)
		}
		if i == 28 {
			l, c = 90.1, 93.0 // Equal Low with bar 10
		}
		if i == 34 { // Day 2 10:00 UTC (London only)
			h, l, c = 115.0, 95.0, 112.0
		}
		if i == 42 { // Day 2 18:00 UTC (NY only)
			h, l, c = 118.0, 94.0, 114.0
		}
		candles[i] = models.Candle{
			Timeframe: "1h",
			OpenTime:  start.Add(time.Duration(i) * time.Hour),
			Open:      o,
			High:      h,
			Low:       l,
			Close:     c,
			Volume:    500,
		}
	}

	res := AnalyzeDefault(candles, "1h")

	if res.SessionLevels.PDH == nil || *res.SessionLevels.PDH != 120.0 {
		t.Fatalf("PDH = %v, want 120.0", res.SessionLevels.PDH)
	}
	if res.SessionLevels.PDL == nil || *res.SessionLevels.PDL != 90.0 {
		t.Fatalf("PDL = %v, want 90.0", res.SessionLevels.PDL)
	}
	if res.SessionLevels.London == nil || res.SessionLevels.London.High != 115.0 || res.SessionLevels.London.Low != 95.0 {
		t.Fatalf("London session = %+v, want High=115 Low=95", res.SessionLevels.London)
	}
	if res.SessionLevels.NewYork == nil || res.SessionLevels.NewYork.High != 118.0 || res.SessionLevels.NewYork.Low != 94.0 {
		t.Fatalf("NewYork session = %+v, want High=118 Low=94", res.SessionLevels.NewYork)
	}
	if len(res.LiquidityLevels) < 2 {
		t.Fatalf("expected EQH and EQL liquidity levels, got %+v", res.LiquidityLevels)
	}
	if len(res.SRZones) == 0 {
		t.Fatalf("expected S/R zones, got none")
	}
}

func TestFilterAnalysis_OnlyActiveAndNearestZones(t *testing.T) {
	base := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	raw := Analysis{
		Bias: DirectionBullish,
		StructureEvents: []StructureEvent{
			{Type: StructureBOS, Price: 80, Time: base.Add(1 * time.Hour), Index: 1},
			{Type: StructureCHoCH, Price: 82, Time: base.Add(2 * time.Hour), Index: 2},
			{Type: StructureBOS, Price: 85, Time: base.Add(3 * time.Hour), Index: 3},
			{Type: StructureBOS, Price: 88, Time: base.Add(4 * time.Hour), Index: 4},
			{Type: StructureCHoCH, Price: 92, Time: base.Add(5 * time.Hour), Index: 5},
			{Type: StructureBOS, Price: 95, Time: base.Add(6 * time.Hour), Index: 6},
			{Type: StructureBOS, Price: 98, Time: base.Add(7 * time.Hour), Index: 7},
			{Type: StructureBOS, Price: 101, Time: base.Add(8 * time.Hour), Index: 8},
		},
		FVGs: []FVG{
			{Direction: DirectionBullish, Bottom: 99, Top: 100, StartTime: base, Mitigated: true},
			{Direction: DirectionBullish, Bottom: 70, Top: 72, StartTime: base.Add(1 * time.Hour), Mitigated: false},
			{Direction: DirectionBullish, Bottom: 96, Top: 98, StartTime: base.Add(2 * time.Hour), Mitigated: false},
			{Direction: DirectionBearish, Bottom: 103, Top: 105, StartTime: base.Add(3 * time.Hour), Mitigated: false},
			{Direction: DirectionBullish, Bottom: 91, Top: 93, StartTime: base.Add(4 * time.Hour), Mitigated: false},
		},
		OrderBlocks: []OrderBlock{
			{Direction: DirectionBullish, Bottom: 99.5, Top: 100.5, StartTime: base, Mitigated: true},
			{Direction: DirectionBullish, Bottom: 60, Top: 62, StartTime: base.Add(1 * time.Hour), Mitigated: false},
			{Direction: DirectionBullish, Bottom: 95, Top: 97, StartTime: base.Add(2 * time.Hour), Mitigated: false},
			{Direction: DirectionBearish, Bottom: 104, Top: 106, StartTime: base.Add(3 * time.Hour), Mitigated: false},
			{Direction: DirectionBullish, Bottom: 92, Top: 94, StartTime: base.Add(4 * time.Hour), Mitigated: false},
		},
		SRZones: []SRZone{
			{Kind: "support", Price: 65, Touches: 6},
			{Kind: "support", Price: 94, Touches: 3},
			{Kind: "support", Price: 98, Touches: 2},
			{Kind: "resistance", Price: 102, Touches: 3},
			{Kind: "resistance", Price: 108, Touches: 2},
			{Kind: "resistance", Price: 140, Touches: 7},
		},
	}

	filtered := FilterAnalysis(raw, 100.0, DefaultFilterOptions())
	if len(filtered.FVGs) != 3 {
		t.Fatalf("FVGs len = %d, want 3", len(filtered.FVGs))
	}
	for _, f := range filtered.FVGs {
		if f.Mitigated || f.Bottom == 70 {
			t.Fatalf("unexpected FVG in nearest-3 active set: %+v", f)
		}
	}
	if len(filtered.OrderBlocks) != 3 {
		t.Fatalf("OrderBlocks len = %d, want 3", len(filtered.OrderBlocks))
	}
	for _, ob := range filtered.OrderBlocks {
		if ob.Mitigated || ob.Bottom == 60 {
			t.Fatalf("unexpected OB in nearest-3 active set: %+v", ob)
		}
	}
	if len(filtered.StructureEvents) != 6 || filtered.StructureEvents[0].Price != 85 || filtered.StructureEvents[5].Price != 101 {
		t.Fatalf("StructureEvents = %+v, want last 6 events ending at 101", filtered.StructureEvents)
	}
	if len(filtered.SRZones) != 4 {
		t.Fatalf("SRZones len = %d, want 4", len(filtered.SRZones))
	}
	for _, z := range filtered.SRZones {
		if z.Price == 65 || z.Price == 140 {
			t.Fatalf("expected far S/R levels (65/140) filtered out around 100, got %+v", filtered.SRZones)
		}
	}

	withMitigated := FilterAnalysis(raw, 100.0, FilterOptions{OnlyActive: false, MaxZones: 2})
	if len(withMitigated.FVGs) != 2 || len(withMitigated.OrderBlocks) != 2 || len(withMitigated.SRZones) != 2 || len(withMitigated.StructureEvents) != 4 {
		t.Fatalf("maxZones=2 counts mismatch: fvg=%d ob=%d sr=%d struct=%d", len(withMitigated.FVGs), len(withMitigated.OrderBlocks), len(withMitigated.SRZones), len(withMitigated.StructureEvents))
	}
}
