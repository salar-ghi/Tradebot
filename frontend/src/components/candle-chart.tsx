"use client";

import { useEffect, useRef, useState } from "react";
import { GripHorizontal } from "lucide-react";
import {
  CandlestickSeries,
  ColorType,
  CrosshairMode,
  HistogramSeries,
  LineStyle,
  createChart,
  createSeriesMarkers,
  type CandlestickData,
  type HistogramData,
  type IChartApi,
  type IPriceLine,
  type ISeriesApi,
  type ISeriesMarkersPluginApi,
  type SeriesMarker,
  type Time,
} from "lightweight-charts";

import {
  normalizeConfidencePct,
  streamURL,
  type Candle,
  type LiveCandleEvent,
  type PredictionItem,
  type PriceActionResponse,
  type SRZone,
} from "@/lib/api";
import { ZonesPrimitive, type ZoneRenderItem } from "@/components/zones-primitive";

export type PriceActionLayers = {
  structure: boolean;
  zones: boolean;
  sr: boolean;
  liquidity: boolean;
};

export const DEFAULT_PA_LAYERS: PriceActionLayers = {
  structure: true,
  zones: true,
  sr: false,
  liquidity: false,
};

type Props = {
  candles: Candle[];
  symbolLabel: string;
  symbol?: string;
  timeframe?: string;
  priceAction?: PriceActionResponse | null;
  showPriceAction?: boolean;
  layers?: PriceActionLayers;
  activePrediction?: PredictionItem | null;
  showPrediction?: boolean;
  isFullscreen?: boolean;
  height?: number;
  onHeightChange?: (height: number) => void;
  onResetHeight?: () => void;
  onLiveTick?: (tick: LiveCandleEvent) => void;
  onPredictionEvent?: (ev: { event: string; prediction: PredictionItem }) => void;
  onStreamStatusChange?: (connected: boolean) => void;
};

const UP_COLOR = "#10b981";
const DOWN_COLOR = "#ef4444";
const VOLUME_UP_COLOR = "rgba(16, 185, 129, 0.5)";
const VOLUME_DOWN_COLOR = "rgba(239, 68, 68, 0.5)";

function toUnixSec(iso: string): number {
  return Math.floor(new Date(iso).getTime() / 1000);
}

function snapToCandleTime(ts: number, sortedTimes: number[]): number | null {
  if (!sortedTimes.length) return null;
  if (ts <= sortedTimes[0]) return sortedTimes[0];
  if (ts >= sortedTimes[sortedTimes.length - 1]) return sortedTimes[sortedTimes.length - 1];
  let lo = 0;
  let hi = sortedTimes.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (sortedTimes[mid] === ts) return ts;
    if (sortedTimes[mid] < ts) lo = mid + 1;
    else hi = mid - 1;
  }
  return sortedTimes[Math.max(0, hi)];
}

function pickNearestTwoSR(zones: SRZone[], refPrice: number | null): SRZone[] {
  if (!zones.length) return [];
  if (refPrice === null || !Number.isFinite(refPrice) || refPrice <= 0) {
    return zones.slice(0, 2);
  }
  const byDistance = [...zones].sort(
    (a, b) => Math.abs(a.price - refPrice) - Math.abs(b.price - refPrice)
  );
  const nearestSupport = byDistance.find((z) => z.kind === "support" || z.price <= refPrice);
  const nearestResistance = byDistance.find((z) => z.kind === "resistance" || z.price > refPrice);

  const picked: SRZone[] = [];
  if (nearestSupport) picked.push(nearestSupport);
  if (nearestResistance && nearestResistance !== nearestSupport) picked.push(nearestResistance);
  for (const z of byDistance) {
    if (picked.length >= 2) break;
    if (!picked.includes(z)) picked.push(z);
  }
  return picked.slice(0, 2);
}

