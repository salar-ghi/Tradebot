package priceaction

import (
	"math"
	"sort"
	"time"

	"tradebot/internal/models"
)

// AnalyzeDefault runs deterministic Price Action analysis using DefaultConfig.
func AnalyzeDefault(candles []models.Candle, timeframe string) Analysis {
	return Analyze(candles, timeframe, DefaultConfig())
}

// Analyze computes market structure, imbalances, liquidity pools, S/R zones, and session levels.
// Input candles are expected oldest-to-newest; a sorted copy is used to ensure determinism.
func Analyze(candles []models.Candle, timeframe string, cfg Config) Analysis {
	cfg = normalizeConfig(cfg)
	out := Analysis{
		Bias:            DirectionNeutral,
		Swings:          []Swing{},
		StructureEvents: []StructureEvent{},
		FVGs:            []FVG{},
		OrderBlocks:     []OrderBlock{},
		LiquidityLevels: []LiquidityLevel{},
		SRZones:         []SRZone{},
	}
	if len(candles) == 0 {
		return out
	}

	ordered := sortedCandlesCopy(candles)
	atr := computeATR(ordered, cfg.ATRPeriod)
	swings := detectSwings(ordered, cfg.PivotLeft, cfg.PivotRight)
	events, bias := detectStructure(ordered, swings, cfg.PivotRight)
	fvgs := detectFVGs(ordered)
	obs := detectOrderBlocks(ordered, events)
	liq := detectLiquidity(ordered, swings, atr, cfg.LiquidityATRTolerance, cfg.MaxLiquidityLevels)
	sr := detectSRZones(ordered, swings, atr, cfg.SRATRTolerance, cfg.MaxSRZones)
	sessions := detectSessionLevels(ordered, timeframe)

	out.Bias = bias
	out.ATR = atr
	out.Swings = swings
	out.StructureEvents = events
	out.FVGs = fvgs
	out.OrderBlocks = obs
	out.LiquidityLevels = liq
	out.SRZones = sr
	out.SessionLevels = sessions
	return out
}

// FilterAnalysis prunes an Analysis down to the most relevant levels and recent
// structure events near currentPrice so chart overlays stay uncluttered.
func FilterAnalysis(a Analysis, currentPrice float64, opts FilterOptions) Analysis {
	maxZones := opts.MaxZones
	if maxZones <= 0 {
		maxZones = DefaultFilterOptions().MaxZones
	}

	out := a
	out.FVGs = filterZonesByProximity(
		a.FVGs,
		func(f FVG) (bool, float64, float64, time.Time) {
			return f.Mitigated, f.Bottom, f.Top, f.StartTime
		},
		currentPrice,
		opts.OnlyActive,
		maxZones,
	)
	out.OrderBlocks = filterZonesByProximity(
		a.OrderBlocks,
		func(ob OrderBlock) (bool, float64, float64, time.Time) {
			return ob.Mitigated, ob.Bottom, ob.Top, ob.StartTime
		},
		currentPrice,
		opts.OnlyActive,
		maxZones,
	)

	srCap := maxZones
	if maxZones == 3 {
		srCap = 4
	}
	out.SRZones = filterSRZones(a.SRZones, currentPrice, srCap)

	structCap := maxZones * 2
	if maxZones <= 3 && structCap > 6 {
		structCap = 6
	}
	if len(a.StructureEvents) > structCap {
		clipped := make([]StructureEvent, structCap)
		copy(clipped, a.StructureEvents[len(a.StructureEvents)-structCap:])
		out.StructureEvents = clipped
	} else {
		clipped := make([]StructureEvent, len(a.StructureEvents))
		copy(clipped, a.StructureEvents)
		out.StructureEvents = clipped
	}

	swingCap := structCap * 2
	if swingCap < 8 {
		swingCap = 8
	}
	if len(a.Swings) > swingCap {
		swings := make([]Swing, swingCap)
		copy(swings, a.Swings[len(a.Swings)-swingCap:])
		out.Swings = swings
	} else {
		swings := make([]Swing, len(a.Swings))
		copy(swings, a.Swings)
		out.Swings = swings
	}

	out.LiquidityLevels = filterLiquidityLevels(a.LiquidityLevels, currentPrice, srCap)
	return out
}

