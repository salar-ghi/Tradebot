"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Database, Download, Loader2, RefreshCw, Search } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { CandleChart } from "@/components/candle-chart";
import {
  fetchCachedSymbols,
  fetchHistory,
  fetchTimeframes,
  searchSymbols,
  type HistoryResponse,
  type SearchResult,
  type SymbolSummary,
} from "@/lib/api";

const FALLBACK_TIMEFRAMES = ["1m", "5m", "15m", "30m", "1h", "4h", "1d", "1w"];

export function MarketTerminal() {
  const [query, setQuery] = useState("solana");
  const [timeframe, setTimeframe] = useState("1d");
  const [timeframes, setTimeframes] = useState<string[]>(FALLBACK_TIMEFRAMES);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [history, setHistory] = useState<HistoryResponse | null>(null);
  const [suggestions, setSuggestions] = useState<SearchResult[]>([]);
  const [cached, setCached] = useState<SymbolSummary[]>([]);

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
    const handle = setTimeout(async () => {
      if (!query.trim()) {
        setSuggestions([]);
        return;
      }
      try {
        const res = await searchSymbols(query.trim());
        setSuggestions(res.results.slice(0, 8));
      } catch {
        setSuggestions([]);
      }
    }, 250);
    return () => clearTimeout(handle);
  }, [query]);

  const loadHistory = useCallback(
    async (symbol: string, tf: string, force = false) => {
      setLoading(true);
      setError(null);
      try {
        const data = await fetchHistory(symbol, tf, force);
        setHistory(data);
        setQuery(data.symbol.displayName);
        setTimeframe(data.timeframe);
        await loadMeta();
      } catch (err) {
        setError(err instanceof Error ? err.message : "Failed to load history");
      } finally {
        setLoading(false);
      }
    },
    [loadMeta]
  );

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!query.trim()) return;
    void loadHistory(query.trim(), timeframe, false);
  };

  const lastPrice = useMemo(() => {
    if (!history?.candles?.length) return null;
    return history.candles[history.candles.length - 1]?.close ?? null;
  }, [history]);

  return (
    <div className="mx-auto flex min-h-screen w-full max-w-7xl flex-col gap-6 px-4 py-8 sm:px-6 lg:px-8">
      <header className="flex flex-col gap-2">
        <p className="text-sm font-medium uppercase tracking-[0.2em] text-emerald-700">Tradebot</p>
        <h1 className="font-display text-3xl font-semibold tracking-tight text-slate-900 sm:text-4xl">
          Market history terminal
        </h1>
        <p className="max-w-2xl text-sm text-slate-600 sm:text-base">
          Request any crypto or FX-linked pair once. We download full candle history into SQL Server,
          then serve later requests from cache across every timeframe.
        </p>
      </header>

      <section className="rounded-2xl border border-slate-200 bg-white/80 p-4 shadow-sm backdrop-blur sm:p-5">
        <form onSubmit={onSubmit} className="flex flex-col gap-3 lg:flex-row lg:items-end">
          <div className="relative flex-1">
            <label className="mb-1.5 block text-xs font-medium uppercase tracking-wide text-slate-500">
              Symbol
            </label>
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
              <Input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="solana, bitcoin, ETHUSDT..."
                className="pl-9"
                autoComplete="off"
              />
            </div>
            {suggestions.length > 0 && (
              <div className="absolute z-20 mt-1 w-full overflow-hidden rounded-lg border border-slate-200 bg-white shadow-lg">
                {suggestions.map((s) => (
                  <button
                    key={`${s.exchangePair}-${s.queryName}`}
                    type="button"
                    className="flex w-full items-center justify-between px-3 py-2 text-left text-sm hover:bg-slate-50"
                    onClick={() => {
                      setQuery(s.displayName);
                      setSuggestions([]);
                      void loadHistory(s.queryName || s.exchangePair, timeframe, false);
                    }}
                  >
                    <span className="font-medium text-slate-800">{s.displayName}</span>
                    <span className="text-xs text-slate-500">{s.exchangePair}</span>
                  </button>
                ))}
              </div>
            )}
          </div>

          <div className="w-full lg:w-auto">
            <label className="mb-1.5 block text-xs font-medium uppercase tracking-wide text-slate-500">
              Timeframe
            </label>
            <div className="flex flex-wrap gap-1.5">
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

          <div className="flex gap-2">
            <Button type="submit" disabled={loading} className="min-w-28">
              {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : "Load"}
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={loading || !history}
              onClick={() =>
                history &&
                void loadHistory(history.symbol.queryName || history.symbol.exchangePair, timeframe, true)
              }
              title="Force re-download"
            >
              <RefreshCw className="h-4 w-4" />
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
                  <span className="ml-2 text-sm font-normal text-slate-500">
                    {history.symbol.exchangePair}
                  </span>
                </h2>
                <Badge variant={history.source === "cache" ? "success" : "info"}>
                  {history.source === "cache" ? (
                    <span className="inline-flex items-center gap-1">
                      <Database className="h-3 w-3" /> From SQL cache
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1">
                      <Download className="h-3 w-3" /> Downloaded & saved
                    </span>
                  )}
                </Badge>
                <Badge variant="outline">{history.timeframe}</Badge>
                <Badge variant="secondary">{history.candleCount.toLocaleString()} candles</Badge>
                {lastPrice != null && (
                  <Badge variant="outline">Last {lastPrice.toLocaleString(undefined, { maximumFractionDigits: 8 })}</Badge>
                )}
              </div>
              <CandleChart
                candles={history.candles}
                symbolLabel={`${history.symbol.exchangePair} · ${history.timeframe}`}
              />
            </>
          ) : (
            <div className="flex min-h-[520px] flex-col items-center justify-center rounded-xl border border-dashed border-slate-300 bg-white/60 px-6 text-center">
              <p className="text-lg font-medium text-slate-800">No chart loaded yet</p>
              <p className="mt-1 max-w-md text-sm text-slate-500">
                Try <span className="font-medium text-slate-700">solana</span> or{" "}
                <span className="font-medium text-slate-700">bitcoin</span>. First request downloads
                history into SQL Server; the next one opens instantly from cache.
              </p>
              <Button
                className="mt-4"
                disabled={loading}
                onClick={() => void loadHistory("solana", timeframe, false)}
              >
                {loading ? <Loader2 className="h-4 w-4 animate-spin" /> : "Load Solana"}
              </Button>
            </div>
          )}
        </div>

        <aside className="rounded-xl border border-slate-200 bg-white/80 p-4">
          <h3 className="text-sm font-semibold uppercase tracking-wide text-slate-500">
            Cached in SQL Server
          </h3>
          <div className="mt-3 space-y-2">
            {cached.length === 0 && (
              <p className="text-sm text-slate-500">Nothing cached yet. Load a symbol to seed the database.</p>
            )}
            {cached.map((item) => (
              <button
                key={item.symbol.id}
                type="button"
                className="w-full rounded-lg border border-slate-100 bg-slate-50 px-3 py-2 text-left transition hover:border-emerald-200 hover:bg-emerald-50/60"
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
                  <span className="text-[11px] uppercase text-slate-400">{item.symbol.assetClass}</span>
                </div>
                <p className="mt-1 text-xs text-slate-500">{item.symbol.exchangePair}</p>
                <p className="mt-1 text-[11px] text-emerald-700">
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
