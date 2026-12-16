"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  BookOpen,
  Database,
  Download,
  Loader2,
  Maximize2,
  Minimize2,
  PanelLeftClose,
  PanelLeftOpen,
  RefreshCw,
  Search,
  Target,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  CandleChart,
  DEFAULT_PA_LAYERS,
  type PriceActionLayers,
} from "@/components/candle-chart";
import {
  ConceptsGuideModal,
  type GuideCategoryKey,
} from "@/components/concepts-guide";
import {
  fetchBotPredictions,
  fetchCachedSymbols,
  fetchHistory,
  fetchMetrics,
  fetchPriceAction,
  fetchTimeframes,
  normalizeConfidencePct,
  parsePredictionAudit,
  searchSymbols,
  type AssetMetricsResponse,
  type HistoryResponse,
  type LiveCandleEvent,
  type PredictionItem,
  type PriceActionResponse,
  type SearchResult,
  type SymbolSummary,
} from "@/lib/api";

const FALLBACK_TIMEFRAMES = ["1m", "5m", "15m", "30m", "1h", "4h", "1d", "1w", "1mo"];

const PA_LAYER_ITEMS: Array<{ key: keyof PriceActionLayers; label: string; dotClass: string }> = [
  { key: "structure", label: "ساختار (BOS/CHoCH)", dotClass: "bg-emerald-400" },
  { key: "zones", label: "نواحی FVG / OB", dotClass: "bg-sky-400" },
  { key: "sr", label: "حمایت و مقاومت", dotClass: "bg-rose-400" },
  { key: "liquidity", label: "نقدینگی (EQH/EQL)", dotClass: "bg-amber-400" },
];

function formatPrice(value: number): string {
  return value.toLocaleString("en-US", { maximumFractionDigits: 8 });
}

function formatCompactUSD(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return "N/A";
  const abs = Math.abs(value);
  if (abs >= 1e12) return `$${(value / 1e12).toFixed(2)}T`;
  if (abs >= 1e9) return `$${(value / 1e9).toFixed(1)}B`;
  if (abs >= 1e6) return `$${(value / 1e6).toFixed(1)}M`;
  if (abs >= 1e3) return `$${(value / 1e3).toFixed(1)}K`;
  return `$${value.toLocaleString("en-US", { maximumFractionDigits: 2 })}`;
}

function formatSignedPct(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return "—";
  const sign = value > 0 ? "+" : "";
  return `${sign}${value.toFixed(1)}%`;
}

function getDefaultChartHeight(): number {
  if (typeof window === "undefined") return 640;
  return Math.max(620, Math.min(920, Math.round(window.innerHeight * 0.72)));
}

function localizeError(err: unknown): string {
  if (!(err instanceof Error)) {
    return "خطا در بارگذاری تاریخچه بازار";
  }
  const msg = err.message.trim();
  const lower = msg.toLowerCase();

  if (lower.includes("failed to fetch") || lower.includes("networkerror") || lower.includes("load failed")) {
    return "امکان برقراری ارتباط با سرور API وجود ندارد. از فعال بودن بک‌اند اطمینان حاصل کنید.";
  }
  if (lower.includes("symbol is required")) {
    return "لطفاً نام یا نماد معاملاتی را وارد کنید.";
  }
  if (lower.includes("unsupported timeframe")) {
    return "بازه زمانی انتخاب‌شده پشتیبانی نمی‌شود.";
  }
  if (lower.includes("could not resolve symbol")) {
    return "نماد واردشده قابل شناسایی نیست.";
  }
  if (lower.includes("is not available on binance")) {
    return "این نماد در صرافی بایننس یافت نشد یا در حال معامله نیست.";
  }
  if (lower.includes("not cached") || lower.includes("no cached candles")) {
    return "داده‌های این نماد و بازه زمانی هنوز در کش SQL Server ذخیره نشده است.";
  }
  if (lower.includes("database error")) {
    return "خطا در ارتباط با پایگاه داده SQL Server.";
  }
  if (
    lower.includes("upstream market error") ||
    lower.includes("binance") ||
    lower.includes("yahoo") ||
    lower.includes("no candles returned")
  ) {
    return `خطا در دریافت داده از سرویس‌دهنده بازار: ${msg}`;
  }
  return msg || "خطا در بارگذاری تاریخچه بازار";
}

type MarketTerminalProps = {
  embedded?: boolean;
  initialSymbol?: string;
  initialTimeframe?: string;
  autoLoadOnMount?: boolean;
  onSymbolLoaded?: (exchangePair: string, timeframe: string) => void;
  onOpenConceptsGuide?: (category?: GuideCategoryKey) => void;
};