func intervalDistance(price, bottom, top float64) float64 {
	if price <= 0 {
		return 0
	}
	if price < bottom {
		return bottom - price
	}
	if price > top {
		return price - top
	}
	return 0
}

func filterZonesByProximity[T any](
	items []T,
	meta func(T) (mitigated bool, bottom, top float64, start time.Time),
	currentPrice float64,
	onlyActive bool,
	limit int,
) []T {
	candidates := make([]T, 0, len(items))
	for _, it := range items {
		mitigated, _, _, _ := meta(it)
		if onlyActive && mitigated {
			continue
		}
		candidates = append(candidates, it)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		mi, bi, ti, si := meta(candidates[i])
		mj, bj, tj, sj := meta(candidates[j])
		if mi != mj {
			return !mi
		}
		if currentPrice > 0 {
			di := intervalDistance(currentPrice, bi, ti)
			dj := intervalDistance(currentPrice, bj, tj)
			if di != dj {
				return di < dj
			}
		}
		return si.After(sj)
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

func filterSRZones(zones []SRZone, currentPrice float64, limit int) []SRZone {
	if len(zones) == 0 || limit <= 0 {
		return []SRZone{}
	}
	if currentPrice <= 0 {
		cp := make([]SRZone, len(zones))
		copy(cp, zones)
		if len(cp) > limit {
			cp = cp[:limit]
		}
		return cp
	}

	var below, above []SRZone
	for _, z := range zones {
		if z.Price <= currentPrice {
			below = append(below, z)
		} else {
			above = append(above, z)
		}
	}

	sortByProximity := func(list []SRZone) {
		sort.SliceStable(list, func(i, j int) bool {
			di := math.Abs(list[i].Price - currentPrice)
			dj := math.Abs(list[j].Price - currentPrice)
			if di != dj {
				return di < dj
			}
			if list[i].Touches != list[j].Touches {
				return list[i].Touches > list[j].Touches
			}
			return list[i].LastTouch.After(list[j].LastTouch)
		})
	}
	sortByProximity(below)
	sortByProximity(above)

	out := make([]SRZone, 0, limit)
	bi, ai := 0, 0
	for len(out) < limit && (bi < len(below) || ai < len(above)) {
		if bi < len(below) && (ai >= len(above) || len(out)%2 == 0) {
			out = append(out, below[bi])
			bi++
			continue
		}
		if ai < len(above) {
			out = append(out, above[ai])
			ai++
		}
	}
	sortByProximity(out)
	return out
}

func filterLiquidityLevels(levels []LiquidityLevel, currentPrice float64, limit int) []LiquidityLevel {
	candidates := make([]LiquidityLevel, len(levels))
	copy(candidates, levels)
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Swept != candidates[j].Swept {
			return !candidates[i].Swept
		}
		if currentPrice > 0 {
			di := math.Abs(candidates[i].Price - currentPrice)
			dj := math.Abs(candidates[j].Price - currentPrice)
			if di != dj {
				return di < dj
			}
		}
		return candidates[i].Touches > candidates[j].Touches
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates
}

func normalizeConfig(cfg Config) Config {
	def := DefaultConfig()
	if cfg.PivotLeft <= 0 {
		cfg.PivotLeft = def.PivotLeft
	}
	if cfg.PivotRight <= 0 {
		cfg.PivotRight = def.PivotRight
	}
	if cfg.ATRPeriod <= 0 {
		cfg.ATRPeriod = def.ATRPeriod
	}
	if cfg.LiquidityATRTolerance <= 0 {
		cfg.LiquidityATRTolerance = def.LiquidityATRTolerance
	}
	if cfg.SRATRTolerance <= 0 {
		cfg.SRATRTolerance = def.SRATRTolerance
	}
	if cfg.MaxSRZones <= 0 {
		cfg.MaxSRZones = def.MaxSRZones
	}
	if cfg.MaxLiquidityLevels <= 0 {
		cfg.MaxLiquidityLevels = def.MaxLiquidityLevels
	}
	return cfg
}

func sortedCandlesCopy(candles []models.Candle) []models.Candle {
	out := make([]models.Candle, len(candles))
	copy(out, candles)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].OpenTime.Before(out[j].OpenTime)
	})
	return out
}

