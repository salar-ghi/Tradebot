package market

import (
	"strings"

	"tradebot/internal/models"
)

const (
	SourceBinance = "binance"
	SourceYahoo   = "yahoo"
)

type Instrument struct {
	Keys        []string
	DisplayName string
	Pair        string
	AssetClass  models.AssetClass
	Source      string
}

type Resolved struct {
	QueryName    string
	DisplayName  string
	ExchangePair string
	AssetClass   models.AssetClass
	Source       string
}

var catalog = []Instrument{
	{Keys: []string{"solana", "sol", "سولانا"}, DisplayName: "سولانا", Pair: "SOLUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"bitcoin", "btc", "بیتکوین"}, DisplayName: "بیت‌کوین", Pair: "BTCUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"ethereum", "eth", "اتریوم"}, DisplayName: "اتریوم", Pair: "ETHUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"ripple", "xrp", "ریپل"}, DisplayName: "ریپل", Pair: "XRPUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"dogecoin", "doge", "دوج"}, DisplayName: "دوج‌کوین", Pair: "DOGEUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"cardano", "ada", "کاردانو"}, DisplayName: "کاردانو", Pair: "ADAUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"bnb", "binancecoin", "بایننس"}, DisplayName: "بی‌ان‌بی", Pair: "BNBUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"avalanche", "avax", "آوالانچ"}, DisplayName: "آوالانچ", Pair: "AVAXUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"chainlink", "link", "چینلینک"}, DisplayName: "چین‌لینک", Pair: "LINKUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"litecoin", "ltc", "لایتکوین"}, DisplayName: "لایت‌کوین", Pair: "LTCUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"tron", "trx", "ترون"}, DisplayName: "ترون", Pair: "TRXUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"ton", "toncoin", "تون"}, DisplayName: "تون", Pair: "TONUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},
	{Keys: []string{"sui", "سویی"}, DisplayName: "سویی", Pair: "SUIUSDT", AssetClass: models.AssetCrypto, Source: SourceBinance},

	{Keys: []string{"gold", "xau", "xauusd", "طلا", "انس"}, DisplayName: "طلا", Pair: "GC=F", AssetClass: models.AssetForex, Source: SourceYahoo},
	{Keys: []string{"euro", "eur", "eurusd", "یورو"}, DisplayName: "یورو", Pair: "EURUSD=X", AssetClass: models.AssetForex, Source: SourceYahoo},
	{Keys: []string{"pound", "gbp", "gbpusd", "پوند"}, DisplayName: "پوند", Pair: "GBPUSD=X", AssetClass: models.AssetForex, Source: SourceYahoo},
	{Keys: []string{"yen", "usdjpy", "jpy", "ین"}, DisplayName: "ین ژاپن", Pair: "USDJPY=X", AssetClass: models.AssetForex, Source: SourceYahoo},
	{Keys: []string{"silver", "xag", "xagusd", "نقره"}, DisplayName: "نقره", Pair: "SI=F", AssetClass: models.AssetForex, Source: SourceYahoo},
	{Keys: []string{"oil", "wti", "crude", "نفت"}, DisplayName: "نفت", Pair: "CL=F", AssetClass: models.AssetForex, Source: SourceYahoo},
}

func NormalizeQuery(q string) string {
	q = strings.TrimSpace(strings.ToLower(q))
	q = strings.ReplaceAll(q, "\u200c", "")
	q = strings.ReplaceAll(q, " ", "")
	q = strings.ReplaceAll(q, "-", "")
	q = strings.ReplaceAll(q, "_", "")
	q = strings.ReplaceAll(q, "/", "")
	return q
}

func CanonicalTimeframe(tf string) (string, bool) {
	raw := strings.TrimSpace(tf)
	switch raw {
	case "1M", "1mo", "1MO", "1Mo", "1month", "monthly":
		return "1mo", true
	}
	switch strings.ToLower(raw) {
	case "1m", "5m", "15m", "30m", "1h", "4h", "1d", "1w":
		return strings.ToLower(raw), true
	case "1mo", "1month", "monthly":
		return "1mo", true
	default:
		return "", false
	}
}

