"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AlertOctagon, Bot, Loader2, Play, RefreshCw, Square } from "lucide-react";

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
  botStreamURL,
  fetchBotPredictions,
  fetchBotStatus,
  fetchBotStrategyStats,
  startBot,
  stopBot,
  triggerKillSwitch,
  type BotStatus,
  type PredictionItem,
  type StrategyStatItem,
} from "@/lib/api";

const STRATEGY_LABELS: Record<string, string> = {
  ema_cross: "تقاطع میانگین‌های متحرک (EMA 20/50/200)",
  rsi_mean_reversion: "بازگشت به میانگین RSI و حمایت/مقاومت",
  donchian_breakout: "شکست کانال دونچین (۲۰ کندلی)",
  bollinger_squeeze: "فشردگی بولینگر و رهاسازی نوسان",
  vwap_reversion: "بازگشت به میانگین وزنی حجم (VWAP)",
  mtf_ema_alignment: "هم‌راستایی EMA چندتایم‌فریمی (20/50)",
  macro_news_filter: "فیلتر اخبار اقتصادی و رویدادهای کلان",
  macro_trend_bias: "سوگیری کلان (DXY / طلا / بیت‌کوین)",
  inflation_trend_bias: "سوگیری کلان تورم و بازده واقعی (GC=F / CL=F)",
  volatility_regime_break: "شکست رژیم نوسان (ATR + ADX)",
  market_structure_ob_fvg: "ساختار بازار و اردر بلاک / FVG",
  momentum_factor: "فاکتور مومنتوم تعدیل‌شده به ریسک (۱۲ ساعته)",
  correlation_breakdown: "شکست همبستگی پیرسون (۲۰ کندلی)",
  zscore_mean_reversion: "بازگشت آماری به میانگین (Z-Score 20)",
  funding_oi_sentiment: "احساسات مشتقات (فاندینگ، OI و دفتر سفارش)",
  onchain_activity_spike: "جهش فعالیت آن‌چین و سرعت گردش حجم",
  trend_ob_fvg: "پولبک روند (OB / FVG)",
  liquidity_sweep_reversal: "بازگشت شکار نقدینگی",
  breakout_retest: "شکست و پولبک (BOS)",
};

const REGIME_LABELS: Record<string, string> = {
  TRENDING_UP: "روند صعودی",
  TRENDING_DOWN: "روند نزولی",
  RANGING: "رنج / خنثی",
  HIGH_VOLATILITY: "نوسان شدید",
};

function fmtNum(v: number, digits = 2): string {
  return v.toLocaleString("en-US", { minimumFractionDigits: digits, maximumFractionDigits: digits });
}

function fmtPrice(v: number): string {
  return v.toLocaleString("en-US", { maximumFractionDigits: 6 });
}

