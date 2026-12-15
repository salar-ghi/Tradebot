"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Activity, Database, Download, Loader2, RefreshCw, Search } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { CandleChart } from "@/components/candle-chart";
import {
  fetchCachedSymbols,
  fetchHistory,
  fetchPriceAction,
  fetchTimeframes,
  searchSymbols,
  type HistoryResponse,
  type PriceActionResponse,
  type SearchResult,
  type SymbolSummary,
} from "@/lib/api";

const FALLBACK_TIMEFRAMES = ["1m", "5m", "15m", "30m", "1h", "4h", "1d", "1w", "1mo"];

function formatPrice(value: number): string {
  return value.toLocaleString("en-US", { maximumFractionDigits: 8 });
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

export function MarketTerminal({ embedded = false }: { embedded?: boolean } = {}) {
  const [query, setQuery] = useState("solana");
  const [timeframe, setTimeframe] = useState("1d");
  const [timeframes, setTimeframes] = useState<string[]>(FALLBACK_TIMEFRAMES);
  const [loading, setLoading] = useState(false);
  const [paLoading, setPaLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [history, setHistory] = useState<HistoryResponse | null>(null);
  const [priceAction, setPriceAction] = useState<PriceActionResponse | null>(null);
  const [showPriceAction, setShowPriceAction] = useState(false);
  const [suggestions, setSuggestions] = useState<SearchResult[]>([]);
  const [cached, setCached] = useState<SymbolSummary[]>([]);

  // Suppresses /api/search when query is updated programmatically after loading/selecting a symbol.
  const skipSearchRef = useRef(true);
  const searchSeqRef = useRef(0);
  const paSeqRef = useRef(0);
  const showPriceActionRef = useRef(false);
  showPriceActionRef.current = showPriceAction;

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
    if (skipSearchRef.current) {
      return;
    }
    const trimmed = query.trim();
    if (!trimmed) {
      setSuggestions([]);
      return;
    }
    const seq = ++searchSeqRef.current;
    const handle = setTimeout(async () => {
      try {
        const res = await searchSymbols(trimmed);
        if (!skipSearchRef.current && searchSeqRef.current === seq) {
          setSuggestions(res.results.slice(0, 8));
        }
      } catch {
        if (!skipSearchRef.current && searchSeqRef.current === seq) {
          setSuggestions([]);
        }
      }
    }, 250);
    return () => clearTimeout(handle);
  }, [query]);

  const runPriceAction = useCallback(async (symbol: string, tf: string) => {
    const seq = ++paSeqRef.current;
    setPaLoading(true);
    try {
      const pa = await fetchPriceAction(symbol, tf);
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

  const loadHistory = useCallback(
    async (symbol: string, tf: string, force = false) => {
      skipSearchRef.current = true;
      searchSeqRef.current += 1;
      setSuggestions([]);
      setLoading(true);
      setError(null);
      try {
        const data = await fetchHistory(symbol, tf, force);
        skipSearchRef.current = true;
        searchSeqRef.current += 1;
        setSuggestions([]);
        setHistory(data);
        setQuery(data.symbol.displayName);
        setTimeframe(data.timeframe);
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
    [loadMeta, runPriceAction]
  );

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

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!query.trim()) {
      setError("لطفاً نام یا نماد معاملاتی را وارد کنید.");
      return;
    }
    void loadHistory(query.trim(), timeframe, false);
  };

  const lastPrice = useMemo(() => {
    if (!history?.candles?.length) return null;
    return history.candles[history.candles.length - 1]?.close ?? null;
  }, [history]);

  const paSummary = useMemo(() => {
    if (!priceAction || !showPriceAction) return null;
    const refPrice = lastPrice ?? 0;
    const supports = (priceAction.srZones ?? [])
      .filter((z) => z.kind === "support" || z.price <= refPrice)
      .sort((a, b) => b.price - a.price);
    const resistances = (priceAction.srZones ?? [])
      .filter((z) => z.kind === "resistance" || z.price > refPrice)
      .sort((a, b) => a.price - b.price);

    const openFvgs = (priceAction.fvgs ?? []).filter((f) => !f.mitigated).length;
    const openObs = (priceAction.orderBlocks ?? []).filter((o) => !o.mitigated).length;

    const biasText =
      priceAction.bias === "bullish"
        ? "صعودی"
        : priceAction.bias === "bearish"
          ? "نزولی"
          : "خنثی";

    return {
      bias: priceAction.bias,
      biasText,
      nearestSupport: supports[0]?.price ?? null,
      nearestResistance: resistances[0]?.price ?? null,
      openFvgs,
      openObs,
      pdh: priceAction.sessionLevels?.pdh ?? null,
      pdl: priceAction.sessionLevels?.pdl ?? null,
    };
  }, [lastPrice, priceAction, showPriceAction]);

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
          <div className="relative flex-1">
            <label className="mb-1.5 block text-xs font-medium text-slate-500">نماد معاملاتی</label>
            <div className="relative">
              <Search className="pointer-events-none absolute right-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
              <Input
                value={query}
                onChange={(e) => {
                  skipSearchRef.current = false;
                  setQuery(e.target.value);
                }}
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    setSuggestions([]);
                  }
                }}
                placeholder="مثلاً solana، طلا، GC=F، EURUSD=X یا ETHUSDT..."
                className="pr-9"
                autoComplete="off"
              />
            </div>
            {suggestions.length > 0 && (
              <div className="absolute z-20 mt-1 w-full overflow-hidden rounded-lg border border-slate-200 bg-white shadow-lg">
                {suggestions.map((s) => (
                  <button
                    key={`${s.exchangePair}-${s.queryName}`}
                    type="button"
                    className="flex w-full items-center justify-between px-3 py-2 text-right text-sm hover:bg-slate-50"
                    onClick={() => {
                      skipSearchRef.current = true;
                      searchSeqRef.current += 1;
                      setQuery(s.displayName);
                      setSuggestions([]);
                      void loadHistory(s.queryName || s.exchangePair, timeframe, false);
                    }}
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
          </div>
        </form>

        {error && (
          <p className="mt-3 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">
            {error}
          </p>
        )}
      </section>

      <section className="grid gap-4 lg:grid-cols-[1fr_280px]">
        <div className="flex min-h-[520px] flex-col gap-3">
          {history ? (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-xl font-semibold text-slate-900">
                  {history.symbol.displayName}
                  <span dir="ltr" className="mr-2 inline-block text-sm font-normal text-slate-500">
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
                <Badge variant="outline" dir="ltr">
                  {history.timeframe}
                </Badge>
                <Badge variant="secondary">
                  {history.candleCount.toLocaleString("fa-IR")} کندل
                </Badge>
                {lastPrice != null && (
                  <Badge variant="outline">
                    آخرین قیمت:{" "}
                    <span dir="ltr" className="mr-1 font-mono">
                      {formatPrice(lastPrice)}
                    </span>
                  </Badge>
                )}
              </div>

              {paSummary && (
                <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-white/80 px-3 py-2 text-xs">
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
                    ساختار بازار: {paSummary.biasText}
                  </Badge>
                  <Badge variant="outline">
                    نزدیک‌ترین حمایت:{" "}
                    <span dir="ltr" className="mr-1 font-mono text-emerald-700">
                      {paSummary.nearestSupport != null ? formatPrice(paSummary.nearestSupport) : "—"}
                    </span>
                  </Badge>
                  <Badge variant="outline">
                    نزدیک‌ترین مقاومت:{" "}
                    <span dir="ltr" className="mr-1 font-mono text-rose-700">
                      {paSummary.nearestResistance != null ? formatPrice(paSummary.nearestResistance) : "—"}
                    </span>
                  </Badge>
                  <Badge variant="info">
                    FVG باز: {paSummary.openFvgs.toLocaleString("fa-IR")}
                  </Badge>
                  <Badge variant="secondary">
                    OB باز: {paSummary.openObs.toLocaleString("fa-IR")}
                  </Badge>
                  {paSummary.pdh != null && paSummary.pdl != null && (
                    <Badge variant="outline">
                      PDH / PDL:{" "}
                      <span dir="ltr" className="mr-1 font-mono">
                        {formatPrice(paSummary.pdh)} / {formatPrice(paSummary.pdl)}
                      </span>
                    </Badge>
                  )}
                </div>
              )}

              <div dir="ltr" className="w-full">
                <CandleChart
                  candles={history.candles}
                  symbolLabel={`${history.symbol.exchangePair} · ${history.timeframe}`}
                  priceAction={priceAction}
                  showPriceAction={showPriceAction}
                />
              </div>
            </>
          ) : (
            <div className="flex min-h-[520px] flex-col items-center justify-center rounded-xl border border-dashed border-slate-300 bg-white/60 px-6 text-center">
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
      </section>
    </div>
  );
}
