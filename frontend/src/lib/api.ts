const API_BASE = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";

export type AssetClass = "crypto" | "forex";

export type Candle = {
  openTime: string;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
  timeframe: string;
};

export type SymbolInfo = {
  id: number;
  queryName: string;
  displayName: string;
  exchangePair: string;
  assetClass: AssetClass;
  createdAt: string;
};

export type HistoryResponse = {
  symbol: SymbolInfo;
  timeframe: string;
  source: "cache" | "download";
  candleCount: number;
  candles: Candle[];
  meta?: {
    candleCount: number;
    firstOpenTime?: string;
    lastOpenTime?: string;
    source: string;
    fetchedAt: string;
  };
};

export type SearchResult = {
  queryName: string;
  displayName: string;
  exchangePair: string;
  assetClass: AssetClass;
};

export type SymbolSummary = {
  symbol: SymbolInfo;
  cachedTimeframes: string[];
};

async function getJSON<T>(path: string): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, { cache: "no-store" });
  const data = await res.json();
  if (!res.ok) {
    throw new Error(data?.error ?? `Request failed (${res.status})`);
  }
  return data as T;
}

export function fetchHistory(symbol: string, timeframe: string, force = false) {
  const params = new URLSearchParams({
    symbol,
    timeframe,
    ...(force ? { force: "true" } : {}),
  });
  return getJSON<HistoryResponse>(`/api/history?${params.toString()}`);
}

export function fetchTimeframes() {
  return getJSON<{ timeframes: string[] }>("/api/timeframes");
}

export function searchSymbols(q: string) {
  const params = new URLSearchParams({ q });
  return getJSON<{ results: SearchResult[] }>(`/api/search?${params.toString()}`);
}

export function fetchCachedSymbols() {
  return getJSON<{ symbols: SymbolSummary[] }>("/api/symbols");
}