func computeATR(candles []models.Candle, period int) float64 {
	n := len(candles)
	if n == 0 {
		return 0
	}
	trs := make([]float64, n)
	for i := 0; i < n; i++ {
		hl := candles[i].High - candles[i].Low
		if i == 0 {
			trs[i] = math.Max(0, hl)
			continue
		}
		prevClose := candles[i-1].Close
		hc := math.Abs(candles[i].High - prevClose)
		lc := math.Abs(candles[i].Low - prevClose)
		trs[i] = math.Max(hl, math.Max(hc, lc))
	}

	if n <= period {
		sum := 0.0
		for _, tr := range trs {
			sum += tr
		}
		return sum / float64(n)
	}

	atr := 0.0
	for i := 0; i < period; i++ {
		atr += trs[i]
	}
	atr /= float64(period)
	for i := period; i < n; i++ {
		atr = (atr*float64(period-1) + trs[i]) / float64(period)
	}
	return atr
}

func detectSwings(candles []models.Candle, left, right int) []Swing {
	n := len(candles)
	if n < left+right+1 {
		return []Swing{}
	}

	swings := make([]Swing, 0, n/4)
	var prevHigh, prevLow *float64

	for i := left; i <= n-1-right; i++ {
		isHigh := true
		for j := i - left; j < i; j++ {
			if candles[i].High <= candles[j].High {
				isHigh = false
				break
			}
		}
		if isHigh {
			for j := i + 1; j <= i+right; j++ {
				if candles[i].High < candles[j].High {
					isHigh = false
					break
				}
			}
		}
		if isHigh {
			label := "SH"
			if prevHigh != nil {
				if candles[i].High > *prevHigh {
					label = "HH"
				} else {
					label = "LH"
				}
			}
			v := candles[i].High
			prevHigh = &v
			swings = append(swings, Swing{
				Type:  SwingHigh,
				Label: label,
				Price: candles[i].High,
				Time:  candles[i].OpenTime,
				Index: i,
			})
		}

		isLow := true
		for j := i - left; j < i; j++ {
			if candles[i].Low >= candles[j].Low {
				isLow = false
				break
			}
		}
		if isLow {
			for j := i + 1; j <= i+right; j++ {
				if candles[i].Low > candles[j].Low {
					isLow = false
					break
				}
			}
		}
		if isLow {
			label := "SL"
			if prevLow != nil {
				if candles[i].Low < *prevLow {
					label = "LL"
				} else {
					label = "HL"
				}
			}
			v := candles[i].Low
			prevLow = &v
			swings = append(swings, Swing{
				Type:  SwingLow,
				Label: label,
				Price: candles[i].Low,
				Time:  candles[i].OpenTime,
				Index: i,
			})
		}
	}

	return swings
}

