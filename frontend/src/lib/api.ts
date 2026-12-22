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
  expiresAt?: string;
  resolvedAt?: string;
};

export type ConfidenceBreakdown = {
  total: number;
  htfAlignment: number;
  regimeMatch: number;
  priceAction: number;
  volumeAndFunding: number;
};

export type PredictionAuditDetails = {
  reasons: string[];
  signalTime?: string;
  blockedBy?: string;
  htfBias?: string;
  volumeZScore?: number;
  fundingRate?: number;
  confidenceBreakdown?: ConfidenceBreakdown;
};

export function normalizeConfidencePct(raw: number): number {
  if (!Number.isFinite(raw) || raw <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round(raw)));
}

export function parsePredictionAudit(reasonJson: string): PredictionAuditDetails {
  if (!reasonJson) return { reasons: [] };
  try {
    const parsed = JSON.parse(reasonJson) as Partial<PredictionAuditDetails>;
    return {
      reasons: Array.isArray(parsed.reasons) ? parsed.reasons : [],
      signalTime: typeof parsed.signalTime === "string" ? parsed.signalTime : undefined,
      blockedBy: typeof parsed.blockedBy === "string" && parsed.blockedBy.trim() ? parsed.blockedBy : undefined,
      htfBias: typeof parsed.htfBias === "string" ? parsed.htfBias : undefined,
      volumeZScore: typeof parsed.volumeZScore === "number" ? parsed.volumeZScore : undefined,
      fundingRate: typeof parsed.fundingRate === "number" ? parsed.fundingRate : undefined,
      confidenceBreakdown: parsed.confidenceBreakdown,
    };
  } catch {
    return { reasons: [] };
  }
}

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

function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>(path, signal ? { signal } : undefined);
}

