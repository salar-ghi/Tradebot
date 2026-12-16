"use client";

import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  AlertTriangle,
  BarChart3,
  CheckCircle2,
  Clock,
  Coins,
  FlaskConical,
  Globe,
  Loader2,
  Play,
  Radio,
  RefreshCw,
  ShieldCheck,
  ShieldX,
  Sigma,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { InfoTooltip } from "@/components/ui/info-tooltip";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  fetchAnalyze,
  fetchCachedSymbols,
  fetchMetaDecision,
  fetchValidationRuns,
  normalizeConfidencePct,
  runValidation,
  streamURL,
  type AnalyzeResponse,
  type ConsensusDecision,
  type DecisionSignal,
  type LiveCandleEvent,
  type MarketRegime,
  type StrategyCategory,
  type StrategyDecision,
  type StrategyVote,
  type SymbolSummary,
  type ValidationRunView,
  type VoteSignal,
} from "@/lib/api";

const QUICK_SYMBOLS = ["SOLUSDT", "BTCUSDT", "ETHUSDT", "GC=F", "EURUSD=X"];
const LAB_TIMEFRAMES = ["15m", "1h", "4h", "1d"];
const AUTO_REFRESH_MS = 15_000;

const CATEGORY_META: Array<{
  key: StrategyCategory;
  titleFa: string;
  subtitleFa: string;
  icon: typeof Activity;
}> = [
  {
    key: "technical",
    titleFa: "تکنیکال (Technical)",
    subtitleFa: "۵ استراتژی مبتنی بر مومنتوم، میانگین‌های متحرک، نوسان و حجم سشن",
    icon: Activity,
  },
  {
    key: "fundamental",
    titleFa: "فاندامنتال (Fundamental)",
    subtitleFa: "۲ استراتژی بررسی تقویم اخبار اقتصادی و هم‌راستایی کلان (DXY / طلا / بیت‌کوین)",
    icon: Globe,
  },
  {
    key: "quantitative",
    titleFa: "کمی (Quantitative)",
    subtitleFa: "۲ استراتژی رژیم نوسان (ATR + ADX) و ساختار بازار (OB / FVG)",
    icon: Sigma,
  },
  {
    key: "onchain",
    titleFa: "آن‌چین / مشتقات (On-Chain & Derivatives)",
    subtitleFa: "تحلیل نرخ تامین مالی فیوچرز، قراردادهای باز (OI) و دفتر سفارش",
    icon: Coins,
  },
];

const REGIME_LABELS: Record<MarketRegime, string> = {
  TRENDING_UP: "روند صعودی",
  TRENDING_DOWN: "روند نزولی",
  RANGING: "رنج / خنثی",
  HIGH_VOLATILITY: "نوسان شدید",
};

function fmtPrice(v?: number | null): string {
  if (v === undefined || v === null || !Number.isFinite(v) || v === 0) return "—";
  return v.toLocaleString("en-US", { maximumFractionDigits: 6 });
}

function fmtNum(v?: number | null, digits = 2): string {
  if (v === undefined || v === null || !Number.isFinite(v)) return "—";
  return v.toLocaleString("en-US", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });
}