func detectStructure(candles []models.Candle, swings []Swing, right int) ([]StructureEvent, Direction) {
	events := make([]StructureEvent, 0)
	if len(candles) == 0 || len(swings) == 0 {
		return events, DirectionNeutral
	}

	byConfirmBar := make(map[int][]Swing, len(swings))
	for _, s := range swings {
		confirm := s.Index + right
		byConfirmBar[confirm] = append(byConfirmBar[confirm], s)
	}

	var activeHigh, activeLow *Swing
	highBroken, lowBroken := false, false
	trend := DirectionNeutral

	for i := 0; i < len(candles); i++ {
		if confirmed, ok := byConfirmBar[i]; ok {
			for _, s := range confirmed {
				sc := s
				if s.Type == SwingHigh {
					activeHigh = &sc
					highBroken = false
				} else {
					activeLow = &sc
					lowBroken = false
				}
			}
		}

		c := candles[i]
		if activeHigh != nil && !highBroken && c.Close > activeHigh.Price {
			evType := StructureBOS
			if trend == DirectionBearish {
				evType = StructureCHoCH
			}
			trend = DirectionBullish
			highBroken = true
			events = append(events, StructureEvent{
				Type:      evType,
				Direction: DirectionBullish,
				Price:     activeHigh.Price,
				Time:      c.OpenTime,
				SwingTime: activeHigh.Time,
				Index:     i,
			})
		}

		if activeLow != nil && !lowBroken && c.Close < activeLow.Price {
			evType := StructureBOS
			if trend == DirectionBullish {
				evType = StructureCHoCH
			}
			trend = DirectionBearish
			lowBroken = true
			events = append(events, StructureEvent{
				Type:      evType,
				Direction: DirectionBearish,
				Price:     activeLow.Price,
				Time:      c.OpenTime,
				SwingTime: activeLow.Time,
				Index:     i,
			})
		}
	}

	return events, trend
}

func detectFVGs(candles []models.Candle) []FVG {
	n := len(candles)
	if n < 3 {
		return []FVG{}
	}

	fvgs := make([]FVG, 0)
	for i := 1; i <= n-2; i++ {
		prev := candles[i-1]
		curr := candles[i]
		next := candles[i+1]

		if prev.High < next.Low {
			bottom := prev.High
			top := next.Low
			mitigated := false
			var endTime *time.Time
			for j := i + 2; j < n; j++ {
				if candles[j].Low <= bottom {
					mitigated = true
					t := candles[j].OpenTime
					endTime = &t
					break
				}
			}
			fvgs = append(fvgs, FVG{
				Direction: DirectionBullish,
				Top:       top,
				Bottom:    bottom,
				StartTime: curr.OpenTime,
				EndTime:   endTime,
				Mitigated: mitigated,
			})
		} else if prev.Low > next.High {
			top := prev.Low
			bottom := next.High
			mitigated := false
			var endTime *time.Time
			for j := i + 2; j < n; j++ {
				if candles[j].High >= top {
					mitigated = true
					t := candles[j].OpenTime
					endTime = &t
					break
				}
			}
			fvgs = append(fvgs, FVG{
				Direction: DirectionBearish,
				Top:       top,
				Bottom:    bottom,
				StartTime: curr.OpenTime,
				EndTime:   endTime,
				Mitigated: mitigated,
			})
		}
	}

	return fvgs
}

func detectOrderBlocks(candles []models.Candle, events []StructureEvent) []OrderBlock {
	n := len(candles)
	if n == 0 || len(events) == 0 {
		return []OrderBlock{}
	}

	const maxLookbackBars = 30
	seen := make(map[int]struct{})
	obs := make([]OrderBlock, 0)

	for _, ev := range events {
		if ev.Type != StructureBOS {
			continue
		}
		start := ev.Index - maxLookbackBars
		if start < 0 {
			start = 0
		}

		obIdx := -1
		for k := ev.Index - 1; k >= start; k-- {
			c := candles[k]
			if ev.Direction == DirectionBullish && c.Close < c.Open {
				obIdx = k
				break
			}
			if ev.Direction == DirectionBearish && c.Close > c.Open {
				obIdx = k
				break
			}
		}
		if obIdx < 0 {
			continue
		}
		if _, dup := seen[obIdx]; dup {
			continue
		}
		seen[obIdx] = struct{}{}

		obCandle := candles[obIdx]
		mitigated := false
		var endTime *time.Time
		for j := ev.Index + 1; j < n; j++ {
			if ev.Direction == DirectionBullish && candles[j].Low <= obCandle.High {
				mitigated = true
				t := candles[j].OpenTime
				endTime = &t
				break
			}
			if ev.Direction == DirectionBearish && candles[j].High >= obCandle.Low {
				mitigated = true
				t := candles[j].OpenTime
				endTime = &t
				break
			}
		}

		obs = append(obs, OrderBlock{
			Top:       obCandle.High,
			Bottom:    obCandle.Low,
			StartTime: obCandle.OpenTime,
			EndTime:   endTime,
			Direction: ev.Direction,
			Mitigated: mitigated,
		})
	}

	return obs
}

