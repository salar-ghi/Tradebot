"use client";

import { useEffect, useRef } from "react";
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

import type { Candle, PriceActionResponse } from "@/lib/api";
import { ZonesPrimitive, type ZoneRenderItem } from "@/components/zones-primitive";

type Props = {
  candles: Candle[];
  symbolLabel: string;
  priceAction?: PriceActionResponse | null;
  showPriceAction?: boolean;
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

export function CandleChart({ candles, symbolLabel, priceAction = null, showPriceAction = false }: Props) {
  const containerRef = useRef<HTMLDivElement>(null);
  const chartRef = useRef<IChartApi | null>(null);
  const candleSeriesRef = useRef<ISeriesApi<"Candlestick"> | null>(null);
  const volumeSeriesRef = useRef<ISeriesApi<"Histogram"> | null>(null);
  const markersPluginRef = useRef<ISeriesMarkersPluginApi<Time> | null>(null);
  const zonesPrimitiveRef = useRef<ZonesPrimitive | null>(null);
  const priceLinesRef = useRef<IPriceLine[]>([]);
  const sortedTimesRef = useRef<number[]>([]);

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
        vertLines: { color: "rgba(148, 163, 184, 0.12)" },
        horzLines: { color: "rgba(148, 163, 184, 0.12)" },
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

    chartRef.current = chart;
    candleSeriesRef.current = candleSeries;
    volumeSeriesRef.current = volumeSeries;
    markersPluginRef.current = markersPlugin;
    zonesPrimitiveRef.current = zonesPrimitive;

    return () => {
      for (const line of priceLinesRef.current) {
        candleSeries.removePriceLine(line);
      }
      priceLinesRef.current = [];
      candleSeries.detachPrimitive(zonesPrimitive);
      markersPlugin.detach();
      chart.remove();
      chartRef.current = null;
      candleSeriesRef.current = null;
      volumeSeriesRef.current = null;
      markersPluginRef.current = null;
      zonesPrimitiveRef.current = null;
    };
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

    const candleData: CandlestickData<Time>[] = [];
    const volumeData: HistogramData<Time>[] = [];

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
      volumeData.push({
        time,
        value: Number.isFinite(c.volume) ? c.volume : 0,
        color: c.close >= c.open ? VOLUME_UP_COLOR : VOLUME_DOWN_COLOR,
      });
    }

    candleSeriesRef.current.setData(candleData);
    volumeSeriesRef.current.setData(volumeData);
    chartRef.current.timeScale().fitContent();
  }, [candles]);

  useEffect(() => {
    const candleSeries = candleSeriesRef.current;
    const markersPlugin = markersPluginRef.current;
    const zonesPrimitive = zonesPrimitiveRef.current;
    if (!candleSeries || !markersPlugin || !zonesPrimitive) return;

    for (const line of priceLinesRef.current) {
      candleSeries.removePriceLine(line);
    }
    priceLinesRef.current = [];

    if (!showPriceAction || !priceAction || !sortedTimesRef.current.length) {
      markersPlugin.setMarkers([]);
      zonesPrimitive.setZones([]);
      return;
    }

    const times = sortedTimesRef.current;
    const minTs = times[0];
    const maxTs = times[times.length - 1];

    const markers: SeriesMarker<Time>[] = [];

    for (const s of priceAction.swings ?? []) {
      const rawTs = toUnixSec(s.time);
      if (!Number.isFinite(rawTs) || rawTs < minTs || rawTs > maxTs) continue;
      const snapped = snapToCandleTime(rawTs, times);
      if (snapped === null) continue;
      markers.push({
        time: snapped as Time,
        position: s.type === "high" ? "aboveBar" : "belowBar",
        shape: "circle",
        color: s.type === "high" ? "#fbbf24" : "#38bdf8",
        text: s.label,
        size: 0.7,
      });
    }

    for (const ev of priceAction.structureEvents ?? []) {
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
        size: 1.1,
      });
    }

    markers.sort((a, b) => (a.time as number) - (b.time as number));
    markersPlugin.setMarkers(markers);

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

    for (const sr of priceAction.srZones ?? []) {
      const isSup = sr.kind === "support";
      addLine(
        sr.price,
        isSup ? "#22c55e" : "#f43f5e",
        `${isSup ? "SUP" : "RES"} (${sr.touches})`,
        LineStyle.Dashed
      );
    }

    for (const liq of (priceAction.liquidityLevels ?? []).slice(0, 4)) {
      addLine(
        liq.price,
        liq.type === "EQH" ? "#fbbf24" : "#38bdf8",
        liq.swept ? `${liq.type}*` : liq.type,
        LineStyle.Dotted
      );
    }

    const sess = priceAction.sessionLevels;
    if (sess) {
      addLine(sess.pdh, "#a855f7", "PDH", LineStyle.LargeDashed);
      addLine(sess.pdl, "#a855f7", "PDL", LineStyle.LargeDashed);
      if (sess.london) {
        addLine(sess.london.high, "rgba(96, 165, 250, 0.85)", "LON H", LineStyle.SparseDotted, false);
        addLine(sess.london.low, "rgba(96, 165, 250, 0.85)", "LON L", LineStyle.SparseDotted, false);
      }
      if (sess.newYork) {
        addLine(sess.newYork.high, "rgba(244, 114, 182, 0.85)", "NY H", LineStyle.SparseDotted, false);
        addLine(sess.newYork.low, "rgba(244, 114, 182, 0.85)", "NY L", LineStyle.SparseDotted, false);
      }
    }
    priceLinesRef.current = nextLines;

    const zoneBoxes: ZoneRenderItem[] = [];
    const openFVGs = (priceAction.fvgs ?? []).filter((f) => !f.mitigated).slice(-10);
    for (const f of openFVGs) {
      const rawTs = toUnixSec(f.startTime);
      const snapped = snapToCandleTime(rawTs, times);
      if (snapped === null) continue;
      const isBull = f.direction === "bullish";
      zoneBoxes.push({
        startTime: snapped,
        top: f.top,
        bottom: f.bottom,
        fillColor: isBull ? "rgba(16, 185, 129, 0.14)" : "rgba(239, 68, 68, 0.14)",
        borderColor: isBull ? "rgba(16, 185, 129, 0.45)" : "rgba(239, 68, 68, 0.45)",
        textColor: isBull ? "rgba(110, 231, 183, 0.9)" : "rgba(252, 165, 165, 0.9)",
        label: isBull ? "FVG+" : "FVG-",
      });
    }

    const openOBs = (priceAction.orderBlocks ?? []).filter((ob) => !ob.mitigated).slice(-6);
    for (const ob of openOBs) {
      const rawTs = toUnixSec(ob.startTime);
      const snapped = snapToCandleTime(rawTs, times);
      if (snapped === null) continue;
      const isBull = ob.direction === "bullish";
      zoneBoxes.push({
        startTime: snapped,
        top: ob.top,
        bottom: ob.bottom,
        fillColor: isBull ? "rgba(56, 189, 248, 0.14)" : "rgba(249, 115, 22, 0.14)",
        borderColor: isBull ? "rgba(56, 189, 248, 0.48)" : "rgba(249, 115, 22, 0.48)",
        textColor: isBull ? "rgba(125, 211, 252, 0.9)" : "rgba(253, 186, 116, 0.9)",
        label: isBull ? "OB+" : "OB-",
      });
    }

    zonesPrimitive.setZones(zoneBoxes);
  }, [candles, priceAction, showPriceAction]);

  return (
    <div
      dir="ltr"
      className="relative h-full min-h-[480px] w-full overflow-hidden rounded-xl border border-slate-800 bg-slate-950"
    >
      <div className="pointer-events-none absolute left-4 top-3 z-10 text-xs font-medium tracking-wide text-slate-400">
        {symbolLabel}
      </div>
      <div ref={containerRef} className="h-full w-full" />
    </div>
  );
}
