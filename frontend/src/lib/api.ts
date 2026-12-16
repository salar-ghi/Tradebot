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

export type PriceActionDirection = "bullish" | "bearish" | "neutral";

export type SwingPoint = {
  type: "high" | "low";
  label: string;
  price: number;
  time: string;
  index: number;
};

export type StructureEvent = {
  type: "BOS" | "CHoCH";
  direction: "bullish" | "bearish";
  price: number;
  time: string;
  swingTime: string;
  index: number;
};

export type FVGZone = {
  direction: "bullish" | "bearish";
  top: number;
  bottom: number;
  startTime: string;
  endTime?: string;
  mitigated: boolean;
};

export type OrderBlockZone = {
  top: number;
  bottom: number;
  startTime: string;
  endTime?: string;
  direction: "bullish" | "bearish";
  mitigated: boolean;
};

export type LiquidityLevel = {
  type: "EQH" | "EQL";
  price: number;
  touches: number;
  times: string[];
  swept: boolean;
};

export type SRZone = {
  kind: "support" | "resistance";
  price: number;
  top: number;
  bottom: number;
  touches: number;
  lastTouch: string;
};

export type PriceRangeLevel = {
  label: string;
  high: number;
  low: number;
  startTime: string;
  endTime: string;
};

export type SessionLevels = {
  pdh?: number;
  pdl?: number;
  prevDate?: string;
  london?: PriceRangeLevel;
  newYork?: PriceRangeLevel;
};

export type BotOpenPosition = {
  tradeId: number;
  predictionId?: number;
  symbol: SymbolInfo;
  side: "LONG" | "SHORT";
  quantity: number;
  entryPrice: number;
  stopLoss: number;
  takeProfit: number;
  fees: number;
  slippage: number;
  openedAt: string;
  currentPrice?: number;
  unrealizedPnl: number;
  strategyId?: string;
  timeframe?: string;
  regime?: string;
};

export type BotDecisionLog = {
  time: string;
  symbol: string;
  timeframe: string;
  strategyId: string;
  action: string;
  reason: string;
};

export type BotStatus = {
  running: boolean;
  mode: string;
  killSwitchActive: boolean;
  equity: number;
  cashEquity: number;
  unrealizedPnl: number;
  dailyPnlPct: number;
  openPositionsCount: number;
  openPositions: BotOpenPosition[];
  watchedSymbols: string[];
  watchedTimeframes: string[];
  activeRegimes: Record<string, string>;
  lastTickAt?: string;
  lastError?: string;
  recentDecisions: BotDecisionLog[];
};

export type PredictionItem = {
  id: number;
  symbolId: number;
  exchangePair?: string;
  timeframe: string;
  strategyId: string;
  regime: string;
  direction: "LONG" | "SHORT";
  entryPrice: number;
  stopLoss: number;
  takeProfit: number;
  expectedRR: number;
  confidence: number;
  reasonJson: string;
  status: "PENDING" | "WIN" | "LOSS" | "EXPIRED";
  actualR?: number;
  mfe?: number;
  mae?: number;
  createdAt: string;
  resolvedAt?: string;
};

export type StrategyStatItem = {
  id: number;
  symbolId: number;
  exchangePair?: string;
  timeframe: string;
  strategyId: string;
  regime: string;
  sampleSize: number;
  winRate: number;
  avgWinR: number;
  avgLossR: number;
  expectancyR: number;
  profitFactor: number;
  maxDrawdownR: number;
  isEnabled: boolean;
  updatedAt: string;
};

export type PriceActionResponse = {
  symbol: SymbolInfo;
  timeframe: string;
  lookback: number;
  candleCount: number;
  onlyActive?: boolean;
  maxZones?: number;
  bias: PriceActionDirection;
  atr: number;
  swings: SwingPoint[];
  structureEvents: StructureEvent[];
  fvgs: FVGZone[];
  orderBlocks: OrderBlockZone[];
  liquidityLevels: LiquidityLevel[];
  srZones: SRZone[];
  sessionLevels: SessionLevels;
};

async function requestJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${API_BASE}${path}`, { cache: "no-store", ...init });
  const raw = await res.text().catch(() => "");

  if (!res.ok) {
    let message: string | undefined;
    if (raw) {
      try {
        const parsed = JSON.parse(raw) as { error?: unknown };
        if (typeof parsed?.error === "string" && parsed.error.trim()) {
          message = parsed.error.trim();
        }
      } catch {
        // Ignore JSON parse errors on non-JSON proxy responses (e.g., HTML 502/504).
      }
    }
    throw new Error(message ?? `خطا در ارتباط با سرور (کد ${res.status})`);
  }

  try {
    return JSON.parse(raw) as T;
  } catch {
    throw new Error("پاسخ نامعتبر از سرور دریافت شد");
  }
}

function getJSON<T>(path: string): Promise<T> {
  return requestJSON<T>(path);
}

function postJSON<T>(path: string, body?: unknown): Promise<T> {
  return requestJSON<T>(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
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

export function fetchPriceAction(
  symbol: string,
  timeframe: string,
  lookback = 500,
  onlyActive = true,
  maxZones = 3
) {
  const params = new URLSearchParams({
    symbol,
    timeframe,
    lookback: String(lookback),
    onlyActive: String(onlyActive),
    maxZones: String(maxZones),
  });
  return getJSON<PriceActionResponse>(`/api/price-action?${params.toString()}`);
}

export function fetchBotStatus() {
  return getJSON<BotStatus>("/api/bot/status");
}

export function startBot(opts?: { symbols?: string[]; timeframes?: string[] }) {
  return postJSON<BotStatus>("/api/bot/start", opts ?? {});
}

export function stopBot() {
  return postJSON<BotStatus>("/api/bot/stop", {});
}

export function triggerKillSwitch() {
  return postJSON<{ status: BotStatus; closedPositions: number }>("/api/bot/kill-switch", {});
}

export function fetchBotPredictions(limit = 100) {
  return getJSON<{ predictions: PredictionItem[] }>(`/api/bot/predictions?limit=${limit}`);
}

export type LiveCandleEvent = {
  symbol: string;
  timeframe: string;
  openTime: string;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
  isClosed: boolean;
};

export function streamURL(symbol: string, timeframe: string): string {
  const params = new URLSearchParams({ symbol, timeframe });
  return `${API_BASE}/api/stream?${params.toString()}`;
}

export function botStreamURL(): string {
  return `${API_BASE}/api/bot/stream`;
}

export type AssetMetricsResponse = {
  symbol: SymbolInfo;
  currency: string;
  source: string;
  cached: boolean;
  coinGeckoId?: string;
  currentPrice?: number | null;
  marketCap?: number | null;
  marketCapRank?: number | null;
  circulatingSupply?: number | null;
  ath?: number | null;
  athChangePercentage?: number | null;
  athDate?: string | null;
  atl?: number | null;
  atlChangePercentage?: number | null;
  atlDate?: string | null;
  datasetHigh?: number | null;
  datasetLow?: number | null;
  datasetCandleCount: number;
  fetchedAt?: string | null;
  metricsWarning?: string;
};

export function fetchMetrics(symbol: string) {
  const params = new URLSearchParams({ symbol });
  return getJSON<AssetMetricsResponse>(`/api/metrics?${params.toString()}`);
}

export function fetchBotStrategyStats() {
  return getJSON<{ stats: StrategyStatItem[] }>("/api/bot/strategy-stats");
}
