"use client";

import { useCallback, useState } from "react";
import { BookOpen, Bot, CandlestickChart, FlaskConical } from "lucide-react";

import { Button } from "@/components/ui/button";
import { BotDashboard } from "@/components/bot-dashboard";
import {
  ConceptsGuideModal,
  type GuideCategoryKey,
} from "@/components/concepts-guide";
import { MarketTerminal } from "@/components/market-terminal";
import { TokenStrategyLab } from "@/components/token-strategy-lab";

type Tab = "chart" | "lab" | "bot";

export function TradingWorkspace() {
  const [tab, setTab] = useState<Tab>("chart");
  const [selectedSymbol, setSelectedSymbol] = useState("SOLUSDT");
  const [selectedTimeframe, setSelectedTimeframe] = useState("1h");
  const [chartHasLoaded, setChartHasLoaded] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const [guideCategory, setGuideCategory] = useState<GuideCategoryKey>("all");

  const openGuide = useCallback((category: GuideCategoryKey = "all") => {
    setGuideCategory(category);
    setGuideOpen(true);
  }, []);

  return (
    <div className="mx-auto flex min-h-screen w-full max-w-7xl flex-col gap-6 px-4 py-8 sm:px-6 lg:px-8">
      <header className="flex flex-col justify-between gap-4 border-b border-slate-200/80 pb-4 sm:flex-row sm:items-end">
        <div className="flex flex-col gap-1.5">
          <p className="text-sm font-semibold text-emerald-700">تریدبات</p>
          <h1 className="font-display text-3xl font-semibold tracking-tight text-slate-900 sm:text-4xl">
            {tab === "chart"
              ? "ترمینال تاریخچه بازار"
              : tab === "lab"
                ? "آزمایشگاه استراتژی توکن"
                : "داشبورد ربات معامله‌گر"}
          </h1>
          <p className="max-w-2xl text-sm text-slate-600 sm:text-base">
            {tab === "chart"
              ? "دریافت یک‌باره تاریخچه کندل‌های رمزارز، طلا و فارکس در SQL Server و تحلیل پرایس اکشن."
              : tab === "lab"
                ? "ارزیابی جامع استراتژی‌ها در ۴ دسته، اجماع هوشمند متا-استراتژی و آزمون آماری Walk-Forward و مونت‌کارلو."
                : "مدیریت معامله آزمایشی خودکار (Paper)، کنترل ریسک، توقف اضطراری و ژورنال خودارزیابی استراتژی‌ها."}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <nav className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-white/80 p-1 shadow-sm">
            <Button
              type="button"
              size="sm"
              variant={tab === "chart" ? "default" : "ghost"}
              onClick={() => setTab("chart")}
              className="gap-1.5"
            >
              <CandlestickChart className="h-4 w-4" />
              ترمینال نمودار
            </Button>
            <Button
              type="button"
              size="sm"
              variant={tab === "lab" ? "default" : "ghost"}
              onClick={() => setTab("lab")}
              className="gap-1.5"
            >
              <FlaskConical className="h-4 w-4" />
              آزمایشگاه استراتژی توکن
            </Button>
            <Button
              type="button"
              size="sm"
              variant={tab === "bot" ? "default" : "ghost"}
              onClick={() => setTab("bot")}
              className="gap-1.5"
            >
              <Bot className="h-4 w-4" />
              ربات معامله‌گر
            </Button>
          </nav>

          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => openGuide("all")}
            className="gap-1.5 border-emerald-200 bg-emerald-50/70 text-emerald-900 hover:bg-emerald-100"
          >
            <BookOpen className="h-4 w-4 text-emerald-700" />
            راهنمای مفاهیم
          </Button>
        </div>
      </header>

      {tab === "chart" ? (
        <MarketTerminal
          embedded
          initialSymbol={selectedSymbol}
          initialTimeframe={selectedTimeframe}
          autoLoadOnMount={chartHasLoaded}
          onSymbolLoaded={(pair, tf) => {
            setSelectedSymbol(pair);
            setSelectedTimeframe(tf);
            setChartHasLoaded(true);
          }}
          onOpenConceptsGuide={openGuide}
        />
      ) : tab === "lab" ? (
        <TokenStrategyLab
          symbol={selectedSymbol}
          timeframe={selectedTimeframe}
          onSymbolChange={(nextSym) => {
            setSelectedSymbol(nextSym);
            setChartHasLoaded(true);
          }}
          onTimeframeChange={(nextTF) => {
            setSelectedTimeframe(nextTF);
            setChartHasLoaded(true);
          }}
          onOpenConceptsGuide={openGuide}
        />
      ) : (
        <BotDashboard />
      )}

      <ConceptsGuideModal
        open={guideOpen}
        onClose={() => setGuideOpen(false)}
        initialCategory={guideCategory}
      />
    </div>
  );
}