function postJSON<T>(path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: body !== undefined ? JSON.stringify(body) : undefined,
    ...(signal ? { signal } : {}),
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

export function fetchBotStatus(signal?: AbortSignal) {
  return getJSON<BotStatus>("/api/bot/status", signal);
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

export function fetchBotPredictions(
  limit = 100,
  symbol?: string,
  timeframe?: string,
  status?: string,
  signal?: AbortSignal
) {
  const params = new URLSearchParams({ limit: String(limit) });
  if (symbol) params.set("symbol", symbol);
  if (timeframe) params.set("timeframe", timeframe);
  if (status) params.set("status", status);
  return getJSON<{ predictions: PredictionItem[] }>(
    `/api/bot/predictions?${params.toString()}`,
    signal
  );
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

export function fetchBotStrategyStats(signal?: AbortSignal) {
  return getJSON<{ stats: StrategyStatItem[] }>("/api/bot/strategy-stats", signal);
}

export type MarketRegime = "TRENDING_UP" | "TRENDING_DOWN" | "RANGING" | "HIGH_VOLATILITY";

export type StrategyCategory = "technical" | "fundamental" | "quantitative" | "onchain";

export type VoteSignal = "LONG" | "SHORT" | "NEUTRAL";

export type DecisionSignal = "LONG" | "SHORT" | "NO_TRADE";

export type StrategyTrustStatus = "TRUSTED" | "DISABLED";

export type RegimeResult = {
  regime: MarketRegime;
  adx: number;
  plusDi: number;
  minusDi: number;
  ema50: number;
  ema200: number;
  ema50Slope: number;
  atr: number;
  atrPercentile: number;
};

export type StrategyVote = {
  strategyId: string;
  name: string;
  nameFa: string;
  category: StrategyCategory;
  descriptionFa: string;
  allowedRegimes: MarketRegime[];
  regimeAllowed: boolean;
  signal: VoteSignal;
  confidence: number;
  entry: number;
  stopLoss: number;
  takeProfit: number;
  expectedRR: number;
  reasonFa: string;
};

export type VoteConsensus = {
  signal: VoteSignal;
  longVotes: number;
  shortVotes: number;
  neutralVotes: number;
  totalVotes: number;
  averageConfidence: number;
  summaryFa: string;
};

export type SnapshotSummary = {
  capturedAt: string;
  candleCount: number;
  latestOpenTime?: string;
  latestClose?: number;
  htfTimeframe?: string;
  htfCandleCount: number;
  orderBookImbalance?: number;
  spreadBps?: number;
  fundingRate?: number;
  openInterest?: number;
  macroEventsCount: number;
  metrics?: {
    marketCap?: number;
    ath?: number;
    athChangePercentage?: number;
    atl?: number;
  };
  sourceErrors?: Record<string, string>;
};

export type AnalyzeResponse = {
  symbol: SymbolInfo;
  timeframe: string;
  regime: RegimeResult;
  priceActionBias: PriceActionDirection;
  snapshot: SnapshotSummary;
  consensus: VoteConsensus;
  votes: StrategyVote[];
  categories: Record<StrategyCategory, StrategyVote[]>;
};

export function fetchAnalyze(symbol: string, timeframe = "1h", signal?: AbortSignal) {
  const params = new URLSearchParams({ symbol, timeframe });
  return getJSON<AnalyzeResponse>(`/api/analyze?${params.toString()}`, signal);
}

export type WindowMetrics = {
  sampleSize: number;
  winCount: number;
  lossCount: number;
  winRate: number;
  avgWinR: number;
  avgLossR: number;
  expectancyR: number;
  profitFactor: number;
  sharpeRatio: number;
  maxDrawdownPct: number;
  maxDrawdownR: number;
  netReturnPct: number;
};

export type MonteCarloSummary = {
  iterations: number;
  p95MaxDrawdownPct: number;
  p50MaxDrawdownPct: number;
  p5NetReturnPct: number;
  p50NetReturnPct: number;
  profitableRunPct: number;
};

export type ApprovalGateResult = {
  minSharpe: number;
  minProfitFactor: number;
  minSampleSize: number;
  maxMonteCarloP95Dd: number;
  passedSharpe: boolean;
  passedProfitFactor: boolean;
  passedSampleSize: boolean;
  passedMonteCarloDd: boolean;
};

export type ExplainFA = {
  summary: string;
  sharpe: string;
  profitFactor: string;
  expectancy: string;
  monteCarlo: string;
  verdict: string;
};

export type ValidationResult = {
  runId?: number;
  symbol: SymbolInfo;
  timeframe: string;
  strategyId: string;
  strategyName: string;
  strategyNameFa: string;
  category: string;
  requiresLiveTelemetry?: boolean;
  status?: "APPROVED" | "REJECTED" | "LIVE_PAPER_REQUIRED";
  candleCount: number;
  foldsCount: number;
  inSample: WindowMetrics;
  outOfSample: WindowMetrics;
  monteCarlo: MonteCarloSummary;
  gate: ApprovalGateResult;
  approved: boolean;
  rejectionReasonFa: string;
  explanationFa?: string;
  explainFa: ExplainFA;
  createdAt: string;
};

export type ValidateRequest = {
  symbol: string;
  timeframe?: string;
  strategyId?: string;
  folds?: number;
};

export type ValidateResponse = {
  symbol: SymbolInfo;
  timeframe: string;
  candleCount: number;
  approvedCount: number;
  results: ValidationResult[];
};

export type ValidationRunView = {
  id: number;
  symbolId: number;
  exchangePair?: string;
  timeframe: string;
  strategyId: string;
  folds: number;
  oosSampleSize: number;
  oosSharpe: number;
  oosProfitFactor: number;
  oosExpectancyR: number;
  oosWinRate: number;
  oosNetReturnPct: number;
  oosMaxDrawdownPct: number;
  monteCarloRuns: number;
  monteCarloP95Drawdown: number;
  monteCarloP5Return: number;
  approved: boolean;
  rejectionReasonFa: string;
  createdAt: string;
  result?: ValidationResult;
};

export function runValidation(req: ValidateRequest, signal?: AbortSignal) {
  return postJSON<ValidateResponse>("/api/validate", req, signal);
}

export function fetchValidationRuns(
  params?: {
    symbol?: string;
    timeframe?: string;
    strategyId?: string;
    limit?: number;
  },
  signal?: AbortSignal
) {
  const qs = new URLSearchParams();
  if (params?.symbol) qs.set("symbol", params.symbol);
  if (params?.timeframe) qs.set("timeframe", params.timeframe);
  if (params?.strategyId) qs.set("strategyId", params.strategyId);
  if (params?.limit) qs.set("limit", String(params.limit));
  const suffix = qs.toString();
  return getJSON<{ runs: ValidationRunView[] }>(
    `/api/validation/runs${suffix ? `?${suffix}` : ""}`,
    signal
  );
}

export type StrategyDecision = {
  strategyId: string;
  name: string;
  nameFa: string;
  category: StrategyCategory;
  descriptionFa: string;
  status: StrategyTrustStatus;
  provisional?: boolean;
  livePaperRequired?: boolean;
  vote: VoteSignal;
  rawConfidence: number;
  weight: number;
  regimeMatched: boolean;
  statisticallyApproved: boolean;
  oosSharpe: number;
  oosProfitFactor: number;
  monteCarloP95Drawdown: number;
  rollingSampleSize: number;
  rollingExpectancyR: number;
  entry?: number;
  stopLoss?: number;
  takeProfit?: number;
  expectedRR?: number;
  strategyReasonFa: string;
  reasonFa: string;
};

export type ConsensusDecision = {
  symbol: SymbolInfo;
  timeframe: string;
  regime: RegimeResult;
  regimeGroup: string;
  priceActionBias: PriceActionDirection;
  decision: DecisionSignal;
  confidence: number;
  entry?: number;
  stopLoss?: number;
  takeProfit?: number;
  expectedRR?: number;
  longWeight: number;
  shortWeight: number;
  trustedCount: number;
  disabledCount: number;
  trustedStrategies: string[];
  disabledStrategies: string[];
  winningStrategyId?: string;
  reasonFa: string;
  strategies: StrategyDecision[];
  votes: StrategyVote[];
  categories: Record<StrategyCategory, StrategyVote[]>;
  evaluatedAt: string;
};

export function fetchMetaDecision(symbol: string, timeframe = "1h", signal?: AbortSignal) {
  const params = new URLSearchParams({ symbol, timeframe });
  return getJSON<ConsensusDecision>(`/api/meta/decision?${params.toString()}`, signal);
}

export type EdgeBucket = {
  key: string;
  sampleSize: number;
  wins: number;
  losses: number;
  winRate: number;
  avgWinR: number;
  avgLossR: number;
  expectancyR: number;
  totalPnlR: number;
  totalPnl: number;
  profitFactor: number;
};

export type EdgeBreakdownResponse = {
  symbol?: string;
  totalSamples: number;
  overall: EdgeBucket;
  bySession: EdgeBucket[];
  byRegime: EdgeBucket[];
  byStrategy: EdgeBucket[];
};

export type StrategyLifecycleEvent = {
  id: number;
  symbolId: number;
  exchangePair?: string;
  timeframe: string;
  strategyId: string;
  regime: string;
  fromState: string;
  toState: "PROVISIONAL" | "ACTIVE" | "QUARANTINED" | string;
  reason: string;
  expectancyR: number;
  drawdownPct: number;
  mcP95DdPct: number;
  sampleSize: number;
  createdAt: string;
};

export function fetchEdgeBreakdown(symbol?: string, signal?: AbortSignal) {
  const qs = new URLSearchParams();
  if (symbol && symbol.trim()) qs.set("symbol", symbol.trim());
  const suffix = qs.toString();
  return getJSON<EdgeBreakdownResponse>(
    `/api/analytics/edge-breakdown${suffix ? `?${suffix}` : ""}`,
    signal
  );
}

export function fetchLifecycleEvents(
  limit = 40,
  symbol?: string,
  timeframe?: string,
  strategyId?: string,
  signal?: AbortSignal
) {
  const qs = new URLSearchParams({ limit: String(limit) });
  if (symbol && symbol.trim()) qs.set("symbol", symbol.trim());
  if (timeframe && timeframe.trim()) qs.set("timeframe", timeframe.trim());
  if (strategyId && strategyId.trim()) qs.set("strategyId", strategyId.trim());
  return getJSON<{ events: StrategyLifecycleEvent[] }>(
    `/api/bot/lifecycle-events?${qs.toString()}`,
    signal
  );
}

export function exportFeaturesCSVURL(symbol?: string): string {
  const qs = new URLSearchParams();
  if (symbol && symbol.trim()) qs.set("symbol", symbol.trim());
  const suffix = qs.toString();
  return `${API_BASE}/api/analytics/export-features.csv${suffix ? `?${suffix}` : ""}`;
}