export function CandleChart({
  candles,
  symbolLabel,
  symbol,
  timeframe,
  priceAction = null,
  showPriceAction = false,
  layers = DEFAULT_PA_LAYERS,
  activePrediction = null,
  showPrediction = false,
  isFullscreen = false,
  height = 640,
  onHeightChange,
  onResetHeight,
  onLiveTick,
  onPredictionEvent,
  onStreamStatusChange,
}: Props) {
  const containerRef = useRef<HTMLDivElement>(null);
  const chartRef = useRef<IChartApi | null>(null);
  const candleSeriesRef = useRef<ISeriesApi<"Candlestick"> | null>(null);
  const volumeSeriesRef = useRef<ISeriesApi<"Histogram"> | null>(null);
  const markersPluginRef = useRef<ISeriesMarkersPluginApi<Time> | null>(null);
  const zonesPrimitiveRef = useRef<ZonesPrimitive | null>(null);
  const priceLinesRef = useRef<IPriceLine[]>([]);
  const predictionLinesRef = useRef<IPriceLine[]>([]);
  const sortedTimesRef = useRef<number[]>([]);
  const candleBoundsDataRef = useRef<Array<{ low: number; high: number }>>([]);
  const lastBarTimeRef = useRef<number | null>(null);
  const lastPriceRef = useRef<number | null>(null);
  const flashTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const onLiveTickRef = useRef(onLiveTick);
  onLiveTickRef.current = onLiveTick;
  const onPredictionEventRef = useRef(onPredictionEvent);
  onPredictionEventRef.current = onPredictionEvent;
  const onStreamStatusRef = useRef(onStreamStatusChange);
  onStreamStatusRef.current = onStreamStatusChange;
  const overlayStateRef = useRef({ priceAction, showPriceAction, layers });
  overlayStateRef.current = { priceAction, showPriceAction, layers };
  const lastPDKeyRef = useRef<string>("");

  const [liveConnected, setLiveConnected] = useState(false);
  const [livePrice, setLivePrice] = useState<number | null>(null);
  const [priceFlash, setPriceFlash] = useState<"up" | "down" | null>(null);
  const [resizing, setResizing] = useState(false);

  const computeVisiblePriceBounds = (): { min: number; max: number } | null => {
    const series = candleSeriesRef.current;
    const chart = chartRef.current;
    if (!series || !chart) return null;

    const psRange = series.priceScale().getVisibleRange();
    if (psRange && Number.isFinite(psRange.from) && Number.isFinite(psRange.to) && psRange.to > psRange.from) {
      return { min: psRange.from, max: psRange.to };
    }

    const bars = candleBoundsDataRef.current;
    if (!bars.length) return null;
    const lr = chart.timeScale().getVisibleLogicalRange();
    const startIdx = lr ? Math.max(0, Math.floor(lr.from)) : 0;
    const endIdx = lr ? Math.min(bars.length - 1, Math.ceil(lr.to)) : bars.length - 1;
    if (endIdx < startIdx) return null;

    let minLow = Number.POSITIVE_INFINITY;
    let maxHigh = Number.NEGATIVE_INFINITY;
    for (let i = startIdx; i <= endIdx; i++) {
      if (bars[i].low < minLow) minLow = bars[i].low;
      if (bars[i].high > maxHigh) maxHigh = bars[i].high;
    }
    if (!Number.isFinite(minLow) || !Number.isFinite(maxHigh)) return null;
    const pad = Math.max((maxHigh - minLow) * 0.1, maxHigh * 0.002);
    return { min: minLow - pad, max: maxHigh + pad };
  };

  const renderPriceLines = (force = false) => {
    const candleSeries = candleSeriesRef.current;
    if (!candleSeries) return;

    const { priceAction: pa, showPriceAction: enabled, layers: activeLayers } = overlayStateRef.current;
    const anyLayerOn =
      activeLayers.structure || activeLayers.zones || activeLayers.sr || activeLayers.liquidity;

    if (!enabled || !pa || !anyLayerOn || !sortedTimesRef.current.length) {
      for (const line of priceLinesRef.current) {
        candleSeries.removePriceLine(line);
      }
      priceLinesRef.current = [];
      for (const line of predictionLinesRef.current) {
        candleSeries.removePriceLine(line);
      }
      predictionLinesRef.current = [];
      lastPDKeyRef.current = "off";
      return;
    }

    const bounds = computeVisiblePriceBounds();
    const inVisibleRange = (p: number | undefined): p is number =>
      p !== undefined &&
      Number.isFinite(p) &&
      bounds !== null &&
      p >= bounds.min &&
      p <= bounds.max;

    const pdhVisible = inVisibleRange(pa.sessionLevels?.pdh);
    const pdlVisible = inVisibleRange(pa.sessionLevels?.pdl);
    const pdKey = `${activeLayers.sr}:${activeLayers.liquidity}:${pdhVisible}:${pdlVisible}:${pa.sessionLevels?.pdh ?? ""}:${pa.sessionLevels?.pdl ?? ""}`;
    if (!force && pdKey === lastPDKeyRef.current) {
      return;
    }
    lastPDKeyRef.current = pdKey;

    for (const line of priceLinesRef.current) {
      candleSeries.removePriceLine(line);
    }
    priceLinesRef.current = [];

    const nextLines: IPriceLine[] = [];
    const addLine = (
      price: number | undefined,
      color: string,
      title: string,
      lineStyle: LineStyle,
      axisLabelVisible = true
    ) => {
      if (price === undefined || !Number.isFinite(price)) return;
      nextLines.push(
        candleSeries.createPriceLine({
          price,
          color,
          lineWidth: 1,
          lineStyle,
          axisLabelVisible,
          title,
        })
      );
    };

    if (activeLayers.sr) {
      const nearestSR = pickNearestTwoSR(pa.srZones ?? [], lastPriceRef.current);
      for (const sr of nearestSR) {
        const isSup = sr.kind === "support";
        addLine(sr.price, isSup ? "#22c55e" : "#f43f5e", isSup ? "SUP" : "RES", LineStyle.Dashed);
      }
    }

    if (activeLayers.liquidity) {
      for (const liq of (pa.liquidityLevels ?? []).slice(0, 3)) {
        addLine(
          liq.price,
          liq.type === "EQH" ? "#fbbf24" : "#38bdf8",
          liq.type,
          LineStyle.Dotted
        );
      }
    }

    const sess = pa.sessionLevels;
    if (sess) {
      if (pdhVisible) {
        addLine(sess.pdh, "rgba(168, 85, 247, 0.8)", "PDH", LineStyle.LargeDashed);
      }
      if (pdlVisible) {
        addLine(sess.pdl, "rgba(168, 85, 247, 0.8)", "PDL", LineStyle.LargeDashed);
      }
    }

    priceLinesRef.current = nextLines;
  };

  useEffect(() => {
    if (!containerRef.current) return;

    const chart = createChart(containerRef.current, {
      autoSize: true,
      layout: {
        background: { type: ColorType.Solid, color: "#0f172a" },
        textColor: "#94a3b8",
        fontFamily: "IBM Plex Sans, Segoe UI, sans-serif",
      },
      grid: {
        vertLines: { color: "rgba(148, 163, 184, 0.1)" },
        horzLines: { color: "rgba(148, 163, 184, 0.1)" },
      },
      crosshair: { mode: CrosshairMode.Normal },
      rightPriceScale: { borderColor: "rgba(148, 163, 184, 0.25)" },
      timeScale: {
        borderColor: "rgba(148, 163, 184, 0.25)",
        timeVisible: true,
        secondsVisible: false,
      },
    });

    const candleSeries = chart.addSeries(CandlestickSeries, {
      upColor: UP_COLOR,
      downColor: DOWN_COLOR,
      borderVisible: false,
      wickUpColor: UP_COLOR,
      wickDownColor: DOWN_COLOR,
    });

    candleSeries.priceScale().applyOptions({
      scaleMargins: {
        top: 0.08,
        bottom: 0.22,
      },
    });

    const volumeSeries = chart.addSeries(HistogramSeries, {
      priceFormat: { type: "volume" },
      priceScaleId: "",
      lastValueVisible: false,
      priceLineVisible: false,
    });

    volumeSeries.priceScale().applyOptions({
      scaleMargins: {
        top: 0.8,
        bottom: 0,
      },
    });

    const markersPlugin = createSeriesMarkers(candleSeries, []);
    const zonesPrimitive = new ZonesPrimitive();
    candleSeries.attachPrimitive(zonesPrimitive);

    let rafId: number | null = null;
    const onVisibleRangeChange = () => {
      if (rafId !== null) return;
      rafId = window.requestAnimationFrame(() => {
        rafId = null;
        renderPriceLines(false);
      });
    };
    chart.timeScale().subscribeVisibleLogicalRangeChange(onVisibleRangeChange);

    chartRef.current = chart;
    candleSeriesRef.current = candleSeries;
    volumeSeriesRef.current = volumeSeries;
    markersPluginRef.current = markersPlugin;
    zonesPrimitiveRef.current = zonesPrimitive;

    return () => {
      if (rafId !== null) {
        window.cancelAnimationFrame(rafId);
      }
      chart.timeScale().unsubscribeVisibleLogicalRangeChange(onVisibleRangeChange);
      for (const line of priceLinesRef.current) {
        candleSeries.removePriceLine(line);
      }
      priceLinesRef.current = [];
      for (const line of predictionLinesRef.current) {
        candleSeries.removePriceLine(line);
      }
      predictionLinesRef.current = [];
      candleSeries.detachPrimitive(zonesPrimitive);
      markersPlugin.detach();
      chart.remove();
      chartRef.current = null;
      candleSeriesRef.current = null;
      volumeSeriesRef.current = null;
      markersPluginRef.current = null;
      zonesPrimitiveRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!candleSeriesRef.current || !volumeSeriesRef.current || !chartRef.current) return;

    const byTime = new Map<number, Candle>();
    for (const c of candles) {
      const ts = toUnixSec(c.openTime);
      if (!Number.isFinite(ts)) continue;
      byTime.set(ts, c);
    }

    const sortedTimestamps = Array.from(byTime.keys()).sort((a, b) => a - b);
    sortedTimesRef.current = sortedTimestamps;
    lastBarTimeRef.current = sortedTimestamps.length
      ? sortedTimestamps[sortedTimestamps.length - 1]
      : null;

    const candleData: CandlestickData<Time>[] = [];
    const volumeData: HistogramData<Time>[] = [];
    const boundsData: Array<{ low: number; high: number }> = [];

    for (const ts of sortedTimestamps) {
      const c = byTime.get(ts)!;
      const time = ts as Time;
      candleData.push({
        time,
        open: c.open,
        high: c.high,
        low: c.low,
        close: c.close,
      });
      boundsData.push({ low: c.low, high: c.high });
      volumeData.push({
        time,
        value: Number.isFinite(c.volume) ? c.volume : 0,
        color: c.close >= c.open ? VOLUME_UP_COLOR : VOLUME_DOWN_COLOR,
      });
    }

    candleBoundsDataRef.current = boundsData;
    const initialClose = candleData.length ? candleData[candleData.length - 1].close : null;
    lastPriceRef.current = initialClose;
    setLivePrice(initialClose);

    candleSeriesRef.current.setData(candleData);
    volumeSeriesRef.current.setData(volumeData);
    chartRef.current.timeScale().fitContent();
  }, [candles]);

  useEffect(() => {
    if (!symbol || !timeframe) {
      setLiveConnected(false);
      onStreamStatusRef.current?.(false);
      return;
    }

    const es = new EventSource(streamURL(symbol, timeframe));

    es.onopen = () => {
      setLiveConnected(true);
      onStreamStatusRef.current?.(true);
    };

    es.onerror = () => {
      setLiveConnected(false);
      onStreamStatusRef.current?.(false);
    };

    es.onmessage = (event) => {
      setLiveConnected(true);
      onStreamStatusRef.current?.(true);

      let tick: LiveCandleEvent;
      try {
        tick = JSON.parse(event.data) as LiveCandleEvent;
      } catch {
        return;
      }

      const ts = toUnixSec(tick.openTime);
      if (!Number.isFinite(ts)) return;
      if (lastBarTimeRef.current !== null && ts < lastBarTimeRef.current) {
        return;
      }

      if (candleSeriesRef.current && volumeSeriesRef.current) {
        const time = ts as Time;
        candleSeriesRef.current.update({
          time,
          open: tick.open,
          high: tick.high,
          low: tick.low,
          close: tick.close,
        });
        volumeSeriesRef.current.update({
          time,
          value: Number.isFinite(tick.volume) ? tick.volume : 0,
          color: tick.close >= tick.open ? VOLUME_UP_COLOR : VOLUME_DOWN_COLOR,
        });
      }

      const prevLast = lastBarTimeRef.current;
      lastBarTimeRef.current = ts;
      const times = sortedTimesRef.current;
      if (!times.length || times[times.length - 1] < ts) {
        times.push(ts);
        candleBoundsDataRef.current.push({ low: tick.low, high: tick.high });
      } else if (prevLast === ts && candleBoundsDataRef.current.length) {
        candleBoundsDataRef.current[candleBoundsDataRef.current.length - 1] = {
          low: tick.low,
          high: tick.high,
        };
      }

      const prev = lastPriceRef.current;
      lastPriceRef.current = tick.close;
      setLivePrice(tick.close);
      if (prev !== null && tick.close !== prev) {
        setPriceFlash(tick.close > prev ? "up" : "down");
        if (flashTimerRef.current) {
          clearTimeout(flashTimerRef.current);
        }
        flashTimerRef.current = setTimeout(() => setPriceFlash(null), 550);
      }

      onLiveTickRef.current?.(tick);
    };

    const handlePredictionEvent = (event: MessageEvent) => {
      try {
        const parsed = JSON.parse(event.data) as { event: string; prediction: PredictionItem };
        onPredictionEventRef.current?.(parsed);
      } catch {
        // Ignore malformed SSE prediction payloads.
      }
    };
    es.addEventListener("prediction", handlePredictionEvent as EventListener);

    return () => {
      es.removeEventListener("prediction", handlePredictionEvent as EventListener);
      es.close();
      setLiveConnected(false);
      onStreamStatusRef.current?.(false);
      if (flashTimerRef.current) {
        clearTimeout(flashTimerRef.current);
        flashTimerRef.current = null;
      }
    };
  }, [symbol, timeframe]);

  useEffect(() => {
    const candleSeries = candleSeriesRef.current;
    const markersPlugin = markersPluginRef.current;
    const zonesPrimitive = zonesPrimitiveRef.current;
    if (!candleSeries || !markersPlugin || !zonesPrimitive) return;

    if (!showPriceAction || !priceAction || !sortedTimesRef.current.length) {
      markersPlugin.setMarkers([]);
      zonesPrimitive.setZones([]);
      renderPriceLines(true);
      return;
    }

    const times = sortedTimesRef.current;
    const minTs = times[0];
    const maxTs = times[times.length - 1];

    const markers: SeriesMarker<Time>[] = [];
    if (layers.structure) {
      for (const ev of (priceAction.structureEvents ?? []).slice(-6)) {
        const rawTs = toUnixSec(ev.time);
        if (!Number.isFinite(rawTs) || rawTs < minTs || rawTs > maxTs) continue;
        const snapped = snapToCandleTime(rawTs, times);
        if (snapped === null) continue;
        const isBull = ev.direction === "bullish";
        const isCHoCH = ev.type === "CHoCH";
        markers.push({
          time: snapped as Time,
          position: isBull ? "belowBar" : "aboveBar",
          shape: isBull ? "arrowUp" : "arrowDown",
          color: isCHoCH ? (isBull ? "#22d3ee" : "#f97316") : isBull ? "#10b981" : "#ef4444",
          text: ev.type,
          size: 0.9,
        });
      }
    }

    markers.sort((a, b) => (a.time as number) - (b.time as number));
    markersPlugin.setMarkers(markers);

    const zoneBoxes: ZoneRenderItem[] = [];
    if (layers.zones) {
      const openFVGs = (priceAction.fvgs ?? []).filter((f) => !f.mitigated).slice(0, 3);
      for (const f of openFVGs) {
        const rawTs = toUnixSec(f.startTime);
        const snapped = snapToCandleTime(rawTs, times);
        if (snapped === null) continue;
        const isBull = f.direction === "bullish";
        zoneBoxes.push({
          startTime: snapped,
          top: f.top,
          bottom: f.bottom,
          fillColor: isBull ? "rgba(16, 185, 129, 0.09)" : "rgba(239, 68, 68, 0.09)",
          borderColor: isBull ? "rgba(16, 185, 129, 0.34)" : "rgba(239, 68, 68, 0.34)",
          showLabel: false,
        });
      }

      const openOBs = (priceAction.orderBlocks ?? []).filter((ob) => !ob.mitigated).slice(0, 3);
      for (const ob of openOBs) {
        const rawTs = toUnixSec(ob.startTime);
        const snapped = snapToCandleTime(rawTs, times);
        if (snapped === null) continue;
        const isBull = ob.direction === "bullish";
        zoneBoxes.push({
          startTime: snapped,
          top: ob.top,
          bottom: ob.bottom,
          fillColor: isBull ? "rgba(56, 189, 248, 0.10)" : "rgba(249, 115, 22, 0.10)",
          borderColor: isBull ? "rgba(56, 189, 248, 0.36)" : "rgba(249, 115, 22, 0.36)",
          showLabel: false,
        });
      }
    }

    zonesPrimitive.setZones(zoneBoxes);
    renderPriceLines(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [candles, priceAction, showPriceAction, layers]);

  useEffect(() => {
    const candleSeries = candleSeriesRef.current;
    if (!candleSeries) return;

    for (const line of predictionLinesRef.current) {
      candleSeries.removePriceLine(line);
    }
    predictionLinesRef.current = [];

    if (!showPrediction || !activePrediction || !candles.length) {
      return;
    }

    const confPct = normalizeConfidencePct(activePrediction.confidence);
    const rrStr = activePrediction.expectedRR > 0 ? activePrediction.expectedRR.toFixed(1) : "0";
    const entryTitle = `ورود · اعتماد: ${confPct}% | R:R 1:${rrStr}`;

    const created: IPriceLine[] = [];
    if (Number.isFinite(activePrediction.entryPrice) && activePrediction.entryPrice > 0) {
      created.push(
        candleSeries.createPriceLine({
          price: activePrediction.entryPrice,
          color: "#38bdf8",
          lineWidth: 2,
          lineStyle: LineStyle.Solid,
          axisLabelVisible: true,
          title: entryTitle,
        })
      );
    }
    if (Number.isFinite(activePrediction.stopLoss) && activePrediction.stopLoss > 0) {
      created.push(
        candleSeries.createPriceLine({
          price: activePrediction.stopLoss,
          color: "#ef4444",
          lineWidth: 1,
          lineStyle: LineStyle.Dashed,
          axisLabelVisible: true,
          title: "حد ضرر (SL)",
        })
      );
    }
    if (Number.isFinite(activePrediction.takeProfit) && activePrediction.takeProfit > 0) {
      created.push(
        candleSeries.createPriceLine({
          price: activePrediction.takeProfit,
          color: "#10b981",
          lineWidth: 1,
          lineStyle: LineStyle.Dashed,
          axisLabelVisible: true,
          title: "حد سود (TP)",
        })
      );
    }
    predictionLinesRef.current = created;
  }, [candles, activePrediction, showPrediction]);

  useEffect(() => {
    if (!containerRef.current || !chartRef.current) return;
    const el = containerRef.current;
    const raf = window.requestAnimationFrame(() => {
      chartRef.current?.resize(el.clientWidth, el.clientHeight);
      renderPriceLines(false);
    });
    return () => window.cancelAnimationFrame(raf);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [height, isFullscreen]);

  const startResize = (e: React.PointerEvent<HTMLDivElement>) => {
    if (isFullscreen || !onHeightChange) return;
    e.preventDefault();
    const startY = e.clientY;
    const startHeight = height;
    setResizing(true);

    const onMove = (ev: PointerEvent) => {
      const next = Math.max(380, Math.min(1100, Math.round(startHeight + (ev.clientY - startY))));
      onHeightChange(next);
    };

    const onUp = () => {
      setResizing(false);
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
  };

  return (
    <div
      dir="ltr"
      className={`relative flex w-full flex-col overflow-hidden rounded-xl border border-slate-800 bg-slate-950 ${
        isFullscreen ? "h-full min-h-0 flex-1" : height >= 620 ? "min-h-[620px]" : "min-h-[380px]"
      } ${resizing ? "select-none" : ""}`}
      style={isFullscreen ? undefined : { height: `${Math.max(380, height)}px` }}
    >
      <div className="relative min-h-0 flex-1 w-full">
        <div className="pointer-events-none absolute left-4 top-3 z-10 flex items-center gap-2 text-xs font-medium tracking-wide text-slate-400">
          <span>{symbolLabel}</span>
          {livePrice !== null && (
            <span
              className={`rounded border px-2 py-0.5 font-mono text-[11px] transition-colors duration-300 ${
                priceFlash === "up"
                  ? "border-emerald-400/60 bg-emerald-500/25 text-emerald-200"
                  : priceFlash === "down"
                    ? "border-red-400/60 bg-red-500/25 text-red-200"
                    : "border-slate-700 bg-slate-900/80 text-slate-200"
              }`}
            >
              {livePrice.toLocaleString("en-US", { maximumFractionDigits: 8 })}
            </span>
          )}
        </div>

        {liveConnected && (
          <div
            dir="rtl"
            className="pointer-events-none absolute right-20 top-2.5 z-10 inline-flex items-center gap-1.5 rounded-full border border-emerald-500/40 bg-emerald-950/80 px-2.5 py-0.5 text-[11px] font-medium text-emerald-300 backdrop-blur"
          >
            <span className="relative flex h-2 w-2">
              <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-75" />
              <span className="relative inline-flex h-2 w-2 rounded-full bg-emerald-400" />
            </span>
            زنده (Live)
          </div>
        )}

        {showPrediction && activePrediction && (
          <div
            dir="rtl"
            className="pointer-events-none absolute left-4 top-10 z-10 inline-flex items-center gap-2 rounded-lg border border-sky-500/40 bg-slate-900/85 px-2.5 py-1 text-[11px] font-medium text-sky-200 backdrop-blur"
          >
            <span
              className={`rounded px-1.5 py-0.5 text-[10px] font-bold ${
                activePrediction.direction === "LONG"
                  ? "bg-emerald-500/20 text-emerald-300"
                  : "bg-rose-500/20 text-rose-300"
              }`}
            >
              {activePrediction.direction}
            </span>
            <span dir="ltr" className="font-mono">
              اعتماد: {normalizeConfidencePct(activePrediction.confidence)}% | R:R 1:
              {activePrediction.expectedRR.toFixed(1)}
            </span>
          </div>
        )}

        <div ref={containerRef} className="h-full w-full" />
      </div>

      {!isFullscreen && onHeightChange && (
        <div
          role="separator"
          aria-orientation="horizontal"
          aria-label="تغییر ارتفاع نمودار"
          onPointerDown={startResize}
          onDoubleClick={onResetHeight}
          title="برای تغییر ارتفاع نمودار بکشید (دابل‌کلیک برای بازنشانی)"
          className="group flex h-4 shrink-0 cursor-ns-resize items-center justify-center border-t border-slate-800/90 bg-slate-900/90 text-slate-500 transition hover:bg-slate-800 hover:text-slate-300"
        >
          <GripHorizontal className="h-3.5 w-3.5 opacity-75 group-hover:opacity-100" />
        </div>
      )}
    </div>
  );
}
