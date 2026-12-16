"use client";

import { useEffect, useId, useRef, useState } from "react";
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

export function InfoTooltip({
  term,
  title,
  description,
  label,
  className,
  align = "center",
}: InfoTooltipProps) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLSpanElement | null>(null);
  const tooltipId = useId();

  const entry = term ? CONCEPT_GLOSSARY[term] : undefined;
  const resolvedTitle = title ?? entry?.title ?? term ?? "راهنما";
  const resolvedDesc = description ?? entry?.description ?? "";

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    window.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  if (!resolvedDesc) {
    return label ? <span className={className}>{label}</span> : null;
  }

  const posClass =
    align === "start"
      ? "right-0"
      : align === "end"
        ? "left-0"
        : "left-1/2 -translate-x-1/2";

  return (
    <span
      ref={rootRef}
      className={cn("relative inline-flex items-center gap-1 align-middle", className)}
      onMouseEnter={() => setOpen(true)}
      onMouseLeave={() => setOpen(false)}
    >
      <button
        type="button"
        aria-expanded={open}
        aria-describedby={open ? tooltipId : undefined}
        onClick={(e) => {
          e.stopPropagation();
          setOpen((prev) => !prev);
        }}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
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

      {open && (
        <span
          id={tooltipId}
          role="tooltip"
          dir="rtl"
          className={cn(
            "pointer-events-auto absolute bottom-full z-50 mb-2 w-72 rounded-xl border border-slate-700 bg-slate-900 p-3 text-right text-xs text-slate-100 shadow-xl",
            posClass
          )}
        >
          <span className="block font-semibold text-emerald-300">{resolvedTitle}</span>
          <span className="mt-1 block leading-relaxed text-slate-200">{resolvedDesc}</span>
        </span>
      )}
    </span>
  );
}