func detectLiquidity(candles []models.Candle, swings []Swing, atr, atrMult float64, maxLevels int) []LiquidityLevel {
	if len(candles) == 0 || len(swings) == 0 {
		return []LiquidityLevel{}
	}

	tol := atr * atrMult
	if tol <= 0 {
		tol = candles[len(candles)-1].Close * 0.001
	}

	var highs, lows []Swing
	for _, s := range swings {
		if s.Type == SwingHigh {
			highs = append(highs, s)
		} else {
			lows = append(lows, s)
		}
	}

	levels := make([]LiquidityLevel, 0)
	levels = append(levels, clusterLiquidity(candles, highs, LiquidityEQH, tol)...)
	levels = append(levels, clusterLiquidity(candles, lows, LiquidityEQL, tol)...)

	sort.Slice(levels, func(i, j int) bool {
		if levels[i].Swept != levels[j].Swept {
			return !levels[i].Swept
		}
		if levels[i].Touches != levels[j].Touches {
			return levels[i].Touches > levels[j].Touches
		}
		ti := levels[i].Times[len(levels[i].Times)-1]
		tj := levels[j].Times[len(levels[j].Times)-1]
		return ti.After(tj)
	})

	if len(levels) > maxLevels {
		levels = levels[:maxLevels]
	}
	return levels
}

func clusterLiquidity(candles []models.Candle, swings []Swing, kind LiquidityType, tol float64) []LiquidityLevel {
	if len(swings) < 2 {
		return nil
	}

	type cluster struct {
		sum     float64
		minP    float64
		maxP    float64
		members []Swing
	}
	var clusters []cluster
	for _, s := range swings {
		placed := false
		for idx := range clusters {
			mean := clusters[idx].sum / float64(len(clusters[idx].members))
			if math.Abs(s.Price-mean) <= tol {
				clusters[idx].sum += s.Price
				if s.Price < clusters[idx].minP {
					clusters[idx].minP = s.Price
				}
				if s.Price > clusters[idx].maxP {
					clusters[idx].maxP = s.Price
				}
				clusters[idx].members = append(clusters[idx].members, s)
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, cluster{
				sum:     s.Price,
				minP:    s.Price,
				maxP:    s.Price,
				members: []Swing{s},
			})
		}
	}

	out := make([]LiquidityLevel, 0)
	for _, cl := range clusters {
		if len(cl.members) < 2 {
			continue
		}
		times := make([]time.Time, len(cl.members))
		lastIdx := 0
		for i, m := range cl.members {
			times[i] = m.Time
			if m.Index > lastIdx {
				lastIdx = m.Index
			}
		}
		levelPrice := cl.maxP
		if kind == LiquidityEQL {
			levelPrice = cl.minP
		}
		swept := false
		for j := lastIdx + 1; j < len(candles); j++ {
			if kind == LiquidityEQH && candles[j].High > levelPrice {
				swept = true
				break
			}
			if kind == LiquidityEQL && candles[j].Low < levelPrice {
				swept = true
				break
			}
		}
		out = append(out, LiquidityLevel{
			Type:    kind,
			Price:   levelPrice,
			Touches: len(cl.members),
			Times:   times,
			Swept:   swept,
		})
	}
	return out
}