function fmtClock(isoOrDate: Date): string {
  return isoOrDate.toLocaleTimeString("fa-IR", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function signalBadge(signal: VoteSignal | DecisionSignal) {
  if (signal === "LONG") {
    return (
      <Badge variant="success" className="font-mono">
        LONG · خرید
      </Badge>
    );
  }
  if (signal === "SHORT") {
    return (
      <Badge variant="outline" className="border-red-200 bg-red-100 font-mono text-red-800">
        SHORT · فروش
      </Badge>
    );
  }
  return (
    <Badge variant="secondary" className="font-mono">
      {signal === "NO_TRADE" ? "NO_TRADE · توقف" : "NEUTRAL · خنثی"}
    </Badge>
  );
}

type TokenStrategyLabProps = {
  symbol?: string;
  timeframe?: string;
  onSymbolChange?: (nextSymbol: string) => void;
  onTimeframeChange?: (nextTimeframe: string) => void;
};

export function TokenStrategyLab({
  symbol: controlledSymbol,
  timeframe: controlledTimeframe,
  onSymbolChange,
  onTimeframeChange,
}: TokenStrategyLabProps = {}) {
  const [localSymbol, setLocalSymbol] = useState("SOLUSDT");
  const [localTimeframe, setLocalTimeframe] = useState("1h");

  const symbol = controlledSymbol ?? localSymbol;
  const timeframe = controlledTimeframe ?? localTimeframe;

  const updateSymbol = useCallback(
    (next: string) => {
      if (onSymbolChange) {
        onSymbolChange(next);
      } else {
        setLocalSymbol(next);
      }
    },
    [onSymbolChange]
  );

  const updateTimeframe = useCallback(
    (next: string) => {
      if (onTimeframeChange) {
        onTimeframeChange(next);
      } else {
        setLocalTimeframe(next);
      }
    },
    [onTimeframeChange]
  );

  const [symbolInput, setSymbolInput] = useState(symbol);
  const [cachedSymbols, setCachedSymbols] = useState<SymbolSummary[]>([]);

  const [analysis, setAnalysis] = useState<AnalyzeResponse | null>(null);
  const [metaDecision, setMetaDecision] = useState<ConsensusDecision | null>(null);
  const [validationRuns, setValidationRuns] = useState<ValidationRunView[]>([]);
  const [expandedRunId, setExpandedRunId] = useState<number | null>(null);

  const [autoLive, setAutoLive] = useState(true);
  const [streamConnected, setStreamConnected] = useState(false);
  const [lastUpdatedLabel, setLastUpdatedLabel] = useState<string | null>(null);

  const [loading, setLoading] = useState(false);
  const [validating, setValidating] = useState(false);
  const [loadingRuns, setLoadingRuns] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const reqSeqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    setSymbolInput(symbol);
  }, [symbol]);

  useEffect(() => {
    void fetchCachedSymbols()
      .then((res) => setCachedSymbols(res.symbols ?? []))
      .catch(() => {
        // Non-blocking optional quick-picker list.
      });
  }, []);

  const loadLabData = useCallback(
    async (
      targetSym: string,
      targetTF: string,
      opts: { silent?: boolean; includeValidationRuns?: boolean } = {}
    ) => {
      const cleanSym = targetSym.trim();
      if (!cleanSym) return;

      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      const seq = ++reqSeqRef.current;

      if (!opts.silent) {
        setLoading(true);
        setError(null);
      }

      const includeRuns = opts.includeValidationRuns ?? true;
      try {
        const [ana, meta, runsRes] = await Promise.all([
          fetchAnalyze(cleanSym, targetTF, controller.signal),
          fetchMetaDecision(cleanSym, targetTF, controller.signal),
          includeRuns
            ? fetchValidationRuns(
                { symbol: cleanSym, timeframe: targetTF, limit: 40 },
                controller.signal
              ).catch((runsErr) => {
                if (isAbortError(runsErr)) throw runsErr;
                return { runs: [] as ValidationRunView[] };
              })
            : Promise.resolve(null),
        ]);

        if (controller.signal.aborted || reqSeqRef.current !== seq) {
          return;
        }
        setAnalysis(ana);
        setMetaDecision(meta);
        if (runsRes !== null) {
          setValidationRuns(runsRes.runs ?? []);
        }
        setLastUpdatedLabel(fmtClock(new Date()));
        setError(null);
      } catch (err) {
        if (controller.signal.aborted || reqSeqRef.current !== seq || isAbortError(err)) {
          return;
        }
        if (!opts.silent) {
          setError(err instanceof Error ? err.message : "خطا در تحلیل چنداستراتژی توکن");
        }
      } finally {
        if (!opts.silent && reqSeqRef.current === seq) {
          setLoading(false);
        }
      }
    },
    []
  );

  // Initial load + reload on symbol/timeframe switch, aborting stale requests cleanly.
  useEffect(() => {
    void loadLabData(symbol, timeframe, { silent: false, includeValidationRuns: true });
    return () => {
      abortRef.current?.abort();
    };
  }, [loadLabData, symbol, timeframe]);

  // Dynamic live mode: periodic 15s refresh + SSE /api/stream closed-candle trigger.
  useEffect(() => {
    if (!autoLive || !symbol.trim()) {
      setStreamConnected(false);
      return;
    }

    const intervalId = setInterval(() => {
      void loadLabData(symbol, timeframe, { silent: true, includeValidationRuns: false });
    }, AUTO_REFRESH_MS);

    const es = new EventSource(streamURL(symbol, timeframe));
    es.onopen = () => {
      setStreamConnected(true);
    };
    es.onerror = () => {
      setStreamConnected(false);
    };
    es.onmessage = (msg) => {
      if (!msg.data) return;
      try {
        const ev = JSON.parse(msg.data) as LiveCandleEvent;
        if (typeof ev?.close === "number" && ev.close > 0) {
          setAnalysis((prev) => {
            if (!prev) return prev;
            if (prev.symbol.exchangePair.toUpperCase() !== ev.symbol.toUpperCase()) {
              return prev;
            }
            return {
              ...prev,
              snapshot: {
                ...prev.snapshot,
                latestClose: ev.close,
              },
            };
          });
        }
        if (ev?.isClosed) {
          void loadLabData(symbol, timeframe, { silent: true, includeValidationRuns: false });
        }
      } catch {
        // Ignore malformed non-JSON SSE comments/pings.
      }
    };

    return () => {
      clearInterval(intervalId);
      es.close();
      setStreamConnected(false);
    };
  }, [autoLive, loadLabData, symbol, timeframe]);

  const handleLoadValidationRuns = async () => {
    setLoadingRuns(true);
    setError(null);
    try {
      const res = await fetchValidationRuns({ symbol, timeframe, limit: 40 });
      setValidationRuns(res.runs ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "خطا در دریافت گزارش‌های اعتبارسنجی");
    } finally {
      setLoadingRuns(false);
    }
  };

  const handleRunValidation = async () => {
    setValidating(true);
    setError(null);
    try {
      await runValidation({ symbol, timeframe, folds: 3 });
      const [runsRes, updatedMeta] = await Promise.all([
        fetchValidationRuns({ symbol, timeframe, limit: 40 }),
        fetchMetaDecision(symbol, timeframe),
      ]);
      setValidationRuns(runsRes.runs ?? []);
      setMetaDecision(updatedMeta);
      setLastUpdatedLabel(fmtClock(new Date()));
    } catch (err) {
      setError(err instanceof Error ? err.message : "خطا در اجرای اعتبارسنجی آماری");
    } finally {
      setValidating(false);
    }
  };

  const metaByStrategy = useMemo(() => {
    const map = new Map<string, StrategyDecision>();
    for (const s of metaDecision?.strategies ?? []) {
      map.set(s.strategyId, s);
    }
    return map;
  }, [metaDecision]);

  const latestValidationByStrategy = useMemo(() => {
    const out: ValidationRunView[] = [];
    const seen = new Set<string>();
    for (const r of validationRuns) {
      if (seen.has(r.strategyId)) continue;
      seen.add(r.strategyId);
      out.push(r);
    }
    return out;
  }, [validationRuns]);

  const trustedStrategies = useMemo(
    () => (metaDecision?.strategies ?? []).filter((s) => s.status === "TRUSTED"),
    [metaDecision]
  );
  const disabledStrategies = useMemo(
    () => (metaDecision?.strategies ?? []).filter((s) => s.status === "DISABLED"),
    [metaDecision]
  );

  const regime = analysis?.regime ?? metaDecision?.regime;
  const snap = analysis?.snapshot;

  const submitSymbol = (e: React.FormEvent) => {
    e.preventDefault();
    const cleaned = symbolInput.trim();
    if (!cleaned) return;
    if (cleaned === symbol) {
      void loadLabData(cleaned, timeframe, { silent: false, includeValidationRuns: true });
    } else {
      updateSymbol(cleaned);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      {/* Control Header */}
      <Card>
        <CardContent className="flex flex-col gap-4 p-4 sm:p-5">
          <form
            onSubmit={submitSymbol}
            className="flex flex-col gap-3 lg:flex-row lg:items-end lg:justify-between"
          >
            <div className="flex flex-1 flex-wrap items-end gap-3">
              <div className="min-w-[200px] flex-1 sm:max-w-xs">
                <label className="mb-1 block text-xs font-medium text-slate-600">
                  نماد / جفت‌ارز
                </label>
                <Input
                  dir="ltr"
                  value={symbolInput}
                  onChange={(e) => setSymbolInput(e.target.value)}
                  placeholder="SOLUSDT, BTCUSDT, GC=F, EURUSD=X"
                />
              </div>

              <div>
                <label className="mb-1 block text-xs font-medium text-slate-600">تایم‌فریم</label>
                <div
                  dir="ltr"
                  className="flex items-center gap-1 rounded-lg border border-slate-200 bg-slate-50 p-1"
                >
                  {LAB_TIMEFRAMES.map((tf) => (
                    <button
                      key={tf}
                      type="button"
                      onClick={() => updateTimeframe(tf)}
                      className={`rounded-md px-2.5 py-1 font-mono text-xs font-medium transition-colors ${
                        timeframe === tf
                          ? "bg-slate-900 text-white"
                          : "text-slate-600 hover:bg-white hover:text-slate-900"
                      }`}
                    >
                      {tf}
                    </button>
                  ))}
                </div>
              </div>

              <Button type="submit" disabled={loading} className="gap-1.5">
                {loading ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <FlaskConical className="h-4 w-4" />
                )}
                تحلیل کامل استراتژی‌ها
              </Button>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="sm"
                variant={autoLive ? "default" : "outline"}
                onClick={() => setAutoLive((prev) => !prev)}
                className={
                  autoLive
                    ? "gap-1.5 bg-emerald-700 text-white hover:bg-emerald-800"
                    : "gap-1.5"
                }
              >
                <Radio className={`h-3.5 w-3.5 ${autoLive ? "animate-pulse" : ""}`} />
                به‌روزرسانی خودکار (Live 15s)
              </Button>

              {lastUpdatedLabel && (
                <Badge variant="outline" className="gap-1.5 bg-white/90 text-xs text-slate-700">
                  <Clock className="h-3.5 w-3.5 text-slate-500" />
                  <span>آخرین بروزرسانی:</span>
                  <span dir="ltr" className="font-mono">
                    {lastUpdatedLabel}
                  </span>
                  {autoLive && streamConnected && (
                    <span className="h-2 w-2 rounded-full bg-emerald-500" title="متصل به استریم زنده" />
                  )}
                </Badge>
              )}
            </div>
          </form>

          <div dir="ltr" className="flex flex-wrap items-center gap-1.5">
            {QUICK_SYMBOLS.map((qSym) => (
              <Button
                key={qSym}
                type="button"
                size="sm"
                variant={symbol.toUpperCase() === qSym ? "default" : "outline"}
                onClick={() => {
                  setSymbolInput(qSym);
                  updateSymbol(qSym);
                }}
                className="font-mono text-xs"
              >
                {qSym}
              </Button>
            ))}
            {cachedSymbols
              .filter((cs) => !QUICK_SYMBOLS.includes(cs.symbol.exchangePair))
              .slice(0, 4)
              .map((cs) => (
                <Button
                  key={cs.symbol.id}
                  type="button"
                  size="sm"
                  variant={
                    symbol.toUpperCase() === cs.symbol.exchangePair ? "default" : "outline"
                  }
                  onClick={() => {
                    setSymbolInput(cs.symbol.exchangePair);
                    updateSymbol(cs.symbol.exchangePair);
                  }}
                  className="font-mono text-xs"
                >
                  {cs.symbol.exchangePair}
                </Button>
              ))}
          </div>

          {error && (
            <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">
              {error}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Market Regime & DataSnapshot Telemetry Strip */}
      {(analysis || metaDecision) && (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
          <Card>
            <CardContent className="p-3.5">
              <div className="flex items-center justify-between text-xs text-slate-500">
                <InfoTooltip term="Market Regime" label="رژیم فعلی بازار" align="start" />
                <span dir="ltr" className="font-mono">
                  {analysis?.symbol.exchangePair ?? symbol}
                </span>
              </div>
              <div className="mt-1.5 flex items-center justify-between gap-2">
                <span className="text-base font-bold text-slate-900">
                  {regime ? (REGIME_LABELS[regime.regime] ?? regime.regime) : "—"}
                </span>
                {regime && (
                  <span dir="ltr" className="font-mono text-xs text-slate-600">
                    ADX {fmtNum(regime.adx, 1)}
                  </span>
                )}
              </div>
              {regime && (
                <p className="mt-1 text-[11px] text-slate-500">
                  صدک نوسان ATR:{" "}
                  <span dir="ltr" className="font-mono">
                    {fmtNum(regime.atrPercentile, 0)}%
                  </span>
                </p>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardContent className="p-3.5">
              <p className="text-xs text-slate-500">آخرین قیمت و کندل‌ها</p>
              <p dir="ltr" className="mt-1.5 text-right font-mono text-base font-bold text-slate-900">
                {fmtPrice(snap?.latestClose)}
              </p>
              <p className="mt-1 text-[11px] text-slate-500">
                {(snap?.candleCount ?? 0).toLocaleString("fa-IR")} کندل ({timeframe})
                {snap?.htfTimeframe ? ` · HTF ${snap.htfTimeframe}` : ""}
              </p>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="p-3.5">
              <div className="text-xs text-slate-500">
                <InfoTooltip term="Funding Rate" label="فاندینگ ریت فیوچرز" align="start" />
              </div>
              <p dir="ltr" className="mt-1.5 text-right font-mono text-base font-bold text-slate-900">
                {snap?.fundingRate !== undefined && snap.fundingRate !== null
                  ? `${fmtNum(snap.fundingRate * 100, 4)}%`
                  : "N/A"}
              </p>
              <div className="mt-1 text-[11px] text-slate-500">
                <InfoTooltip term="Open Interest" label="OI:" align="start" />{" "}
                <span dir="ltr" className="font-mono">
                  {snap?.openInterest !== undefined && snap.openInterest !== null
                    ? snap.openInterest.toLocaleString("en-US", { maximumFractionDigits: 0 })
                    : "N/A"}
                </span>
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="p-3.5">
              <div className="text-xs text-slate-500">
                <InfoTooltip
                  term="Order Book Imbalance"
                  label="تعادل دفتر سفارش"
                  align="end"
                />
              </div>
              <p dir="ltr" className="mt-1.5 text-right font-mono text-base font-bold text-slate-900">
                {snap?.orderBookImbalance !== undefined && snap.orderBookImbalance !== null
                  ? `${snap.orderBookImbalance >= 0 ? "+" : ""}${fmtNum(snap.orderBookImbalance, 2)}`
                  : "N/A"}
              </p>
              <p className="mt-1 text-[11px] text-slate-500">
                اسپرد:{" "}
                <span dir="ltr" className="font-mono">
                  {snap?.spreadBps !== undefined && snap.spreadBps !== null
                    ? `${fmtNum(snap.spreadBps, 1)} bps`
                    : "N/A"}
                </span>
              </p>
            </CardContent>
          </Card>

          <Card>
            <CardContent className="p-3.5">
              <p className="text-xs text-slate-500">برآیند اولیه آراء (۱۰ استراتژی)</p>
              <div className="mt-1.5 flex items-center justify-between gap-2">
                {signalBadge(analysis?.consensus.signal ?? "NEUTRAL")}
                <span dir="ltr" className="font-mono text-xs text-slate-700">
                  {analysis?.consensus.longVotes ?? 0}L / {analysis?.consensus.shortVotes ?? 0}S
                </span>
              </div>
              <p className="mt-1 text-[11px] text-slate-500">
                رویدادهای تقویم کلان:{" "}
                {(snap?.macroEventsCount ?? 0).toLocaleString("fa-IR")}
              </p>
            </CardContent>
          </Card>
        </div>
      )}

      {/* 4 Category Cards Grid */}
      <div className="grid gap-4 lg:grid-cols-2">
        {CATEGORY_META.map((cat) => {
          const Icon = cat.icon;
          const votes: StrategyVote[] = analysis?.categories?.[cat.key] ?? [];
          return (
            <Card key={cat.key} className="flex flex-col">
              <CardHeader className="border-b border-slate-100 pb-3">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <div className="rounded-lg bg-slate-100 p-2 text-slate-700">
                      <Icon className="h-4 w-4" />
                    </div>
                    <div>
                      <CardTitle className="text-sm font-semibold text-slate-900">
                        {cat.titleFa}
                      </CardTitle>
                      <p className="text-xs text-slate-500">{cat.subtitleFa}</p>
                    </div>
                  </div>
                  <Badge variant="outline" className="font-mono">
                    {votes.length} استراتژی
                  </Badge>
                </div>
              </CardHeader>

              <CardContent className="flex flex-1 flex-col gap-3 p-4">
                {loading && votes.length === 0 ? (
                  <div className="flex items-center justify-center gap-2 py-8 text-xs text-slate-500">
                    <Loader2 className="h-4 w-4 animate-spin" />
                    در حال ارزیابی استراتژی‌ها...
                  </div>
                ) : votes.length === 0 ? (
                  <p className="py-6 text-center text-xs text-slate-500">
                    داده‌ای برای این دسته ثبت نشده است.
                  </p>
                ) : (
                  votes.map((v) => {
                    const sd = metaByStrategy.get(v.strategyId);
                    const confPct = normalizeConfidencePct(v.confidence);
                    return (
                      <div
                        key={v.strategyId}
                        className="rounded-xl border border-slate-200/80 bg-slate-50/70 p-3 transition-colors hover:bg-white"
                      >
                        <div className="flex flex-wrap items-start justify-between gap-2">
                          <div className="flex items-center gap-1.5">
                            <span className="text-sm font-semibold text-slate-900">
                              {v.nameFa}
                            </span>
                            <InfoTooltip
                              title={v.nameFa}
                              description={v.descriptionFa}
                              align="start"
                            />
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5">
                            {signalBadge(v.signal)}
                            {sd && (
                              <Badge
                                variant={sd.status === "TRUSTED" ? "info" : "outline"}
                                className={
                                  sd.status === "TRUSTED"
                                    ? "gap-1 border-emerald-200 bg-emerald-50 text-emerald-800"
                                    : "gap-1 border-slate-200 bg-white text-slate-500"
                                }
                              >
                                {sd.status === "TRUSTED" ? "مورد اعتماد" : "غیرفعال"}
                              </Badge>
                            )}
                          </div>
                        </div>

                        <div className="mt-2 flex flex-wrap items-center gap-3 text-xs text-slate-600">
                          <span>
                            اعتماد:{" "}
                            <strong dir="ltr" className="font-mono text-slate-900">
                              {confPct}%
                            </strong>
                          </span>
                          <span>
                            ریسک به ریوارد:{" "}
                            <strong dir="ltr" className="font-mono text-slate-900">
                              {v.expectedRR > 0 ? `1:${fmtNum(v.expectedRR, 2)}` : "—"}
                            </strong>
                          </span>
                          {v.signal !== "NEUTRAL" && v.entry > 0 && (
                            <span dir="ltr" className="font-mono text-[11px] text-slate-500">
                              Entry {fmtPrice(v.entry)} | SL {fmtPrice(v.stopLoss)} | TP{" "}
                              {fmtPrice(v.takeProfit)}
                            </span>
                          )}
                        </div>

                        <p className="mt-2 text-xs leading-relaxed text-slate-700">
                          {v.reasonFa}
                        </p>
                      </div>
                    );
                  })
                )}
              </CardContent>
            </Card>
          );
        })}
      </div>

      {/* Prominent Bottom Final Consensus & Statistical Validation Card */}
      <Card
        className={`border-2 ${
          metaDecision?.decision === "LONG"
            ? "border-emerald-300 bg-emerald-50/40"
            : metaDecision?.decision === "SHORT"
              ? "border-red-300 bg-red-50/40"
              : "border-slate-300 bg-white/95"
        }`}
      >
        <CardHeader className="border-b border-slate-200/80 pb-4">
          <div className="flex flex-col justify-between gap-3 md:flex-row md:items-center">
            <div className="flex flex-col gap-1">
              <div className="flex flex-wrap items-center gap-2">
                <CardTitle className="text-base font-bold text-slate-900 sm:text-lg">
                  تصمیم نهایی متا-استراتژی (Meta-Strategy Final Decision)
                </CardTitle>
                {signalBadge(metaDecision?.decision ?? "NO_TRADE")}
                {metaDecision && metaDecision.confidence > 0 && (
                  <Badge variant="info" className="font-mono">
                    اعتماد: {normalizeConfidencePct(metaDecision.confidence)}%
                  </Badge>
                )}
              </div>
              <p className="text-sm leading-relaxed text-slate-700">
                {metaDecision?.reasonFa ??
                  "متا-استراتژی پس از بررسی رژیم، تاییدیه آماری Walk-Forward/Monte Carlo و امید ریاضی زنده تصمیم نهایی را صادر می‌کند."}
              </p>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={loadingRuns || validating}
                onClick={() => void handleLoadValidationRuns()}
                className="gap-1.5"
              >
                {loadingRuns ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <RefreshCw className="h-4 w-4" />
                )}
                گزارش اعتبارسنجی ذخیره‌شده
              </Button>
              <Button
                type="button"
                disabled={validating}
                onClick={() => void handleRunValidation()}
                className="gap-1.5"
              >
                {validating ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                اجرای آزمون آماری (Walk-Forward و مونت‌کارلو)
              </Button>
            </div>
          </div>
        </CardHeader>

        <CardContent className="flex flex-col gap-5 p-4 sm:p-5">
          {/* Consensus Execution Box */}
          {metaDecision && (
            <div className="grid gap-3 rounded-xl border border-slate-200 bg-white/90 p-3.5 sm:grid-cols-2 lg:grid-cols-4">
              <div>
                <p className="text-xs text-slate-500">وزن آراء تاییدشده</p>
                <p dir="ltr" className="mt-1 text-right font-mono text-sm font-semibold text-slate-900">
                  LONG {fmtNum(metaDecision.longWeight, 2)} / SHORT{" "}
                  {fmtNum(metaDecision.shortWeight, 2)}
                </p>
              </div>
              <div>
                <p className="text-xs text-slate-500">استراتژی‌های مورد اعتماد / غیرفعال</p>
                <p className="mt-1 text-sm font-semibold text-slate-900">
                  <span className="text-emerald-700">{metaDecision.trustedCount} مورد اعتماد</span>
                  {" · "}
                  <span className="text-slate-600">{metaDecision.disabledCount} غیرفعال</span>
                </p>
              </div>
              <div>
                <p className="text-xs text-slate-500">استراتژی مبنای اجرا</p>
                {metaDecision.winningStrategyId ? (
                  <p
                    dir="ltr"
                    className="mt-1 text-right font-mono text-sm font-semibold text-slate-900"
                  >
                    {metaDecision.winningStrategyId}
                  </p>
                ) : (
                  <p className="mt-1 text-sm font-semibold text-slate-900">ندارد (NO_TRADE)</p>
                )}
              </div>
              <div>
                <p className="text-xs text-slate-500">محدوده ورود / حد ضرر / حد سود</p>
                {metaDecision.decision !== "NO_TRADE" && metaDecision.entry ? (
                  <p dir="ltr" className="mt-1 text-right font-mono text-xs font-semibold text-slate-900">
                    {fmtPrice(metaDecision.entry)} | SL {fmtPrice(metaDecision.stopLoss)} | TP{" "}
                    {fmtPrice(metaDecision.takeProfit)} (1:{fmtNum(metaDecision.expectedRR, 2)})
                  </p>
                ) : (
                  <p className="mt-1 text-xs text-slate-500">موقعیت جدیدی صادر نشد</p>
                )}
              </div>
            </div>
          )}

          {/* Trusted vs Disabled Rationale Columns */}
          <div className="grid gap-4 lg:grid-cols-2">
            <div className="rounded-xl border border-emerald-200/80 bg-white/80 p-3.5">
              <div className="mb-2 flex items-center justify-between">
                <h4 className="inline-flex items-center gap-1.5 text-sm font-semibold text-emerald-800">
                  <ShieldCheck className="h-4 w-4" />
                  استراتژی‌های مورد اعتماد ({trustedStrategies.length})
                </h4>
                <InfoTooltip term="Expectancy" label="شرط ≥ 0.15R" align="end" className="text-xs text-slate-500" />
              </div>
              {trustedStrategies.length === 0 ? (
                <p className="text-xs leading-relaxed text-slate-500">
                  در حال حاضر هیچ استراتژی‌ای هم‌زمان هر سه شرط تایید آماری، تطابق رژیم و امید ریاضی زنده را پاس نکرده است.
                </p>
              ) : (
                <ul className="space-y-2 text-xs">
                  {trustedStrategies.map((sd) => (
                    <li
                      key={sd.strategyId}
                      className="rounded-lg border border-emerald-100 bg-emerald-50/50 p-2.5"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-semibold text-slate-900">{sd.nameFa}</span>
                        <div className="flex items-center gap-1.5">
                          {signalBadge(sd.vote)}
                          <span dir="ltr" className="font-mono text-[11px] text-emerald-800">
                            W={fmtNum(sd.weight, 2)}
                          </span>
                        </div>
                      </div>
                      <p className="mt-1 leading-relaxed text-slate-700">{sd.reasonFa}</p>
                    </li>
                  ))}
                </ul>
              )}
            </div>

            <div className="rounded-xl border border-slate-200 bg-white/80 p-3.5">
              <div className="mb-2 flex items-center justify-between">
                <h4 className="inline-flex items-center gap-1.5 text-sm font-semibold text-slate-800">
                  <ShieldX className="h-4 w-4 text-amber-600" />
                  استراتژی‌های غیرفعال / فیلترشده ({disabledStrategies.length})
                </h4>
                <span className="text-[11px] text-slate-500">محافظت در برابر استراتژی‌های تاییدنشده</span>
              </div>
              {disabledStrategies.length === 0 ? (
                <p className="text-xs text-slate-500">استراتژی غیرفعالی وجود ندارد.</p>
              ) : (
                <ul className="max-h-60 space-y-2 overflow-y-auto pe-1 text-xs">
                  {disabledStrategies.map((sd) => (
                    <li
                      key={sd.strategyId}
                      className="rounded-lg border border-slate-200/80 bg-slate-50 p-2.5"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-semibold text-slate-800">{sd.nameFa}</span>
                        <span dir="ltr" className="font-mono text-[11px] text-slate-500">
                          {sd.vote}
                        </span>
                      </div>
                      <p className="mt-1 leading-relaxed text-slate-600">{sd.reasonFa}</p>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>

          {/* Statistical Validation Report Panel */}
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
              <div>
                <h4 className="inline-flex items-center gap-1.5 text-sm font-bold text-slate-900">
                  <BarChart3 className="h-4 w-4 text-emerald-700" />
                  گزارش اثبات آماری (Statistical Validation Report)
                </h4>
                <div className="mt-1 flex flex-wrap items-center gap-3 text-xs text-slate-600">
                  <InfoTooltip term="Walk-Forward OOS" label="OOS ≥ 30 معامله (۳ فولد ۷۰/۳۰)" align="start" />
                  <span>·</span>
                  <InfoTooltip term="Sharpe Ratio" label="Sharpe > 1.5" />
                  <span>·</span>
                  <InfoTooltip term="Profit Factor" label="PF > 1.3" />
                  <span>·</span>
                  <InfoTooltip term="Monte Carlo p95" label="MC p95 DD ≤ 15%" align="end" />
                </div>
              </div>
              <Badge variant="outline" className="font-mono text-xs">
                {latestValidationByStrategy.length} گزارش ثبت‌شده برای{" "}
                <span dir="ltr" className="ms-1">
                  {symbol} ({timeframe})
                </span>
              </Badge>
            </div>

            {latestValidationByStrategy.length === 0 ? (
              <div className="flex items-center gap-2 rounded-lg border border-dashed border-slate-300 bg-slate-50 px-4 py-6 text-xs text-slate-600">
                <AlertTriangle className="h-4 w-4 shrink-0 text-amber-600" />
                هنوز گزارش اعتبارسنجی آماری برای این نماد و تایم‌فریم ذخیره نشده است. روی دکمه
                «اجرای آزمون آماری» کلیک کنید تا آزمون Walk-Forward و شبیه‌سازی ۱٬۰۰۰تایی مونت‌کارلو انجام شود.
              </div>
            ) : (
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>استراتژی</TableHead>
                      <TableHead>وضعیت مجوز</TableHead>
                      <TableHead>معاملات OOS</TableHead>
                      <TableHead>
                        <InfoTooltip term="Sharpe Ratio" label="Sharpe OOS" />
                      </TableHead>
                      <TableHead>
                        <InfoTooltip term="Profit Factor" label="Profit Factor" />
                      </TableHead>
                      <TableHead>
                        <InfoTooltip term="Expectancy" label="Expectancy (R)" />
                      </TableHead>
                      <TableHead>
                        <InfoTooltip term="Monte Carlo p95" label="MC p95 DD" align="end" />
                      </TableHead>
                      <TableHead>بازده کف (MC p5)</TableHead>
                      <TableHead>تحلیل فارسی</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {latestValidationByStrategy.map((run) => {
                      const isExpanded = expandedRunId === run.id;
                      const explain = run.result?.explainFa;
                      return (
                        <Fragment key={run.id}>
                          <TableRow>
                            <TableCell className="font-medium text-slate-900">
                              <span className="block">{run.result?.strategyNameFa ?? run.strategyId}</span>
                              <span dir="ltr" className="font-mono text-[11px] text-slate-500">
                                {run.strategyId}
                              </span>
                            </TableCell>
                            <TableCell>
                              {run.approved ? (
                                <Badge variant="success" className="gap-1">
                                  <CheckCircle2 className="h-3.5 w-3.5" />
                                  تایید شده
                                </Badge>
                              ) : (
                                <Badge
                                  variant="outline"
                                  className="gap-1 border-red-200 bg-red-100 text-red-800"
                                >
                                  رد شده
                                </Badge>
                              )}
                            </TableCell>
                            <TableCell dir="ltr" className="text-right font-mono text-xs">
                              {run.oosSampleSize}
                            </TableCell>
                            <TableCell
                              dir="ltr"
                              className={`text-right font-mono text-xs font-semibold ${
                                run.oosSharpe > 1.5 ? "text-emerald-700" : "text-red-600"
                              }`}
                            >
                              {fmtNum(run.oosSharpe, 2)}
                            </TableCell>
                            <TableCell
                              dir="ltr"
                              className={`text-right font-mono text-xs font-semibold ${
                                run.oosProfitFactor > 1.3 ? "text-emerald-700" : "text-red-600"
                              }`}
                            >
                              {fmtNum(run.oosProfitFactor, 2)}
                            </TableCell>
                            <TableCell dir="ltr" className="text-right font-mono text-xs">
                              {fmtNum(run.oosExpectancyR, 2)}R
                            </TableCell>
                            <TableCell
                              dir="ltr"
                              className={`text-right font-mono text-xs font-semibold ${
                                run.oosSampleSize > 0 && run.monteCarloP95Drawdown <= 15
                                  ? "text-emerald-700"
                                  : "text-red-600"
                              }`}
                            >
                              {fmtNum(run.monteCarloP95Drawdown, 2)}%
                            </TableCell>
                            <TableCell dir="ltr" className="text-right font-mono text-xs">
                              {fmtNum(run.monteCarloP5Return, 2)}%
                            </TableCell>
                            <TableCell>
                              <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                onClick={() =>
                                  setExpandedRunId(isExpanded ? null : run.id)
                                }
                                className="h-7 px-2 text-xs text-emerald-700 hover:text-emerald-900"
                              >
                                {isExpanded ? "بستن" : "جزئیات"}
                              </Button>
                            </TableCell>
                          </TableRow>
                          {isExpanded && (
                            <TableRow key={`${run.id}-details`} className="bg-slate-50/90">
                              <TableCell colSpan={9} className="p-3 text-xs leading-relaxed text-slate-700">
                                <div className="space-y-1.5">
                                  {!run.approved && run.rejectionReasonFa && (
                                    <p className="font-semibold text-red-700">
                                      دلیل رد شدن: {run.rejectionReasonFa}
                                    </p>
                                  )}
                                  {explain ? (
                                    <>
                                      <p>{explain.summary}</p>
                                      <p>{explain.sharpe}</p>
                                      <p>{explain.profitFactor}</p>
                                      <p>{explain.expectancy}</p>
                                      <p>{explain.monteCarlo}</p>
                                      <p className="font-medium text-slate-900">{explain.verdict}</p>
                                    </>
                                  ) : (
                                    <p>{run.rejectionReasonFa || "جزئیات متنی در دسترس نیست."}</p>
                                  )}
                                </div>
                              </TableCell>
                            </TableRow>
                          )}
                        </Fragment>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
