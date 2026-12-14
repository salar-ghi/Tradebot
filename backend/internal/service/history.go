package service

import (
	"context"
	"fmt"
	"strings"

	"tradebot/internal/db"
	"tradebot/internal/market"
	"tradebot/internal/models"
)

type HistoryService struct {
	store  *db.Store
	market *market.Client
}

func NewHistoryService(store *db.Store, marketClient *market.Client) *HistoryService {
	return &HistoryService{store: store, market: marketClient}
}

func (s *HistoryService) GetOrDownload(ctx context.Context, query, timeframe string, forceRefresh bool) (*models.HistoryResponse, error) {
	timeframe = strings.TrimSpace(strings.ToLower(timeframe))
	if timeframe == "" {
		timeframe = "1d"
	}
	if !market.IsSupportedTimeframe(timeframe) {
		return nil, fmt.Errorf("unsupported timeframe %q; supported: %s", timeframe, strings.Join(market.SupportedTimeframes, ", "))
	}

	pair, display, asset, ok := market.ResolvePair(query)
	if !ok {
		return nil, fmt.Errorf("could not resolve symbol %q", query)
	}

	valid, err := s.market.ValidatePair(ctx, pair)
	if err != nil {
		return nil, fmt.Errorf("validate pair: %w", err)
	}
	if !valid {
		return nil, fmt.Errorf("symbol %q (%s) is not available on Binance", query, pair)
	}

	sym, err := s.store.UpsertSymbol(ctx, models.Symbol{
		QueryName:    market.NormalizeQuery(query),
		DisplayName:  display,
		ExchangePair: pair,
		AssetClass:   asset,
	})
	if err != nil {
		return nil, fmt.Errorf("upsert symbol: %w", err)
	}

	if !forceRefresh {
		count, err := s.store.CountCandles(ctx, sym.ID, timeframe)
		if err != nil {
			return nil, err
		}
		if count > 0 {
			candles, err := s.store.GetCandles(ctx, sym.ID, timeframe)
			if err != nil {
				return nil, err
			}
			meta, _ := s.store.GetDatasetMeta(ctx, sym.ID, timeframe)
			return &models.HistoryResponse{
				Symbol:      sym,
				Timeframe:   timeframe,
				Source:      "cache",
				CandleCount: len(candles),
				Candles:     candles,
				Meta:        meta,
			}, nil
		}
	}

	candles, err := s.market.FetchHistory(ctx, pair, timeframe)
	if err != nil {
		return nil, fmt.Errorf("download history: %w", err)
	}
	if len(candles) == 0 {
		return nil, fmt.Errorf("no candles returned for %s %s", pair, timeframe)
	}

	if err := s.store.ReplaceCandles(ctx, sym.ID, timeframe, candles, "binance"); err != nil {
		return nil, fmt.Errorf("persist candles: %w", err)
	}

	meta, _ := s.store.GetDatasetMeta(ctx, sym.ID, timeframe)
	return &models.HistoryResponse{
		Symbol:      sym,
		Timeframe:   timeframe,
		Source:      "download",
		CandleCount: len(candles),
		Candles:     candles,
		Meta:        meta,
	}, nil
}

func (s *HistoryService) ListCached(ctx context.Context) ([]models.SymbolSummary, error) {
	return s.store.ListCachedSymbols(ctx)
}

func (s *HistoryService) Search(query string) []models.SearchResult {
	return s.market.SearchSuggestions(query)
}

func (s *HistoryService) Timeframes() []string {
	return market.SupportedTimeframes
}
