"use client";

import { useCallback, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { HelpCircle } from "lucide-react";

import { cn } from "@/lib/utils";

export const CONCEPT_GLOSSARY = {
  "Sharpe Ratio": {
    title: "نسبت شارپ (Sharpe Ratio)",
    description:
      "نشان می‌دهد استراتژی به ازای هر واحد ریسک و نوسان، چقدر بازده اضافی ساخته است؛ مقادیر بالای ۱.۵ نشانه بازدهی پایدار با نوسان کنترل‌شده هستند.",
  },
  "Profit Factor": {
    title: "ضریب سودآوری (Profit Factor)",
    description:
      "حاصل تقسیم مجموع سود معاملات برنده بر مجموع ضرر معاملات بازنده است؛ مقدار بالای ۱.۳ یعنی سیستم به‌طور معناداری بیش از زیان‌هایش سود می‌سازد.",
  },
  Expectancy: {
    title: "امید ریاضی (Expectancy)",
    description:
      "میانگین سود یا زیان مورد انتظار در هر معامله بر حسب واحد ریسک (R) پس از کسر هزینه‌هاست؛ مقدار ≥ 0.15R برای فعال‌ماندن استراتژی الزامی است.",
  },
  "Monte Carlo p95": {
    title: "آزمون مونت‌کارلو (صدک ۹۵٪ افت سرمایه)",
    description:
      "ترتیب معاملات ۱٬۰۰۰ بار به‌صورت تصادفی بُر زده می‌شود تا بدترین افت سرمایه محتمل در ۹۵٪ سناریوها سنجیده شود؛ حداکثر سقف مجاز ۱۵٪ است.",
  },
  "Volume Z-Score": {
    title: "امتیاز استاندارد حجم (Volume Z-Score)",
    description:
      "فاصله حجم کندل فعلی از میانگین ۲۰ کندل قبل را بر حسب انحراف معیار می‌سنجد؛ مقادیر بالای ۱.۰ شکست با حجم واقعی و غیرعادی را تایید می‌کنند.",
  },
  "Funding Rate": {
    title: "نرخ تامین مالی فیوچرز (Funding Rate)",
    description:
      "کارمزد دوره‌ای بین خریداران و فروشندگان بازار فیوچرز بایننس است؛ مقادیر بسیار مثبت نشان‌دهنده ازدحام لانگ‌ها و ریسک لیکوئید شدن خریداران است.",
  },
  "Market Regime": {
    title: "رژیم بازار (Market Regime)",
    description:
      "وضعیت ساختاری فعلی قیمت را بر اساس ADX، شیب EMA و صدک ATR در دسته‌های روند صعودی/نزولی، رنج یا نوسان شدید طبقه‌بندی می‌کند.",
  },
  "Open Interest": {
    title: "قراردادهای باز (Open Interest)",
    description:
      "مجموع حجم قراردادهای فیوچرز باز و تسویه‌نشده است که همراه با جهت قیمت و فاندینگ، ورود یا خروج نقدینگی اهرمی را نشان می‌دهد.",
  },
  "Order Book Imbalance": {
    title: "عدم تعادل دفتر سفارش (Order Book Imbalance)",
    description:
      "نسبت حجم سفارشات خرید (Bid) به فروش (Ask) در ۲۰ سطح اول دفتر سفارش اسپات بایننس است و فشار تقاضا یا عرضه لحظه‌ای را نمایش می‌دهد.",
  },
  "Walk-Forward OOS": {
    title: "اعتبارسنجی Walk-Forward خارج از نمونه (OOS)",
    description:
      "داده به فولدهای غلتان ۷۰٪ آموزش و ۳۰٪ آزمون دیده‌نشده تقسیم می‌شود تا عملکرد واقعی استراتژی روی آینده بدون تقلب و بیش‌برازش سنجیده شود.",
  },
} as const;

export type GlossaryTerm = keyof typeof CONCEPT_GLOSSARY;

type InfoTooltipProps = {
  term?: GlossaryTerm;
  title?: string;
  description?: string;
  label?: string;
  className?: string;
  align?: "center" | "start" | "end";
};

type PortalCoords = {
  top: number;
  left: number;
  placeBelow: boolean;
};

const POPOVER_WIDTH = 288;
const VIEWPORT_PADDING = 12;

export function InfoTooltip({
  term,
  title,
  description,
  label,
  className,
  align = "center",
}: InfoTooltipProps) {
  const [mounted, setMounted] = useState(false);
  const [hoverOpen, setHoverOpen] = useState(false);
  const [pinnedOpen, setPinnedOpen] = useState(false);
  const [coords, setCoords] = useState<PortalCoords>({
    top: 0,
    left: 0,
    placeBelow: false,
  });

  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const popoverRef = useRef<HTMLDivElement | null>(null);
  const leaveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const tooltipId = useId();

  const open = hoverOpen || pinnedOpen;

  const entry = term ? CONCEPT_GLOSSARY[term] : undefined;
  const resolvedTitle = title ?? entry?.title ?? term ?? "راهنما";
  const resolvedDesc = description ?? entry?.description ?? "";

  useEffect(() => {
    setMounted(true);
    return () => {
      if (leaveTimerRef.current) {
        clearTimeout(leaveTimerRef.current);
      }
    };
  }, []);

  const updateCoords = useCallback(() => {
    const el = triggerRef.current;
    if (!el || typeof window === "undefined") return;
    const rect = el.getBoundingClientRect();
    const placeBelow = rect.top < 150;

    let rawLeft: number;
    if (align === "start") {
      // RTL start = right edge of trigger
      rawLeft = rect.right - POPOVER_WIDTH;
    } else if (align === "end") {
      // RTL end = left edge of trigger
      rawLeft = rect.left;
    } else {
      rawLeft = rect.left + rect.width / 2 - POPOVER_WIDTH / 2;
    }

    const maxLeft = Math.max(VIEWPORT_PADDING, window.innerWidth - POPOVER_WIDTH - VIEWPORT_PADDING);
    const left = Math.min(Math.max(VIEWPORT_PADDING, rawLeft), maxLeft);
    const top = placeBelow ? rect.bottom + 8 : rect.top - 8;

    setCoords({ top, left, placeBelow });
  }, [align]);

  useEffect(() => {
    if (!open) return;
    updateCoords();

    const onReposition = () => updateCoords();
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      const inTrigger = triggerRef.current?.contains(target);
      const inPopover = popoverRef.current?.contains(target);
      if (!inTrigger && !inPopover) {
        setPinnedOpen(false);
        setHoverOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setPinnedOpen(false);
        setHoverOpen(false);
      }
    };

    window.addEventListener("scroll", onReposition, true);
    window.addEventListener("resize", onReposition);
    window.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("scroll", onReposition, true);
      window.removeEventListener("resize", onReposition);
      window.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [open, updateCoords]);

  const cancelLeaveClose = () => {
    if (leaveTimerRef.current) {
      clearTimeout(leaveTimerRef.current);
      leaveTimerRef.current = null;
    }
  };

  const scheduleHoverClose = () => {
    cancelLeaveClose();
    leaveTimerRef.current = setTimeout(() => {
      setHoverOpen(false);
    }, 90);
  };

  if (!resolvedDesc) {
    return label ? <span className={className}>{label}</span> : null;
  }

  return (
    <span className={cn("inline-flex items-center gap-1 align-middle", className)}>
      <button
        ref={triggerRef}
        type="button"
        aria-expanded={open}
        aria-describedby={open ? tooltipId : undefined}
        onMouseEnter={() => {
          cancelLeaveClose();
          updateCoords();
          setHoverOpen(true);
        }}
        onMouseLeave={scheduleHoverClose}
        onFocus={() => {
          cancelLeaveClose();
          updateCoords();
          setHoverOpen(true);
        }}
        onBlur={() => {
          if (!pinnedOpen) setHoverOpen(false);
        }}
        onClick={(e) => {
          e.stopPropagation();
          cancelLeaveClose();
          updateCoords();
          setPinnedOpen((prev) => !prev);
        }}
        className={cn(
          "inline-flex items-center gap-1 rounded text-inherit transition-colors focus:outline-none focus:ring-1 focus:ring-emerald-600/50",
          label
            ? "cursor-help border-b border-dotted border-slate-400 pb-0.5 hover:border-slate-700"
            : "cursor-help text-slate-400 hover:text-slate-700"
        )}
      >
        {label && <span>{label}</span>}
        <HelpCircle className="h-3.5 w-3.5 shrink-0 text-slate-400 hover:text-emerald-700" />
      </button>

      {mounted &&
        open &&
        createPortal(
          <div
            ref={popoverRef}
            id={tooltipId}
            role="tooltip"
            dir="rtl"
            onMouseEnter={cancelLeaveClose}
            onMouseLeave={scheduleHoverClose}
            style={{
              position: "fixed",
              top: coords.top,
              left: coords.left,
              width: POPOVER_WIDTH,
              transform: coords.placeBelow ? "translateY(0)" : "translateY(-100%)",
            }}
            className="z-[9999] rounded-xl border border-slate-700 bg-slate-900 p-3 text-right text-xs text-slate-100 shadow-2xl"
          >
            <span className="block font-semibold text-emerald-300">{resolvedTitle}</span>
            <span className="mt-1 block leading-relaxed text-slate-200">{resolvedDesc}</span>
          </div>,
          document.body
        )}
    </span>
  );
}