func Resolve(query string) (Resolved, bool) {
	n := NormalizeQuery(query)
	if n == "" {
		return Resolved{}, false
	}
	for _, inst := range catalog {
		for _, key := range inst.Keys {
			if NormalizeQuery(key) == n {
				return Resolved{
					QueryName:    n,
					DisplayName:  inst.DisplayName,
					ExchangePair: inst.Pair,
					AssetClass:   inst.AssetClass,
					Source:       inst.Source,
				}, true
			}
		}
		if NormalizeQuery(inst.Pair) == n || NormalizeQuery(inst.DisplayName) == n {
			return Resolved{
				QueryName:    NormalizeQuery(inst.Keys[0]),
				DisplayName:  inst.DisplayName,
				ExchangePair: inst.Pair,
				AssetClass:   inst.AssetClass,
				Source:       inst.Source,
			}, true
		}
	}

	upper := strings.ToUpper(n)
	if strings.HasSuffix(upper, "=X") || strings.HasSuffix(upper, "=F") {
		base := strings.TrimSuffix(strings.TrimSuffix(upper, "=X"), "=F")
		if base != "" {
			return Resolved{
				QueryName:    n,
				DisplayName:  upper,
				ExchangePair: upper,
				AssetClass:   models.AssetForex,
				Source:       SourceYahoo,
			}, true
		}
		return Resolved{}, false
	}
	if strings.HasSuffix(upper, "USDT") || strings.HasSuffix(upper, "USDC") {
		base := strings.TrimSuffix(strings.TrimSuffix(upper, "USDT"), "USDC")
		if base != "" && isASCIIAlnum(base) {
			return Resolved{
				QueryName:    n,
				DisplayName:  base,
				ExchangePair: upper,
				AssetClass:   models.AssetCrypto,
				Source:       SourceBinance,
			}, true
		}
		return Resolved{}, false
	}
	if len(upper) >= 2 && len(upper) <= 10 && isASCIIAlnum(upper) {
		return Resolved{
			QueryName:    n,
			DisplayName:  upper,
			ExchangePair: upper + "USDT",
			AssetClass:   models.AssetCrypto,
			Source:       SourceBinance,
		}, true
	}
	return Resolved{}, false
}

func isASCIIAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isUpper := c >= 'A' && c <= 'Z'
		if !isDigit && !isUpper {
			return false
		}
	}
	return len(s) > 0
}

func Search(query string) []models.SearchResult {
	n := NormalizeQuery(query)
	out := make([]models.SearchResult, 0)
	seen := map[string]struct{}{}
	add := func(inst Instrument) {
		if _, ok := seen[inst.Pair]; ok {
			return
		}
		seen[inst.Pair] = struct{}{}
		out = append(out, models.SearchResult{
			QueryName:    NormalizeQuery(inst.Keys[0]),
			DisplayName:  inst.DisplayName,
			ExchangePair: inst.Pair,
			AssetClass:   inst.AssetClass,
		})
	}

	if n == "" {
		for _, inst := range catalog {
			add(inst)
			if len(out) >= 12 {
				break
			}
		}
		return out
	}

	for _, inst := range catalog {
		matched := strings.Contains(NormalizeQuery(inst.DisplayName), n) || strings.Contains(strings.ToLower(inst.Pair), n)
		if !matched {
			for _, key := range inst.Keys {
				if strings.Contains(NormalizeQuery(key), n) {
					matched = true
					break
				}
			}
		}
		if matched {
			add(inst)
		}
	}
	if res, ok := Resolve(query); ok {
		if _, exists := seen[res.ExchangePair]; !exists {
			out = append(out, models.SearchResult{
				QueryName:    res.QueryName,
				DisplayName:  res.DisplayName,
				ExchangePair: res.ExchangePair,
				AssetClass:   res.AssetClass,
			})
		}
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}