export function MarketTerminal({
  embedded = false,
  initialSymbol,
  initialTimeframe,
  autoLoadOnMount = false,
  onSymbolLoaded,
  onOpenConceptsGuide,
}: MarketTerminalProps = {}) {
  const [query, setQuery] = useState(initialSymbol ?? "solana");
  const [timeframe, setTimeframe] = useState(initialTimeframe ?? "1d");
  const [timeframes, setTimeframes] = useState<string[]>(FALLBACK_TIMEFRAMES);
  const [loading, setLoading] = useState(false);
  const [paLoading, setPaLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [history, setHistory] = useState<HistoryResponse | null>(null);
  const [metrics, setMetrics] = useState<AssetMetricsResponse | null>(null);
  const [localGuideOpen, setLocalGuideOpen] = useState(false);
  const [localGuideCategory, setLocalGuideCategory] = useState<GuideCategoryKey>("price_action");

  const handleOpenGuide = useCallback(
    (category: GuideCategoryKey = "price_action") => {
      if (onOpenConceptsGuide) {
        onOpenConceptsGuide(category);
      } else {
        setLocalGuideCategory(category);
        setLocalGuideOpen(true);
      }
    },
    [onOpenConceptsGuide]
  );
  const [metricsLoading, setMetricsLoading] = useState(false);
  const [priceAction, setPriceAction] = useState<PriceActionResponse | null>(null);
  const [showPriceAction, setShowPriceAction] = useState(false);
  const [paLayers, setPaLayers] = useState<PriceActionLayers>(DEFAULT_PA_LAYERS);
  const [showPrediction, setShowPrediction] = useState(false);
  const [predictionLoading, setPredictionLoading] = useState(false);
  const [symbolPredictions, setSymbolPredictions] = useState<PredictionItem[]>([]);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [chartHeight, setChartHeight] = useState<number>(640);
  const [suggestions, setSuggestions] = useState<SearchResult[]>([]);
  const [suggestionsOpen, setSuggestionsOpen] = useState(false);
  const [highlightedIndex, setHighlightedIndex] = useState(-1);
  const [cached, setCached] = useState<SymbolSummary[]>([]);
  const [livePrice, setLivePrice] = useState<number | null>(null);
  const [liveConnected, setLiveConnected] = useState(false);
  const [priceFlash, setPriceFlash] = useState<"up" | "down" | null>(null);

  // Suppresses /api/search when query is updated programmatically after loading/selecting a symbol.
  const skipSearchRef = useRef(true);
  const searchSeqRef = useRef(0);
  const searchBoxRef = useRef<HTMLDivElement | null>(null);
  const blurTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const onSymbolLoadedRef = useRef(onSymbolLoaded);
  onSymbolLoadedRef.current = onSymbolLoaded;
  const paSeqRef = useRef(0);
  const metricsSeqRef = useRef(0);
  const predSeqRef = useRef(0);
  const hasCustomHeightRef = useRef(false);
  const showPriceActionRef = useRef(false);
  showPriceActionRef.current = showPriceAction;
  const showPredictionRef = useRef(false);
  showPredictionRef.current = showPrediction;
  const livePriceRef = useRef<number | null>(null);
  const flashTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    const syncDefaultHeight = () => {
      if (!hasCustomHeightRef.current) {
        setChartHeight(getDefaultChartHeight());
      }
    };
    syncDefaultHeight();
    window.addEventListener("resize", syncDefaultHeight);
    return () => window.removeEventListener("resize", syncDefaultHeight);
  }, []);

  useEffect(() => {
    if (!isFullscreen) return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setIsFullscreen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [isFullscreen]);

  const loadMeta = useCallback(async () => {
    try {
      const [tf, cachedRes] = await Promise.all([fetchTimeframes(), fetchCachedSymbols()]);
      setTimeframes(tf.timeframes?.length ? tf.timeframes : FALLBACK_TIMEFRAMES);
      setCached(cachedRes.symbols ?? []);
    } catch {
      // Meta endpoints are non-blocking for first paint.
    }
  }, []);

  useEffect(() => {
    void loadMeta();
  }, [loadMeta]);

  useEffect(() => {
    const onPointerDown = (e: MouseEvent) => {
      if (searchBoxRef.current && !searchBoxRef.current.contains(e.target as Node)) {
        setSuggestionsOpen(false);
        setHighlightedIndex(-1);
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      if (blurTimerRef.current) {
        clearTimeout(blurTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (skipSearchRef.current) {
      return;
    }
    const trimmed = query.trim();
    if (!trimmed) {
      setSuggestions([]);
      setSuggestionsOpen(false);
      setHighlightedIndex(-1);
      return;
    }
    const seq = ++searchSeqRef.current;
    const handle = setTimeout(async () => {
      try {
        const res = await searchSymbols(trimmed);
        if (!skipSearchRef.current && searchSeqRef.current === seq) {
          const next = res.results.slice(0, 8);
          setSuggestions(next);
          setSuggestionsOpen(next.length > 0);
          setHighlightedIndex(-1);
        }
      } catch {
        if (!skipSearchRef.current && searchSeqRef.current === seq) {
          setSuggestions([]);
          setSuggestionsOpen(false);
          setHighlightedIndex(-1);
        }
      }
    }, 250);
    return () => clearTimeout(handle);
  }, [query]);

  const runPriceAction = useCallback(async (symbol: string, tf: string) => {
    const seq = ++paSeqRef.current;
    setPaLoading(true);
    try {
      const pa = await fetchPriceAction(symbol, tf, 500, true, 3);
      if (paSeqRef.current === seq) {
        setPriceAction(pa);
        setShowPriceAction(true);
      }
    } catch (err) {
      if (paSeqRef.current === seq) {
        setError(localizeError(err));
      }
    } finally {
      if (paSeqRef.current === seq) {
        setPaLoading(false);
      }
    }
  }, []);

  const loadMetrics = useCallback(async (exchangePair: string) => {
    const seq = ++metricsSeqRef.current;
    setMetrics((prev) => (prev?.symbol.exchangePair === exchangePair ? prev : null));
    setMetricsLoading(true);
    try {
      const m = await fetchMetrics(exchangePair);
      if (metricsSeqRef.current === seq) {
        setMetrics(m);
      }
    } catch {
      if (metricsSeqRef.current === seq) {
        setMetrics(null);
      }
    } finally {
      if (metricsSeqRef.current === seq) {
        setMetricsLoading(false);
      }
    }
  }, []);

  const loadPredictionsForSymbol = useCallback(async (exchangePair: string) => {
    const seq = ++predSeqRef.current;
    setPredictionLoading(true);
    try {
      const res = await fetchBotPredictions(25, exchangePair);
      if (predSeqRef.current === seq) {
        setSymbolPredictions(res.predictions ?? []);
      }
    } catch {
      if (predSeqRef.current === seq) {
        setSymbolPredictions([]);
      }
    } finally {
      if (predSeqRef.current === seq) {
        setPredictionLoading(false);
      }
    }
  }, []);

  const loadHistory = useCallback(
    async (symbol: string, tf: string, force = false) => {
      skipSearchRef.current = true;
      searchSeqRef.current += 1;
      setSuggestions([]);
      setSuggestionsOpen(false);
      setHighlightedIndex(-1);
      setLoading(true);
      setError(null);
      try {
        const data = await fetchHistory(symbol, tf, force);
        skipSearchRef.current = true;
        searchSeqRef.current += 1;
        setSuggestions([]);
        setSuggestionsOpen(false);
        setHighlightedIndex(-1);
        setHistory(data);
        const initialClose = data.candles?.length ? data.candles[data.candles.length - 1].close : null;
        livePriceRef.current = initialClose;
        setLivePrice(initialClose);
        setPriceFlash(null);
        setQuery(data.symbol.displayName);
        setTimeframe(data.timeframe);
        onSymbolLoadedRef.current?.(data.symbol.exchangePair, data.timeframe);
        void loadMetrics(data.symbol.exchangePair);
        if (showPredictionRef.current) {
          void loadPredictionsForSymbol(data.symbol.exchangePair);
        } else {
          setSymbolPredictions([]);
        }
        if (showPriceActionRef.current) {
          void runPriceAction(data.symbol.exchangePair, data.timeframe);
        } else {
          setPriceAction(null);
        }
        await loadMeta();
      } catch (err) {
        setError(localizeError(err));
      } finally {
        setLoading(false);
      }
    },
    [loadMeta, loadMetrics, loadPredictionsForSymbol, runPriceAction]
  );

  const togglePredictionOverlay = useCallback(async () => {
    if (!history) return;
    if (showPrediction) {
      setShowPrediction(false);
      return;
    }
    setShowPrediction(true);
    await loadPredictionsForSymbol(history.symbol.exchangePair);
  }, [history, loadPredictionsForSymbol, showPrediction]);

  const togglePriceAction = useCallback(async () => {
    if (!history) return;
    if (showPriceAction) {
      setShowPriceAction(false);
      return;
    }
    if (
      priceAction &&
      priceAction.symbol.exchangePair === history.symbol.exchangePair &&
      priceAction.timeframe === history.timeframe
    ) {
      setShowPriceAction(true);
      return;
    }
    setError(null);
    await runPriceAction(history.symbol.exchangePair, history.timeframe);
  }, [history, priceAction, runPriceAction, showPriceAction]);

  const toggleLayer = useCallback((key: keyof PriceActionLayers) => {
    setPaLayers((prev) => ({ ...prev, [key]: !prev[key] }));
  }, []);

  const handleHeightChange = useCallback((nextHeight: number) => {
    hasCustomHeightRef.current = true;
    setChartHeight(nextHeight);
  }, []);

  const handleResetHeight = useCallback(() => {
    hasCustomHeightRef.current = false;
    setChartHeight(getDefaultChartHeight());
  }, []);

  const handleSelectSuggestion = useCallback(
    (s: SearchResult) => {
      skipSearchRef.current = true;
      searchSeqRef.current += 1;
      setQuery(s.displayName);
      setSuggestions([]);
      setSuggestionsOpen(false);
      setHighlightedIndex(-1);
      void loadHistory(s.queryName || s.exchangePair, timeframe, false);
    },
    [loadHistory, timeframe]
  );

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!query.trim()) {
      setError("لطفاً نام یا نماد معاملاتی را وارد کنید.");
      return;
    }
    void loadHistory(query.trim(), timeframe, false);
  };

  const lastPrice = useMemo(() => {
    if (livePrice !== null) return livePrice;
    if (!history?.candles?.length) return null;
    return history.candles[history.candles.length - 1]?.close ?? null;
  }, [history, livePrice]);

  const handleLiveTick = useCallback(
    (tick: LiveCandleEvent) => {
      const prev = livePriceRef.current;
      livePriceRef.current = tick.close;
      setLivePrice(tick.close);
      if (prev !== null && tick.close !== prev) {
        setPriceFlash(tick.close > prev ? "up" : "down");
        if (flashTimerRef.current) clearTimeout(flashTimerRef.current);
        flashTimerRef.current = setTimeout(() => setPriceFlash(null), 550);
      }
      if (tick.isClosed && showPriceActionRef.current && history) {
        void runPriceAction(history.symbol.exchangePair, history.timeframe);
      }
    },
    [history, runPriceAction]
  );

  useEffect(() => {
    if (!autoLoadOnMount || !initialSymbol?.trim()) return;
    void loadHistory(initialSymbol.trim(), initialTimeframe ?? "1d", false);
    // Only trigger automatic reload on mount / explicit lifted-state transition when requested.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoLoadOnMount]);

  useEffect(() => {
    return () => {
      if (flashTimerRef.current) {
        clearTimeout(flashTimerRef.current);
      }
    };
  }, []);

  const paSummary = useMemo(() => {
    if (!priceAction || !showPriceAction) return null;
    const biasText =
      priceAction.bias === "bullish"
        ? "صعودی"
        : priceAction.bias === "bearish"
          ? "نزولی"
          : "خنثی";

    return {
      bias: priceAction.bias,
      biasText,
    };
  }, [priceAction, showPriceAction]);

  const displayCurrentPrice = lastPrice ?? metrics?.currentPrice ?? null;
  const athDistancePct =
    displayCurrentPrice !== null && metrics?.ath != null && metrics.ath > 0
      ? ((displayCurrentPrice - metrics.ath) / metrics.ath) * 100
      : (metrics?.athChangePercentage ?? null);
  const atlDistancePct =
    displayCurrentPrice !== null && metrics?.atl != null && metrics.atl > 0
      ? ((displayCurrentPrice - metrics.atl) / metrics.atl) * 100
      : (metrics?.atlChangePercentage ?? null);

  const activePrediction = useMemo(() => {
    if (!showPrediction || !history || !symbolPredictions.length) return null;
    const tf = history.timeframe;
    const withAudit = symbolPredictions.map((p) => ({ p, audit: parsePredictionAudit(p.reasonJson) }));
    const pick =
      withAudit.find((x) => x.p.status === "PENDING" && x.p.timeframe === tf && !x.audit.blockedBy) ??
      withAudit.find((x) => x.p.status === "PENDING" && x.p.timeframe === tf) ??
      withAudit.find((x) => x.p.status === "PENDING") ??
      withAudit.find((x) => x.p.timeframe === tf) ??
      withAudit[0];
    return pick ?? null;
  }, [history, showPrediction, symbolPredictions]);

  const handlePredictionEvent = useCallback(() => {
    if (showPredictionRef.current && history) {
      void loadPredictionsForSymbol(history.symbol.exchangePair);
    }
  }, [history, loadPredictionsForSymbol]);

  return (
    <div
      className={
        embedded
          ? "flex flex-col gap-6"
          : "mx-auto flex min-h-screen w-full max-w-7xl flex-col gap-6 px-4 py-8 sm:px-6 lg:px-8"
      }
    >
      {!embedded && (
        <header className="flex flex-col gap-2">
          <p className="text-sm font-semibold text-emerald-700">تریدبات</p>
          <h1 className="font-display text-3xl font-semibold tracking-tight text-slate-900 sm:text-4xl">
            ترمینال تاریخچه بازار
          </h1>
          <p className="max-w-2xl text-sm text-slate-600 sm:text-base">
            هر جفت‌ارز رمزارزی، طلا یا فارکس را یک‌بار درخواست کنید. تاریخچه کامل کندل‌ها در SQL Server
            ذخیره می‌شود و درخواست‌های بعدی در تمام تایم‌فریم‌ها بلافاصله از کش بارگذاری می‌گردند.
          </p>
        </header>
      )}

      <section className="rounded-2xl border border-slate-200 bg-white/80 p-4 shadow-sm backdrop-blur sm:p-5">
        <form onSubmit={onSubmit} className="flex flex-col gap-3 lg:flex-row lg:items-end">
          <div ref={searchBoxRef} className="relative flex-1">
            <label className="mb-1.5 block text-xs font-medium text-slate-500">نماد معاملاتی</label>
            <div className="relative">
              <Search className="pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
              <Input
                dir="auto"
                value={query}
                onFocus={() => {
                  if (blurTimerRef.current) {
                    clearTimeout(blurTimerRef.current);
                    blurTimerRef.current = null;
                  }
                  if (query.trim().length > 0 && suggestions.length > 0) {
                    setSuggestionsOpen(true);
                  }
                }}
                onBlur={() => {
                  if (blurTimerRef.current) clearTimeout(blurTimerRef.current);
                  blurTimerRef.current = setTimeout(() => {
                    setSuggestionsOpen(false);
                    setHighlightedIndex(-1);
                  }, 150);
                }}
                onChange={(e) => {
                  skipSearchRef.current = false;
                  setQuery(e.target.value);
                  setHighlightedIndex(-1);
                }}
                onKeyDown={(e) => {
                  if (!suggestionsOpen || suggestions.length === 0) {
                    if (e.key === "Escape") {
                      setSuggestionsOpen(false);
                      setHighlightedIndex(-1);
                    }
                    return;
                  }
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    setHighlightedIndex((prev) =>
                      prev < suggestions.length - 1 ? prev + 1 : 0
                    );
                    return;
                  }
                  if (e.key === "ArrowUp") {
                    e.preventDefault();
                    setHighlightedIndex((prev) =>
                      prev > 0 ? prev - 1 : suggestions.length - 1
                    );
                    return;
                  }
                  if (e.key === "Enter" && highlightedIndex >= 0 && highlightedIndex < suggestions.length) {
                    e.preventDefault();
                    handleSelectSuggestion(suggestions[highlightedIndex]);
                    return;
                  }
                  if (e.key === "Escape") {
                    e.preventDefault();
                    setSuggestionsOpen(false);
                    setHighlightedIndex(-1);
                  }
                }}
                placeholder="مثلاً solana، طلا، GC=F، EURUSD=X یا ETHUSDT..."
                className="ps-9 pe-9 text-start"
                autoComplete="off"
                role="combobox"
                aria-expanded={suggestionsOpen && suggestions.length > 0}
                aria-autocomplete="list"
              />
            </div>
            {suggestionsOpen && suggestions.length > 0 && (
              <div
                role="listbox"
                className="absolute z-20 mt-1 w-full overflow-hidden rounded-lg border border-slate-200 bg-white shadow-lg"
              >
                {suggestions.map((s, idx) => (
                  <button
                    key={`${s.exchangePair}-${s.queryName}`}
                    type="button"
                    role="option"
                    aria-selected={idx === highlightedIndex}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      if (blurTimerRef.current) {
                        clearTimeout(blurTimerRef.current);
                        blurTimerRef.current = null;
                      }
                    }}
                    onMouseEnter={() => setHighlightedIndex(idx)}
                    className={`flex w-full items-center justify-between px-3 py-2 text-right text-sm transition-colors ${
                      idx === highlightedIndex
                        ? "bg-emerald-50 text-emerald-950"
                        : "hover:bg-slate-50"
                    }`}
                    onClick={() => handleSelectSuggestion(s)}
                  >
                    <span className="font-medium text-slate-800">{s.displayName}</span>
                    <span dir="ltr" className="text-xs text-slate-500">
                      {s.exchangePair}
                    </span>
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="w-full lg:w-auto">
            <label className="mb-1.5 block text-xs font-medium text-slate-500">بازه زمانی</label>
            <div dir="ltr" className="flex flex-wrap gap-1.5">
              {timeframes.map((tf) => (
                <Button
                  key={tf}
                  type="button"
                  size="sm"
                  variant={timeframe === tf ? "default" : "outline"}
                  onClick={() => {
                    setTimeframe(tf);
                    if (history) {
                      void loadHistory(history.symbol.queryName || history.symbol.exchangePair, tf, false);
                    }
                  }}
                >
                  {tf}
                </Button>
              ))}
            </div>
          </div>

          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={loading} className="min-w-28">
              {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : "بارگذاری"}
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={loading || !history}
              onClick={() =>
                history &&
                void loadHistory(history.symbol.queryName || history.symbol.exchangePair, timeframe, true)
              }
              title="دریافت مجدد از منبع (بروزرسانی کش)"
              aria-label="دریافت مجدد از منبع"
            >
              <RefreshCw className="h-4 w-4" />
            </Button>
            <Button
              type="button"
              variant={showPriceAction ? "default" : "outline"}
              disabled={loading || paLoading || !history}
              onClick={() => void togglePriceAction()}
              className="gap-1.5"
            >
              {paLoading ? <Loader2 className="h-4 w-4 animate-spin" /> : <Activity className="h-4 w-4" />}
              پرایس اکشن
            </Button>
            <Button
              type="button"
              variant={showPrediction ? "default" : "outline"}
              disabled={loading || predictionLoading || !history}
              onClick={() => void togglePredictionOverlay()}
              className="gap-1.5"
            >
              {predictionLoading ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Target className="h-4 w-4" />
              )}
              نمایش پیش‌بینی روی نمودار
            </Button>
            <Button
              type="button"
              variant="outline"
              onClick={() => setSidebarOpen((v) => !v)}
              title={sidebarOpen ? "بستن ستون نمادهای کش‌شده" : "نمایش ستون نمادهای کش‌شده"}
              className="gap-1.5"
            >
              {sidebarOpen ? (
                <PanelLeftClose className="h-4 w-4" />
              ) : (
                <PanelLeftOpen className="h-4 w-4" />
              )}
              <span className="hidden sm:inline">
                {sidebarOpen ? "مخفی‌کردن کش" : "نمایش کش"}
              </span>
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => handleOpenGuide("price_action")}
              className="gap-1.5 text-emerald-800 hover:bg-emerald-50 hover:text-emerald-950"
            >
              <BookOpen className="h-4 w-4" />
              راهنمای پرایس اکشن
            </Button>
          </div>
        </form>

        {error && (
          <p className="mt-3 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">
            {error}
          </p>
        )}
      </section>

      <section className={sidebarOpen ? "grid gap-4 lg:grid-cols-[1fr_280px]" : "grid grid-cols-1 gap-4"}>
        <div
          className={
            isFullscreen
              ? "fixed inset-0 z-50 flex h-screen w-screen flex-col gap-2.5 bg-slate-950 p-3 text-slate-100"
              : "flex min-h-[620px] flex-col gap-3"
          }
        >
          {history ? (
            <>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <h2
                    className={`text-xl font-semibold ${
                      isFullscreen ? "text-slate-100" : "text-slate-900"
                    }`}
                  >
                    {history.symbol.displayName}
                    <span
                      dir="ltr"
                      className={`mr-2 inline-block text-sm font-normal ${
                        isFullscreen ? "text-slate-400" : "text-slate-500"
                      }`}
                    >
                      {history.symbol.exchangePair}
                    </span>
                  </h2>
                  <Badge variant={history.source === "cache" ? "success" : "info"}>
                    {history.source === "cache" ? (
                      <span className="inline-flex items-center gap-1">
                        <Database className="h-3 w-3" /> از کش SQL
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1">
                        <Download className="h-3 w-3" /> دریافت و ذخیره شد
                      </span>
                    )}
                  </Badge>
                  <Badge
                    variant="outline"
                    dir="ltr"
                    className={isFullscreen ? "border-slate-700 text-slate-200" : undefined}
                  >
                    {history.timeframe}
                  </Badge>
                  <Badge variant="secondary">
                    {history.candleCount.toLocaleString("fa-IR")} کندل
                  </Badge>
                  {liveConnected && (
                    <Badge variant="success" className="gap-1.5">
                      <span className="relative flex h-2 w-2">
                        <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-500 opacity-75" />
                        <span className="relative inline-flex h-2 w-2 rounded-full bg-emerald-600" />
                      </span>
                      زنده (Live)
                    </Badge>
                  )}
                  {lastPrice != null && (
                    <Badge
                      variant="outline"
                      className={`transition-colors duration-300 ${
                        priceFlash === "up"
                          ? "border-emerald-400 bg-emerald-100 text-emerald-900"
                          : priceFlash === "down"
                            ? "border-red-400 bg-red-100 text-red-900"
                            : isFullscreen
                              ? "border-slate-700 bg-slate-900 text-slate-100"
                              : ""
                      }`}
                    >
                      آخرین قیمت:{" "}
                      <span dir="ltr" className="mr-1 font-mono">
                        {formatPrice(lastPrice)}
                      </span>
                    </Badge>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  {isFullscreen && (
                    <>
                      <Button
                        type="button"
                        size="sm"
                        variant={showPriceAction ? "default" : "outline"}
                        disabled={loading || paLoading}
                        onClick={() => void togglePriceAction()}
                        className={`gap-1.5 ${
                          !showPriceAction ? "border-slate-700 bg-slate-900 text-slate-200 hover:bg-slate-800" : ""
                        }`}
                      >
                        {paLoading ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Activity className="h-3.5 w-3.5" />
                        )}
                        پرایس اکشن
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant={showPrediction ? "default" : "outline"}
                        disabled={loading || predictionLoading}
                        onClick={() => void togglePredictionOverlay()}
                        className={`gap-1.5 ${
                          !showPrediction ? "border-slate-700 bg-slate-900 text-slate-200 hover:bg-slate-800" : ""
                        }`}
                      >
                        {predictionLoading ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Target className="h-3.5 w-3.5" />
                        )}
                        نمایش پیش‌بینی روی نمودار
                      </Button>
                    </>
                  )}
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => setIsFullscreen((v) => !v)}
                    title={isFullscreen ? "خروج از حالت تمام‌صفحه (Esc)" : "بزرگ‌نمایی تمام‌صفحه"}
                    className={`gap-1.5 ${
                      isFullscreen
                        ? "border-slate-700 bg-slate-900 text-slate-200 hover:bg-slate-800"
                        : ""
                    }`}
                  >
                    {isFullscreen ? (
                      <>
                        <Minimize2 className="h-3.5 w-3.5" />
                        خروج (Esc)
                      </>
                    ) : (
                      <>
                        <Maximize2 className="h-3.5 w-3.5" />
                        تمام‌صفحه
                      </>
                    )}
                  </Button>
                </div>
              </div>

              <div
                className={`grid grid-cols-2 gap-2 rounded-xl border p-2.5 text-xs sm:grid-cols-3 lg:grid-cols-5 ${
                  isFullscreen
                    ? "border-slate-800 bg-slate-900/90 text-slate-200"
                    : "border-slate-200 bg-white/90 text-slate-700"
                }`}
              >
                <div className="flex flex-col gap-0.5 rounded-lg px-2 py-1">
                  <span className={isFullscreen ? "text-slate-400" : "text-slate-500"}>
                    قیمت لحظه‌ای
                  </span>
                  <span
                    dir="ltr"
                    className={`font-mono text-sm font-semibold transition-colors duration-300 ${
                      priceFlash === "up"
                        ? "text-emerald-500"
                        : priceFlash === "down"
                          ? "text-rose-500"
                          : isFullscreen
                            ? "text-slate-100"
                            : "text-slate-900"
                    }`}
                  >
                    {displayCurrentPrice != null ? `$${formatPrice(displayCurrentPrice)}` : "N/A"}
                  </span>
                </div>

                <div className="flex flex-col gap-0.5 rounded-lg px-2 py-1">
                  <span className={isFullscreen ? "text-slate-400" : "text-slate-500"}>
                    سقف تاریخی (ATH)
                  </span>
                  <div dir="ltr" className="flex items-baseline justify-end gap-1.5 font-mono">
                    <span className="text-sm font-semibold">
                      {metricsLoading && !metrics
                        ? "..."
                        : metrics?.ath != null
                          ? `$${formatPrice(metrics.ath)}`
                          : "N/A"}
                    </span>
                    {athDistancePct != null && (
                      <span
                        className={`text-[11px] font-medium ${
                          athDistancePct >= 0 ? "text-emerald-500" : "text-rose-500"
                        }`}
                      >
                        {formatSignedPct(athDistancePct)}
                      </span>
                    )}
                  </div>
                </div>

                <div className="flex flex-col gap-0.5 rounded-lg px-2 py-1">
                  <span className={isFullscreen ? "text-slate-400" : "text-slate-500"}>
                    کف تاریخی (ATL)
                  </span>
                  <div dir="ltr" className="flex items-baseline justify-end gap-1.5 font-mono">
                    <span className="text-sm font-semibold">
                      {metricsLoading && !metrics
                        ? "..."
                        : metrics?.atl != null
                          ? `$${formatPrice(metrics.atl)}`
                          : "N/A"}
                    </span>
                    {atlDistancePct != null && (
                      <span className="text-[11px] font-medium text-emerald-500">
                        {formatSignedPct(atlDistancePct)}
                      </span>
                    )}
                  </div>
                </div>

                <div className="flex flex-col gap-0.5 rounded-lg px-2 py-1">
                  <span className={isFullscreen ? "text-slate-400" : "text-slate-500"}>
                    ارزش بازار (Market Cap)
                  </span>
                  <div dir="ltr" className="flex items-baseline justify-end gap-1.5 font-mono">
                    <span className="text-sm font-semibold">
                      {metricsLoading && !metrics ? "..." : formatCompactUSD(metrics?.marketCap)}
                    </span>
                    {metrics?.marketCapRank != null && (
                      <span className={isFullscreen ? "text-[11px] text-slate-400" : "text-[11px] text-slate-500"}>
                        #{metrics.marketCapRank}
                      </span>
                    )}
                  </div>
                </div>

                <div className="col-span-2 flex flex-col gap-0.5 rounded-lg px-2 py-1 sm:col-span-1">
                  <span className={isFullscreen ? "text-slate-400" : "text-slate-500"}>
                    سقف / کف دیتاست
                  </span>
                  <span dir="ltr" className="font-mono text-xs font-medium">
                    {metrics?.datasetHigh != null && metrics?.datasetLow != null
                      ? `${formatPrice(metrics.datasetHigh)} / ${formatPrice(metrics.datasetLow)}`
                      : "N/A"}
                  </span>
                </div>
              </div>

              {showPriceAction && paSummary && (
                <div
                  className={`flex flex-wrap items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs ${
                    isFullscreen
                      ? "border-slate-800 bg-slate-900/90 text-slate-200"
                      : "border-slate-200 bg-white/90 text-slate-700"
                  }`}
                >
                  <Badge
                    variant={
                      paSummary.bias === "bullish"
                        ? "success"
                        : paSummary.bias === "bearish"
                          ? "outline"
                          : "secondary"
                    }
                    className={
                      paSummary.bias === "bearish"
                        ? "border-red-200 bg-red-100 text-red-800"
                        : undefined
                    }
                  >
                    ساختار: {paSummary.biasText}
                  </Badge>

                  <span
                    className={`mx-1 h-4 w-px ${isFullscreen ? "bg-slate-700" : "bg-slate-200"}`}
                  />

                  {PA_LAYER_ITEMS.map((item) => {
                    const active = paLayers[item.key];
                    return (
                      <button
                        key={item.key}
                        type="button"
                        aria-pressed={active}
                        onClick={() => toggleLayer(item.key)}
                        className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium transition ${
                          active
                            ? isFullscreen
                              ? "border-emerald-500/60 bg-emerald-500/20 text-emerald-200"
                              : "border-slate-900 bg-slate-900 text-white"
                            : isFullscreen
                              ? "border-slate-700 bg-slate-800/70 text-slate-400 hover:text-slate-200"
                              : "border-slate-200 bg-slate-50 text-slate-500 hover:bg-slate-100 hover:text-slate-800"
                        }`}
                      >
                        <span
                          className={`h-1.5 w-1.5 rounded-full ${
                            active ? item.dotClass : "bg-slate-400/60"
                          }`}
                        />
                        {item.label}
                      </button>
                    );
                  })}

                  <button
                    type="button"
                    onClick={() => handleOpenGuide("price_action")}
                    className={`ms-auto inline-flex items-center gap-1 rounded-full border px-2.5 py-1 text-[11px] font-medium transition ${
                      isFullscreen
                        ? "border-slate-700 bg-slate-800 text-emerald-300 hover:bg-slate-700"
                        : "border-emerald-200 bg-emerald-50 text-emerald-800 hover:bg-emerald-100"
                    }`}
                  >
                    <BookOpen className="h-3 w-3" />
                    توضیح BOS / CHoCH / FVG
                  </button>
                </div>
              )}

              {showPrediction && (
                <div
                  className={`flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3 py-2 text-xs ${
                    isFullscreen
                      ? "border-sky-500/30 bg-slate-900/95 text-slate-200"
                      : "border-sky-200 bg-sky-50/70 text-slate-800"
                  }`}
                >
                  {activePrediction ? (
                    <>
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge
                          variant={activePrediction.p.direction === "LONG" ? "success" : "outline"}
                          className={
                            activePrediction.p.direction === "SHORT"
                              ? "border-rose-300 bg-rose-100 text-rose-800"
                              : undefined
                          }
                        >
                          {activePrediction.p.direction} · {activePrediction.p.timeframe}
                        </Badge>
                        <Badge variant="info" dir="ltr">
                          اعتماد: {normalizeConfidencePct(activePrediction.p.confidence)}% | R:R 1:
                          {activePrediction.p.expectedRR.toFixed(1)}
                        </Badge>
                        {activePrediction.audit.blockedBy ? (
                          <Badge className="border-amber-300 bg-amber-100 text-amber-900">
                            رد شده توسط ربات: {activePrediction.audit.blockedBy}
                          </Badge>
                        ) : (
                          <Badge variant="success">
                            ثبت / ورود ربات ({activePrediction.p.status})
                          </Badge>
                        )}
                        {activePrediction.audit.confidenceBreakdown && (
                          <span dir="ltr" className="font-mono text-[11px] opacity-80">
                            HTF:{activePrediction.audit.confidenceBreakdown.htfAlignment}/30 ·
                            Regime:{activePrediction.audit.confidenceBreakdown.regimeMatch}/25 ·
                            PA:{activePrediction.audit.confidenceBreakdown.priceAction}/25 ·
                            Vol/Fund:{activePrediction.audit.confidenceBreakdown.volumeAndFunding}/20
                          </span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-2 font-mono text-[11px]" dir="ltr">
                        <span className="text-sky-600 dark:text-sky-300">
                          Entry: {formatPrice(activePrediction.p.entryPrice)}
                        </span>
                        <span className="text-rose-600 dark:text-rose-400">
                          SL: {formatPrice(activePrediction.p.stopLoss)}
                        </span>
                        <span className="text-emerald-600 dark:text-emerald-400">
                          TP: {formatPrice(activePrediction.p.takeProfit)}
                        </span>
                      </div>
                    </>
                  ) : (
                    <span className="text-xs opacity-80">
                      {predictionLoading
                        ? "در حال دریافت پیش‌بینی‌های فعال ربات..."
                        : "هنوز پیش‌بینی یا سیگنالی برای این نماد در ژورنال ربات ثبت نشده است."}
                    </span>
                  )}
                </div>
              )}

              <div dir="ltr" className={isFullscreen ? "flex min-h-0 flex-1 w-full" : "w-full"}>
                <CandleChart
                  candles={history.candles}
                  symbolLabel={`${history.symbol.exchangePair} · ${history.timeframe}`}
                  symbol={history.symbol.exchangePair}
                  timeframe={history.timeframe}
                  priceAction={priceAction}
                  showPriceAction={showPriceAction}
                  layers={paLayers}
                  activePrediction={activePrediction?.p ?? null}
                  showPrediction={showPrediction}
                  isFullscreen={isFullscreen}
                  height={chartHeight}
                  onHeightChange={handleHeightChange}
                  onResetHeight={handleResetHeight}
                  onLiveTick={handleLiveTick}
                  onPredictionEvent={handlePredictionEvent}
                  onStreamStatusChange={setLiveConnected}
                />
              </div>
            </>
          ) : (
            <div className="flex min-h-[620px] flex-col items-center justify-center rounded-xl border border-dashed border-slate-300 bg-white/60 px-6 text-center">
              <p className="text-lg font-medium text-slate-800">هنوز نموداری بارگذاری نشده است</p>
              <p className="mt-1 max-w-md text-sm text-slate-500">
                نمادهایی مانند <span className="font-medium text-slate-700">سولانا (solana)</span>،{" "}
                <span className="font-medium text-slate-700">طلا (GC=F)</span> یا{" "}
                <span className="font-medium text-slate-700">یورو (EURUSD=X)</span> را امتحان کنید.
                درخواست اول داده‌ها را در SQL Server ذخیره می‌کند و درخواست‌های بعدی از کش باز می‌شوند.
              </p>
              <Button
                className="mt-4"
                disabled={loading}
                onClick={() => void loadHistory("solana", timeframe, false)}
              >
                {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : "بارگذاری سولانا"}
              </Button>
            </div>
          )}
        </div>

        {sidebarOpen && !isFullscreen && (
          <aside className="rounded-xl border border-slate-200 bg-white/80 p-4">
            <h3 className="text-sm font-semibold text-slate-500">ذخیره‌شده در SQL Server</h3>
            <div className="mt-3 space-y-2">
              {cached.length === 0 && (
                <p className="text-sm text-slate-500">
                  هنوز نمادی کش نشده است. یک نماد را بارگذاری کنید تا در پایگاه داده ذخیره شود.
                </p>
              )}
              {cached.map((item) => (
                <button
                  key={item.symbol.id}
                  type="button"
                  className="w-full rounded-lg border border-slate-100 bg-slate-50 px-3 py-2 text-right transition hover:border-emerald-200 hover:bg-emerald-50/60"
                  onClick={() =>
                    void loadHistory(
                      item.symbol.queryName || item.symbol.exchangePair,
                      item.cachedTimeframes.includes(timeframe)
                        ? timeframe
                        : item.cachedTimeframes[0] ?? "1d",
                      false
                    )
                  }
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-medium text-slate-800">{item.symbol.displayName}</span>
                    <span className="text-[11px] text-slate-400">
                      {item.symbol.assetClass === "crypto" ? "رمزارز" : "فارکس / کالا"}
                    </span>
                  </div>
                  <p dir="ltr" className="mt-1 text-right text-xs text-slate-500">
                    {item.symbol.exchangePair}
                  </p>
                  <p dir="ltr" className="mt-1 text-right text-[11px] text-emerald-700">
                    {item.cachedTimeframes.join(" · ")}
                  </p>
                </button>
              ))}
            </div>
          </aside>
        )}
      </section>

      {!onOpenConceptsGuide && (
        <ConceptsGuideModal
          open={localGuideOpen}
          onClose={() => setLocalGuideOpen(false)}
          initialCategory={localGuideCategory}
        />
      )}
    </div>
  );
}