func detectSRZones(candles []models.Candle, swings []Swing, atr, atrMult float64, maxZones int) []SRZone {
	if len(candles) == 0 || len(swings) == 0 {
		return []SRZone{}
	}

	tol := atr * atrMult
	lastClose := candles[len(candles)-1].Close
	if tol <= 0 {
		tol = lastClose * 0.002
	}

	type cluster struct {
		sum       float64
		top       float64
		bottom    float64
		touches   int
		lastTouch time.Time
	}
	var clusters []cluster

	for _, s := range swings {
		placed := false
		for i := range clusters {
			mean := clusters[i].sum / float64(clusters[i].touches)
			if math.Abs(s.Price-mean) <= tol {
				clusters[i].sum += s.Price
				clusters[i].touches++
				if s.Price > clusters[i].top {
					clusters[i].top = s.Price
				}
				if s.Price < clusters[i].bottom {
					clusters[i].bottom = s.Price
				}
				if s.Time.After(clusters[i].lastTouch) {
					clusters[i].lastTouch = s.Time
				}
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, cluster{
				sum:       s.Price,
				top:       s.Price,
				bottom:    s.Price,
				touches:   1,
				lastTouch: s.Time,
			})
		}
	}

	sort.Slice(clusters, func(i, j int) bool {
		if clusters[i].touches != clusters[j].touches {
			return clusters[i].touches > clusters[j].touches
		}
		return clusters[i].lastTouch.After(clusters[j].lastTouch)
	})

	if len(clusters) > maxZones {
		clusters = clusters[:maxZones]
	}

	zones := make([]SRZone, 0, len(clusters))
	for _, cl := range clusters {
		price := cl.sum / float64(cl.touches)
		kind := "support"
		if price >= lastClose {
			kind = "resistance"
		}
		zones = append(zones, SRZone{
			Kind:      kind,
			Price:     price,
			Top:       cl.top,
			Bottom:    cl.bottom,
			Touches:   cl.touches,
			LastTouch: cl.lastTouch,
		})
	}

	return zones
}

func detectSessionLevels(candles []models.Candle, timeframe string) SessionLevels {
	var levels SessionLevels
	if len(candles) == 0 {
		return levels
	}
	if timeframe == "1w" || timeframe == "1mo" {
		return levels
	}

	// Group candles by UTC date in chronological order to get Previous Trading Day High/Low.
	type dayAgg struct {
		date string
		high float64
		low  float64
	}
	days := make([]dayAgg, 0)
	dayIdx := make(map[string]int)

	for _, c := range candles {
		d := c.OpenTime.UTC().Format("2006-01-02")
		idx, ok := dayIdx[d]
		if !ok {
			dayIdx[d] = len(days)
			days = append(days, dayAgg{date: d, high: c.High, low: c.Low})
			continue
		}
		if c.High > days[idx].high {
			days[idx].high = c.High
		}
		if c.Low < days[idx].low {
			days[idx].low = c.Low
		}
	}

	if len(days) >= 2 {
		prev := days[len(days)-2]
		pdh := prev.high
		pdl := prev.low
		levels.PDH = &pdh
		levels.PDL = &pdl
		levels.PrevDate = prev.date
	}

	if isIntradayTimeframe(timeframe) {
		levels.London = latestSessionWindow(candles, "London", 7, 16)
		levels.NewYork = latestSessionWindow(candles, "New York", 12, 21)
	}

	return levels
}

func isIntradayTimeframe(tf string) bool {
	switch tf {
	case "1m", "5m", "15m", "30m", "1h", "4h":
		return true
	default:
		return false
	}
}

func latestSessionWindow(candles []models.Candle, label string, startHourUTC, endHourUTC int) *PriceRangeLevel {
	var targetDay string
	var out *PriceRangeLevel

	for i := len(candles) - 1; i >= 0; i-- {
		t := candles[i].OpenTime.UTC()
		h := t.Hour()
		if h < startHourUTC || h >= endHourUTC {
			continue
		}
		day := t.Format("2006-01-02")
		if targetDay == "" {
			targetDay = day
			out = &PriceRangeLevel{
				Label:     label,
				High:      candles[i].High,
				Low:       candles[i].Low,
				StartTime: t,
				EndTime:   t,
			}
			continue
		}
		if day != targetDay {
			break
		}
		if candles[i].High > out.High {
			out.High = candles[i].High
		}
		if candles[i].Low < out.Low {
			out.Low = candles[i].Low
		}
		if t.Before(out.StartTime) {
			out.StartTime = t
		}
		if t.After(out.EndTime) {
			out.EndTime = t
		}
	}
	return out
}