export function BotDashboard() {
  const [status, setStatus] = useState<BotStatus | null>(null);
  const [predictions, setPredictions] = useState<PredictionItem[]>([]);
  const [stats, setStats] = useState<StrategyStatItem[]>([]);
  const [symbolsInput, setSymbolsInput] = useState("SOLUSDT, BTCUSDT, ETHUSDT, GC=F, EURUSD=X");
  const [timeframesInput, setTimeframesInput] = useState("15m, 1h");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const loadAbortRef = useRef<AbortController | null>(null);

  const loadAll = useCallback(async () => {
    loadAbortRef.current?.abort();
    const controller = new AbortController();
    loadAbortRef.current = controller;

    try {
      const [st, predsRes, statsRes] = await Promise.all([
        fetchBotStatus(controller.signal),
        fetchBotPredictions(80, undefined, undefined, undefined, controller.signal),
        fetchBotStrategyStats(controller.signal),
      ]);
      if (controller.signal.aborted || loadAbortRef.current !== controller) {
        return;
      }
      setStatus(st);
      setPredictions(predsRes.predictions ?? []);
      setStats(statsRes.stats ?? []);
      setError(null);
    } catch (err) {
      if (
        controller.signal.aborted ||
        loadAbortRef.current !== controller ||
        (err instanceof DOMException && err.name === "AbortError")
      ) {
        return;
      }
      setError(err instanceof Error ? err.message : "خطا در دریافت وضعیت ربات");
    }
  }, []);

  useEffect(() => {
    void loadAll();
    const timer = setInterval(() => {
      void loadAll();
    }, 10000);

    const es = new EventSource(botStreamURL());
    es.addEventListener("prediction", () => {
      void loadAll();
    });

    return () => {
      clearInterval(timer);
      es.close();
      loadAbortRef.current?.abort();
      loadAbortRef.current = null;
    };
  }, [loadAll]);

  const handleToggleStartStop = async () => {
    setBusy(true);
    setError(null);
    try {
      if (status?.running) {
        const next = await stopBot();
        setStatus(next);
      } else {
        const symbols = symbolsInput
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean);
        const timeframes = timeframesInput
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean);
        const next = await startBot({ symbols, timeframes });
        setStatus(next);
      }
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "خطا در تغییر وضعیت ربات");
    } finally {
      setBusy(false);
    }
  };

  const handleKillSwitch = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await triggerKillSwitch();
      setStatus(res.status);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "خطا در اجرای توقف اضطراری");
    } finally {
      setBusy(false);
    }
  };

  const kpiAggregate = useMemo(() => {
    const resolved = predictions.filter((p) => p.status !== "PENDING" && p.actualR !== undefined);
    if (resolved.length > 0) {
      let wins = 0;
      let sumR = 0;
      for (const p of resolved) {
        const r = p.actualR ?? 0;
        if (r > 0) wins++;
        sumR += r;
      }
      return {
        winRatePct: (wins / resolved.length) * 100,
        expectancyR: sumR / resolved.length,
        sampleCount: resolved.length,
      };
    }

    let totalSample = 0;
    let weightedWin = 0;
    let weightedExp = 0;
    for (const s of stats) {
      if (s.sampleSize <= 0) continue;
      totalSample += s.sampleSize;
      weightedWin += s.winRate * s.sampleSize;
      weightedExp += s.expectancyR * s.sampleSize;
    }
    if (totalSample === 0) {
      return { winRatePct: 0, expectancyR: 0, sampleCount: 0 };
    }
    return {
      winRatePct: (weightedWin / totalSample) * 100,
      expectancyR: weightedExp / totalSample,
      sampleCount: totalSample,
    };
  }, [predictions, stats]);

  const dailyPnl = status?.dailyPnlPct ?? 0;

  return (
    <div className="flex flex-col gap-5">
      {/* Control Bar */}
      <Card>
        <CardContent className="flex flex-col gap-4 p-4 sm:p-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <div className="inline-flex items-center gap-2 text-base font-semibold text-slate-900">
                <Bot className="h-5 w-5 text-emerald-700" />
                کنترل ربات خودکار
              </div>
              <Badge variant="info">معامله آزمایشی / Paper</Badge>
              <Badge variant={status?.running ? "success" : "secondary"}>
                {status?.running ? "در حال اجرا" : "متوقف"}
              </Badge>
              {status?.killSwitchActive && (
                <Badge className="border-red-200 bg-red-100 text-red-800">
                  توقف اضطراری فعال شد
                </Badge>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                variant={status?.running ? "outline" : "default"}
                disabled={busy}
                onClick={() => void handleToggleStartStop()}
                className="gap-1.5"
              >
                {busy ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : status?.running ? (
                  <Square className="h-4 w-4" />
                ) : (
                  <Play className="h-4 w-4" />
                )}
                {status?.running ? "توقف ربات" : "شروع ربات"}
              </Button>

              <Button
                type="button"
                disabled={busy}
                onClick={() => void handleKillSwitch()}
                className="gap-1.5 bg-red-600 text-white hover:bg-red-700"
              >
                <AlertOctagon className="h-4 w-4" />
                توقف اضطراری (Kill Switch)
              </Button>

              <Button
                type="button"
                variant="outline"
                size="icon"
                disabled={busy}
                onClick={() => void loadAll()}
                title="بروزرسانی اطلاعات"
                aria-label="بروزرسانی اطلاعات"
              >
                <RefreshCw className="h-4 w-4" />
              </Button>
            </div>
          </div>

          <div className="grid gap-3 md:grid-cols-[2fr_1fr]">
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-500">
                نمادهای تحت نظر (جداشده با کاما)
              </label>
              <Input
                dir="ltr"
                value={symbolsInput}
                onChange={(e) => setSymbolsInput(e.target.value)}
                disabled={status?.running}
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium text-slate-500">
                تایم‌فریم‌ها
              </label>
              <Input
                dir="ltr"
                value={timeframesInput}
                onChange={(e) => setTimeframesInput(e.target.value)}
                disabled={status?.running}
              />
            </div>
          </div>

          {error && (
            <p className="rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">
              {error}
            </p>
          )}
          {status?.lastError && (
            <p className="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800">
              آخرین هشدار موتور: <span dir="ltr">{status.lastError}</span>
            </p>
          )}
        </CardContent>
      </Card>

      {/* KPI Cards */}
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
        <Card>
          <CardHeader>
            <CardTitle className="text-xs text-slate-500">سرمایه آزمایشی (Equity)</CardTitle>
          </CardHeader>
          <CardContent>
            <p dir="ltr" className="text-right text-2xl font-bold text-slate-900">
              ${fmtNum(status?.equity ?? 10000)}
            </p>
            <p className="mt-1 text-[11px] text-slate-500">
              سود/زیان باز:{" "}
              <span dir="ltr" className="font-mono">
                ${fmtNum(status?.unrealizedPnl ?? 0)}
              </span>
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="text-xs text-slate-500">سود/زیان امروز (UTC)</CardTitle>
          </CardHeader>
          <CardContent>
            <p
              dir="ltr"
              className={`text-right text-2xl font-bold ${
                dailyPnl > 0 ? "text-emerald-700" : dailyPnl < 0 ? "text-red-600" : "text-slate-900"
              }`}
            >
              {dailyPnl >= 0 ? "+" : ""}
              {fmtNum(dailyPnl)}%
            </p>
            <p className="mt-1 text-[11px] text-slate-500">حد قطع مدار روزانه: 2.5%-</p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="text-xs text-slate-500">موقعیت‌های باز</CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-2xl font-bold text-slate-900">
              {(status?.openPositionsCount ?? 0).toLocaleString("fa-IR")} / ۳
            </p>
            <p className="mt-1 text-[11px] text-slate-500">سقف مجاز هم‌زمان: ۳ معامله</p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="text-xs text-slate-500">
              <InfoTooltip term="Expectancy" label="امید ریاضی کل (Expectancy)" align="start" />
            </CardTitle>
          </CardHeader>
          <CardContent>
            <p
              dir="ltr"
              className={`text-right text-2xl font-bold ${
                kpiAggregate.expectancyR >= 0.15
                  ? "text-emerald-700"
                  : kpiAggregate.expectancyR < 0
                    ? "text-red-600"
                    : "text-slate-900"
              }`}
            >
              {kpiAggregate.expectancyR >= 0 ? "+" : ""}
              {fmtNum(kpiAggregate.expectancyR, 3)}R
            </p>
            <p className="mt-1 text-[11px] text-slate-500">
              بر اساس {kpiAggregate.sampleCount.toLocaleString("fa-IR")} نمونه ارزیابی‌شده
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="text-xs text-slate-500">نرخ برد (Win Rate)</CardTitle>
          </CardHeader>
          <CardContent>
            <p dir="ltr" className="text-right text-2xl font-bold text-slate-900">
              {fmtNum(kpiAggregate.winRatePct, 1)}%
            </p>
            <p className="mt-1 text-[11px] text-slate-500">حداقل R:R مجاز: ۲.۰</p>
          </CardContent>
        </Card>
      </div>

      {/* Active Regimes & Recent Decisions */}
      {(Object.keys(status?.activeRegimes ?? {}).length > 0 || (status?.recentDecisions?.length ?? 0) > 0) && (
        <div className="grid gap-4 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>
                <InfoTooltip term="Market Regime" label="رژیم فعال بازار" align="start" />
              </CardTitle>
            </CardHeader>
            <CardContent className="flex flex-wrap gap-2">
              {Object.keys(status?.activeRegimes ?? {}).length === 0 ? (
                <p className="text-xs text-slate-500">پس از اولین چرخه ربات نمایش داده می‌شود.</p>
              ) : (
                Object.entries(status?.activeRegimes ?? {}).map(([k, reg]) => (
                  <Badge key={k} variant="outline" className="gap-1.5">
                    <span dir="ltr" className="font-mono text-slate-700">
                      {k}
                    </span>
                    <span>→</span>
                    <span>{REGIME_LABELS[reg] ?? reg}</span>
                  </Badge>
                ))
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>آخرین تصمیم‌های فیلتر و ریسک</CardTitle>
            </CardHeader>
            <CardContent className="max-h-40 space-y-1.5 overflow-y-auto text-xs">
              {(status?.recentDecisions ?? []).length === 0 ? (
                <p className="text-slate-500">هنوز تصمیمی ثبت نشده است.</p>
              ) : (
                status?.recentDecisions.slice(0, 8).map((d, idx) => (
                  <div key={idx} className="flex items-start justify-between gap-2 border-b border-slate-100 pb-1">
                    <div className="flex items-center gap-1.5">
                      <Badge
                        variant={
                          d.action === "OPENED"
                            ? "success"
                            : d.action === "KILL_SWITCH"
                              ? "outline"
                              : "secondary"
                        }
                        className={d.action === "KILL_SWITCH" ? "border-red-200 bg-red-100 text-red-800" : undefined}
                      >
                        {d.action}
                      </Badge>
                      <span dir="ltr" className="font-mono text-slate-700">
                        {d.symbol}
                      </span>
                    </div>
                    <span dir="ltr" className="truncate text-left text-slate-500">
                      {d.reason}
                    </span>
                  </div>
                ))
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {/* Open Positions if any */}
      {(status?.openPositions?.length ?? 0) > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>موقعیت‌های باز آزمایشی (Paper)</CardTitle>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>نماد</TableHead>
                  <TableHead>جهت</TableHead>
                  <TableHead>استراتژی</TableHead>
                  <TableHead>حجم</TableHead>
                  <TableHead>ورود</TableHead>
                  <TableHead>حد ضرر</TableHead>
                  <TableHead>حد سود</TableHead>
                  <TableHead>سود/زیان باز</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {status?.openPositions.map((pos) => (
                  <TableRow key={pos.tradeId}>
                    <TableCell dir="ltr" className="text-right font-mono font-medium">
                      {pos.symbol.exchangePair}
                    </TableCell>
                    <TableCell>
                      <Badge variant={pos.side === "LONG" ? "success" : "outline"}>
                        {pos.side}
                      </Badge>
                    </TableCell>
                    <TableCell>{STRATEGY_LABELS[pos.strategyId ?? ""] ?? pos.strategyId ?? "—"}</TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {fmtNum(pos.quantity, 4)}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {fmtPrice(pos.entryPrice)}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono text-rose-700">
                      {fmtPrice(pos.stopLoss)}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono text-emerald-700">
                      {fmtPrice(pos.takeProfit)}
                    </TableCell>
                    <TableCell
                      dir="ltr"
                      className={`text-right font-mono font-semibold ${
                        pos.unrealizedPnl >= 0 ? "text-emerald-700" : "text-red-600"
                      }`}
                    >
                      ${fmtNum(pos.unrealizedPnl)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}

      {/* Strategy Experience Table */}
      <Card>
        <CardHeader>
          <CardTitle>جدول تجربه استراتژی‌ها (StrategyStats)</CardTitle>
        </CardHeader>
        <CardContent>
          {stats.length === 0 ? (
            <p className="text-sm text-slate-500">
              هنوز آماری ثبت نشده است. با اجرای بک‌تست یا چرخه‌های ربات، جدول خودارزیابی تکمیل می‌شود.
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>نماد</TableHead>
                  <TableHead>تایم‌فریم</TableHead>
                  <TableHead>استراتژی</TableHead>
                  <TableHead>رژیم</TableHead>
                  <TableHead>نمونه‌ها</TableHead>
                  <TableHead>نرخ برد</TableHead>
                  <TableHead>
                    <InfoTooltip term="Expectancy" label="امید ریاضی (R)" />
                  </TableHead>
                  <TableHead>
                    <InfoTooltip term="Profit Factor" label="ضریب سود" />
                  </TableHead>
                  <TableHead>وضعیت خودکار</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {stats.map((st) => (
                  <TableRow key={st.id}>
                    <TableCell dir="ltr" className="text-right font-mono font-medium">
                      {st.exchangePair || st.symbolId}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {st.timeframe}
                    </TableCell>
                    <TableCell>{STRATEGY_LABELS[st.strategyId] ?? st.strategyId}</TableCell>
                    <TableCell>{REGIME_LABELS[st.regime] ?? st.regime}</TableCell>
                    <TableCell>{st.sampleSize.toLocaleString("fa-IR")}</TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {fmtNum(st.winRate * 100, 1)}%
                    </TableCell>
                    <TableCell
                      dir="ltr"
                      className={`text-right font-mono font-semibold ${
                        st.expectancyR >= 0.15
                          ? "text-emerald-700"
                          : st.expectancyR < 0
                            ? "text-red-600"
                            : "text-slate-800"
                      }`}
                    >
                      {st.expectancyR >= 0 ? "+" : ""}
                      {fmtNum(st.expectancyR, 3)}R
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {fmtNum(st.profitFactor, 2)}
                    </TableCell>
                    <TableCell>
                      {st.isEnabled ? (
                        <Badge variant="success">فعال</Badge>
                      ) : (
                        <Badge className="border-red-200 bg-red-100 text-red-800">
                          غیرفعال خودکار
                        </Badge>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      {/* Predictions & Trades Journal */}
      <Card>
        <CardHeader>
          <CardTitle>ژورنال پیش‌بینی‌ها و سیگنال‌ها (Predictions)</CardTitle>
        </CardHeader>
        <CardContent>
          {predictions.length === 0 ? (
            <p className="text-sm text-slate-500">
              هنوز سیگنالی ثبت نشده است. ربات را شروع کنید تا پیش‌بینی‌ها ثبت و خودکار ارزیابی شوند.
            </p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>نماد</TableHead>
                  <TableHead>تایم‌فریم</TableHead>
                  <TableHead>استراتژی</TableHead>
                  <TableHead>جهت</TableHead>
                  <TableHead>ورود</TableHead>
                  <TableHead>حد ضرر</TableHead>
                  <TableHead>حد سود</TableHead>
                  <TableHead>وضعیت</TableHead>
                  <TableHead>نتیجه (Actual R)</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {predictions.map((p) => (
                  <TableRow key={p.id}>
                    <TableCell dir="ltr" className="text-right font-mono font-medium">
                      {p.exchangePair || p.symbolId}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {p.timeframe}
                    </TableCell>
                    <TableCell>{STRATEGY_LABELS[p.strategyId] ?? p.strategyId}</TableCell>
                    <TableCell>
                      <Badge variant={p.direction === "LONG" ? "success" : "outline"}>
                        {p.direction}
                      </Badge>
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono">
                      {fmtPrice(p.entryPrice)}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono text-rose-700">
                      {fmtPrice(p.stopLoss)}
                    </TableCell>
                    <TableCell dir="ltr" className="text-right font-mono text-emerald-700">
                      {fmtPrice(p.takeProfit)}
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={
                          p.status === "WIN"
                            ? "success"
                            : p.status === "PENDING"
                              ? "info"
                              : "secondary"
                        }
                        className={
                          p.status === "LOSS"
                            ? "border-red-200 bg-red-100 text-red-800"
                            : undefined
                        }
                      >
                        {p.status}
                      </Badge>
                    </TableCell>
                    <TableCell
                      dir="ltr"
                      className={`text-right font-mono font-semibold ${
                        (p.actualR ?? 0) > 0
                          ? "text-emerald-700"
                          : (p.actualR ?? 0) < 0
                            ? "text-red-600"
                            : "text-slate-600"
                      }`}
                    >
                      {p.actualR !== undefined ? `${p.actualR >= 0 ? "+" : ""}${fmtNum(p.actualR, 2)}R` : "—"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
