"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  AlertTriangle,
  BookOpen,
  CheckCircle2,
  FlaskConical,
  HelpCircle,
  Layers,
  Search,
  ShieldCheck,
  Target,
  X,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

export type GuideCategoryKey =
  | "all"
  | "price_action"
  | "signals"
  | "validation"
  | "strategies";

type ConceptItem = {
  id: string;
  category: Exclude<GuideCategoryKey, "all">;
  title: string;
  tag: string;
  tagVariant?: "default" | "secondary" | "outline" | "success" | "info";
  keywords: string[];
  whatIs: string;
  howItHelps: string;
  whenItFails: string;
};

const CATEGORY_TABS: Array<{
  key: GuideCategoryKey;
  label: string;
  icon: typeof BookOpen;
}> = [
  { key: "all", label: "همه مفاهیم", icon: BookOpen },
  { key: "price_action", label: "ساختار پرایس اکشن", icon: Layers },
  { key: "signals", label: "منطق سیگنال‌ها", icon: Target },
  { key: "validation", label: "اعتبارسنجی آماری", icon: ShieldCheck },
  { key: "strategies", label: "دسته‌بندی استراتژی‌ها", icon: FlaskConical },
];

const GUIDE_CONCEPTS: ConceptItem[] = [
  // 1. Price Action Structure
  {
    id: "pa-bos",
    category: "price_action",
    title: "BOS (شکست ساختار / Break of Structure)",
    tag: "پرایس اکشن · BOS",
    tagVariant: "success",
    keywords: ["bos", "break of structure", "شکست ساختار", "روند", "trend"],
    whatIs:
      "عبور و بسته‌شدن قطعی قیمت بالاتر از آخرین سقف معتبر در روند صعودی (یا پایین‌تر از آخرین کف معتبر در روند نزولی) که ادامه روند غالب را تایید می‌کند.",
    howItHelps:
      "نشان می‌دهد مومنتوم خریداران یا فروشندگان همچنان قوی است و معامله‌گر می‌تواند به‌جای حدس‌زدن سقف و کف، در جهت روند تاییدشده و هنگام پولبک وارد معامله شود.",
    whenItFails:
      "اگر شکست فقط به‌صورت شدو (سایه کندل) باشد و کندل نتواند بیرون از سطح بسته شود (شکست فیک یا جاروی نقدینگی)، یا در تایم‌فریم بالاتر (HTF) دقیقاً به یک مقاومت/حمایت ماژور برخورد کند، سیگنال ادامه روند نامعتبر می‌شود.",
  },
  {
    id: "pa-choch",
    category: "price_action",
    title: "CHoCH (تغییر کاراکتر / Change of Character)",
    tag: "پرایس اکشن · CHoCH",
    tagVariant: "info",
    keywords: ["choch", "change of character", "تغییر کاراکتر", "چرخش روند", "reversal"],
    whatIs:
      "نخستین شکست سقف پایین‌تر در یک روند نزولی (یا شکست کف بالاتر در یک روند صعودی) که اولین هشدار تغییر جهت احتمالی ساختار بازار را صادر می‌کند.",
    howItHelps:
      "نسبت به اندیکاتورهای تاخیری بسیار سریع‌تر تغییر فاز بازار را هشدار می‌دهد و کمک می‌کند از معاملات خلاف جهت جدید خارج شده یا منتظر تشکیل اولین Order Block / FVG در جهت تازه بمانیم.",
    whenItFails:
      "در بازارهای رنج یا پرنوسان بدون جهت، شکست‌های کوچک داخلی مدام CHoCH کاذب تولید می‌کنند؛ همچنین CHoCH بدون تایید حجم، عدم هم‌سویی با استخر نقدینگی یا مخالفت شدید تایم‌فریم بالاتر اغلب به پولبک عمیق و تله معامله‌گران ختم می‌شود.",
  },
  {
    id: "pa-fvg",
    category: "price_action",
    title: "FVG (شکاف ارزش منصفانه / Fair Value Gap)",
    tag: "پرایس اکشن · FVG",
    tagVariant: "info",
    keywords: ["fvg", "fair value gap", "imbalance", "شکاف ارزش", "عدم تعادل"],
    whatIs:
      "ناحیه ۳ کندلی عدم تعادل قیمتی که در آن حرکت سریع بازار مانع از پوشش کامل سفارشات می‌شود (در حرکت صعودی فاصله بین High کندل اول و Low کندل سوم خالی می‌ماند).",
    howItHelps:
      "محدوده‌های پرشدنی (Unmitigated) مانند آهن‌ربا قیمت را برای بازگشت و تست مجدد جذب می‌کنند و نقاط ورود کم‌ریسک‌تری نسبت به تعقیب قیمت در سقف‌ها و کف‌ها می‌سازند.",
    whenItFails:
      "وقتی یک FVG قبلاً به‌طور کامل پر شده (Mitigated) یا قیمت با مومنتوم سنگین و کندل‌های فول‌بادی خلاف جهت از سراسر شکاف عبور کند، اعتبار حمایتی/مقاومتی آن از بین می‌رود.",
  },
  {
    id: "pa-ob",
    category: "price_action",
    title: "Order Block (اوردر بلاک / OB)",
    tag: "پرایس اکشن · OB",
    tagVariant: "default",
    keywords: ["order block", "ob", "اوردر بلاک", "نهاد", "نقدینگی"],
    whatIs:
      "آخرین کندل هم‌جهتِ مخالف (مثلاً آخرین کندل نزولی پیش از یک رالی پرقدرت صعودی و BOS) که ردپای انباشت یا توزیع سفارشات سنگین بازیگران بزرگ را نشان می‌دهد.",
    howItHelps:
      "نقطه مرجع دقیقی برای قرار دادن ورود پولبکی و محاسبه حد ضرر (پشت ناحیه OB) فراهم می‌کند تا نسبت ریسک به ریوارد (R:R >= 2.0) حفظ شود.",
    whenItFails:
      "اوردر بلاک‌هایی که قبل از یک BOS واقعی شکل نگرفته‌اند، قبلاً چند بار مصرف شده‌اند، یا در خلاف جهت روند تایم‌فریم بالاتر (HTF) قرار دارند به‌سرعت شکسته می‌شوند.",
  },
  {
    id: "pa-eqh-eql",
    category: "price_action",
    title: "EQH / EQL (استخر نقدینگی / Equal Highs & Lows)",
    tag: "نقدینگی · EQH/EQL",
    tagVariant: "secondary",
    keywords: ["eqh", "eql", "liquidity", "استخر نقدینگی", "سقف دوقلو", "کف دوقلو", "sweep"],
    whatIs:
      "خوشه‌ای از سقف‌ها یا کف‌های تقریباً هم‌تراز (در بازه تلورانس مبتنی بر ATR) که حد ضرر (Stop Loss) جمعی معامله‌گران خرد در پشت آن انباشته شده است.",
    howItHelps:
      "هم به‌عنوان هدف منطقی برداشت سود (Take Profit) عمل می‌کند و هم پس از یک شکار نقدینگی (Liquidity Sweep) و برگشت سریع قیمت به داخل محدوده، فرصت بازگشت باکیفیت ایجاد می‌کند.",
    whenItFails:
      "وقتی قیمت پس از عبور از EQH/EQL به‌جای بازگشت و بسته‌شدن داخل محدوده، بالای آن تثبیت کند و با حجم بالا ادامه دهد؛ در این حالت با شکست واقعی روبه‌رو هستیم نه تله نقدینگی.",
  },
  {
    id: "pa-pdh-pdl",
    category: "price_action",
    title: "PDH / PDL (سقف و کف روز قبل / Previous Day High & Low)",
    tag: "سطوح کلیدی · PDH/PDL",
    tagVariant: "outline",
    keywords: ["pdh", "pdl", "previous day", "سقف روز قبل", "کف روز قبل", "سشن"],
    whatIs:
      "بالاترین سقف و پایین‌ترین کف ثبت‌شده در کل روز معاملاتی گذشته که در تایم‌فریم‌های درون‌روزی (1m تا 4h) به‌عنوان سطوح نقدینگی مرجع نمایش داده می‌شوند.",
    howItHelps:
      "اکثر الگوریتم‌ها و معامله‌گران نهادی واکنش قیمت به PDH/PDL را برای تشخیص شکست روزانه یا بازگشت از انتهای دامنه روز قبل رصد می‌کنند.",
    whenItFails:
      "در روزهای بسیار کم‌حجم، تعطیلات بانکی یا هنگام انتشار اخبار ناگهانی کلان (NFP/CPI)، قیمت می‌تواند بدون احترام تکنیکال از PDH/PDL عبور کرده و برگشت‌های پی‌درپی بسازد.",
  },

  // 2. Signal Logic
  {
    id: "sig-decisions",
    category: "signals",
    title: "سیگنال‌های LONG (خرید)، SHORT (فروش) و NO_TRADE (عدم ورود)",
    tag: "منطق تصمیم · Signal",
    tagVariant: "default",
    keywords: ["long", "short", "no_trade", "خرید", "فروش", "عدم ورود", "سیگنال"],
    whatIs:
      "خروجی نهایی موتور تصمیم‌گیری و متا-استراتژی: LONG برای ورود خرید، SHORT برای ورود فروش، و NO_TRADE زمانی که برتری آماری یا اجماع وزن‌دار قاطع نباشد.",
    howItHelps:
      "از معاملات هیجانی جلوگیری می‌کند؛ سیستم فقط وقتی وارد بازار می‌شود که استراتژی‌های تاییدشده با هم‌راستایی وزنی بالا و مارجین اجماع کافی هم‌نظر باشند.",
    whenItFails:
      "وقتی دو جهت آراء تقریباً مساوی باشد، امتیاز اعتماد به حد نصاب نرسد، یا هیچ استراتژی مورداعتمادی در رژیم فعلی سیگنال ندهد، سیستم خودکار NO_TRADE می‌دهد و هر معامله‌ای خارج از آن ریسک منفی دارد.",
  },
  {
    id: "sig-regime",
    category: "signals",
    title: "رژیم بازار (Market Regime: روند، رنج، نوسان شدید)",
    tag: "منطق سیگنال · Regime",
    tagVariant: "info",
    keywords: ["regime", "رژیم بازار", "adx", "atr", "trending", "ranging", "high_volatility"],
    whatIs:
      "طبقه‌بندی ساختار لحظه‌ای بازار به TRENDING_UP (روند صعودی)، TRENDING_DOWN (روند نزولی)، RANGING (خنثی/رنج) و HIGH_VOLATILITY (نوسان شدید) بر اساس ADX، شیب EMA و صدک ATR.",
    howItHelps:
      "استراتژی‌های روندی فقط در روندها و استراتژی‌های بازگشت به میانگین فقط در بازار رنج مجوز وزن‌دهی و اجرا می‌گیرند (جلوگیری از ضرر زنجیره‌ای استراتژی نامناسب با فاز بازار).",
    whenItFails:
      "در نقاط دقیق گذار میان رنج و روند یا هنگام جهش ناگهانی اخبار، تشخیص رژیم ممکن است ۱ تا ۲ کندل تاخیر داشته باشد و باعث ورود استراتژی بازگشت به میانگین در ابتدای یک روند تازه شود.",
  },
  {
    id: "sig-htf",
    category: "signals",
    title: "هم‌گرایی تایم‌فریم بالا (HTF Confluence)",
    tag: "منطق سیگنال · HTF",
    tagVariant: "success",
    keywords: ["htf", "confluence", "mtf", "تایم فریم بالا", "هم گرایی", "۴ ساعته", "روزانه"],
    whatIs:
      "بررسی اجباری ساختار قیمت و شیب میانگین‌های تایم‌فریم بالاتر (مثلاً 4h برای سیگنال 15m، و 1d برای سیگنال 1h) پیش از تایید نهایی سیگنال.",
    howItHelps:
      "معامله در جهت جریان اصلی نقدینگی شانس رسیدن به تارگت 2R+ را به‌شدت بالا می‌برد و اجازه ورود خلاف روند تایم بالاتر را بدون دلیل ویژه (مانند جاروی نقدینگی ماژور) نمی‌دهد.",
    whenItFails:
      "زمانی که تایم‌فریم بالاتر در آستانه چرخش ساختاری یا درون یک محدوده فشرده خنثی باشد، سیگنال‌های هم‌سو با روند قدیمی HTF ممکن است در سقف/کف اصلی متوقف شوند.",
  },
  {
    id: "sig-sl-rr",
    category: "signals",
    title: "حد ضرر (SL) و نسبت ریسک به ریوارد (R:R >= 2.0)",
    tag: "مدیریت ریسک · SL / R:R",
    tagVariant: "outline",
    keywords: ["sl", "stop loss", "rr", "risk reward", "حد ضرر", "ریسک به ریوارد", "مدیریت ریسک"],
    whatIs:
      "حد ضرر قیمتی است که با رسیدن بازار به آن، سناریوی تحلیل باطل می‌شود؛ و R:R نسبت فاصله تارگت (TP) به فاصله حد ضرر (SL) است که در ربات حداقل ۲.۰ الزامی است.",
    howItHelps:
      "حتی با نرخ برد ۴۰٪ نیز با R:R >= 2.0 امید ریاضی مثبت می‌ماند؛ همچنین اندازه پوزیشن دقیقاً بر اساس ۰.۵٪ تا ۱٪ ریسک از سرمایه کل و فاصله واقعی تا SL محاسبه می‌شود.",
    whenItFails:
      "قرار دادن SL بسیار تنگ درون نویز ATR (که قبل از حرکت اصلی فعال می‌شود) یا کاهش R:R به زیر ۲.۰ باعث می‌شود کمیسیون، اسپرد و اسلیپیج برآیند حساب را منفی کنند.",
  },
  {
    id: "sig-confidence",
    category: "signals",
    title: "امتیاز اعتماد (Confidence 0–100) و اعتماد موقت (Provisional)",
    tag: "منطق سیگنال · Confidence",
    tagVariant: "info",
    keywords: ["confidence", "امتیاز اعتماد", "provisional", "موقت", "وزن"],
    whatIs:
      "نمره‌ای بین ۰ تا ۱۰۰ که از ترکیب هم‌راستایی HTF (+30)، تطابق رژیم (+25)، هم‌گرایی پرایس اکشن (+25) و حجم/فاندینگ (+20) ساخته می‌شود؛ حد نصاب معامله ۶۵٪ به بالاست.",
    howItHelps:
      "به متا-استراتژی امکان می‌دهد به سیگنال‌های چندلایه‌ای وزن بیشتری بدهد و سیگنال‌های ضعیف یا تک‌عاملی را فیلتر کند. استراتژی‌های تاییدشده در دیتابیس تازه نیز با وزن موقت ۰.۵x (Provisional) امکان آزمون می‌گیرند.",
    whenItFails:
      "اعتماد بالا به‌معنای قطعیت ۱۰۰٪ سود نیست؛ اگر شرایط کلان تغییر ناگهانی کند یا پس از ۱۰ معامله واقعی Expectancy استراتژی زیر 0.15R بیفتد، استراتژی به‌طور خودکار غیرفعال می‌شود.",
  },

  // 3. Statistical Validation
  {
    id: "val-sharpe",
    category: "validation",
    title: "نسبت شارپ (Sharpe Ratio > 1.5)",
    tag: "اعتبارسنجی · Sharpe",
    tagVariant: "success",
    keywords: ["sharpe", "sharpe ratio", "شارپ", "بازده تعدیل شده", "نوسان"],
    whatIs:
      "نسبت بازده سالانه‌شده استراتژی در پنجره‌های خارج از نمونه (OOS) به انحراف معیار نوسان بازدهی‌های آن.",
    howItHelps:
      "تشخیص می‌دهد آیا سود استراتژی پایدار و هموار است یا صرفاً حاصل چند شانس بزرگ با افت‌و‌خیزهای غیرقابل تحمل. آستانه تایید در موتور اعتبارسنجی بزرگ‌تر از ۱.۵ است.",
    whenItFails:
      "اگر تعداد معاملات نمونه بسیار کم باشد یا بازده کل از ۱ یا ۲ معامله استثنایی آمده باشد، شارپ بالا قابل اتکا نیست؛ همچنین استراتژی‌های پرنوسان با افت شدید سرمایه از فیلتر شارپ رد می‌شوند.",
  },
  {
    id: "val-pf",
    category: "validation",
    title: "ضریب سودآوری (Profit Factor > 1.3)",
    tag: "اعتبارسنجی · Profit Factor",
    tagVariant: "success",
    keywords: ["profit factor", "pf", "ضریب سودآوری", "سود ناخالص"],
    whatIs:
      "حاصل تقسیم مجموع دلار سودهای ناخالص معاملات برنده بر مجموع دلار زیان‌های معاملات بازنده در داده‌های آزمون OOS.",
    howItHelps:
      "نشان می‌دهد حاشیه ایمنی استراتژی در برابر تغییرات کارمزد و شرایط بازار چقدر است؛ برای عبور از گیت آماری باید اکیداً بالای ۱.۳ باشد.",
    whenItFails:
      "مقدار زیر ۱.۳ (به‌ویژه زیر ۱.۱) به این معناست که با کمی افزایش اسپرد یا اسلیپیج در بازار واقعی، استراتژی به منطقه زیان‌دهی سقوط می‌کند.",
  },
  {
    id: "val-expectancy",
    category: "validation",
    title: "امید ریاضی (Expectancy R >= 0.15R)",
    tag: "اعتبارسنجی · Expectancy",
    tagVariant: "info",
    keywords: ["expectancy", "expectancyr", "امید ریاضی", "برآیند", "0.15r"],
    whatIs:
      "میانگین سود یا زیان خالص هر معامله بر حسب واحد ریسک اولیه (R) پس از کسر کارمزد، اسپرد و اسلیپیج: (نرخ برد × میانگین برد به R) منهای (نرخ باخت × میانگین باخت به R).",
    howItHelps:
      "مهم‌ترین معیار برآیند بلندمدت است؛ متا-استراتژی پس از ثبت حداقل ۱۰ معامله واقعی/آزمایشی در هر رژیم، تنها استراتژی‌هایی با Expectancy >= 0.15R را فعال نگه می‌دارد.",
    whenItFails:
      "هر زمان Expectancy به زیر 0.15R سقوط کند (به‌علت تغییر رفتار بازار یا افت کارایی لبه معاملاتی)، استراتژی در آن رژیم خاص به‌طور خودکار غیرفعال (DISABLED) می‌شود.",
  },
  {
    id: "val-walkforward",
    category: "validation",
    title: "آزمون Walk-Forward خارج از نمونه (Walk-Forward OOS)",
    tag: "اعتبارسنجی · Walk-Forward",
    tagVariant: "info",
    keywords: ["walk-forward", "oos", "out of sample", "فولد", "بیش برازش", "overfit"],
    whatIs:
      "تقسیم سری زمانی تاریخچه به ۳ تا ۸ فولد متوالی شامل ۷۰٪ پنجره آموزش و ۳۰٪ پنجره آزمون کاملاً دیده‌نشده (OOS) بدون نگاه‌کردن به آینده، همراه با شبیه‌سازی کارمزد و اسلیپیج.",
    howItHelps:
      "از توهم بیش‌برازش (Curve Fitting) جلوگیری می‌کند؛ فقط استراتژی‌هایی مجوز می‌گیرند که در داده‌های آیندهِ شبیه‌سازی‌شده حداقل ۳۰ معامله OOS با معیارهای موفق ثبت کرده باشند.",
    whenItFails:
      "اگر تعداد کندل‌های تاریخچه کم باشد، استراتژی در پنجره‌های مختلف ناپایدار عمل کند، یا استراتژی نیازمند داده‌های لحظه‌ای غیر-OHLCV باشد (وضعیت LIVE_PAPER_REQUIRED)، بکتست کندلی به‌تنهایی معیار پذیرش نیست.",
  },
  {
    id: "val-montecarlo",
    category: "validation",
    title: "شبیه‌سازی مونت‌کارلو (Monte Carlo P95 Max Drawdown <= 15%)",
    tag: "اعتبارسنجی · Monte Carlo",
    tagVariant: "default",
    keywords: ["monte carlo", "p95", "drawdown", "مونت کارلو", "افت سرمایه", "دراودان"],
    whatIs:
      "بُر زدن تصادفی ترتیب معاملات OOS به تعداد ۱٬۰۰۰ بار برای استخراج توزیع ریسک و محاسبه حداکثر افت سرمایه در ۹۵٪ بدترین سناریوهای ترتیبی (P95 Drawdown).",
    howItHelps:
      "تضمین می‌کند حتی اگر چند ضرر متوالی در کنار هم قرار بگیرند، افت سرمایه حساب از سقف کنترلی ۱۵٪ عبور نکند و ریسک ورشکستگی مهار شود.",
    whenItFails:
      "اگر با تغییر ترتیب معاملات، صدک ۹۵ افت سرمایه از ۱۵٪ بیشتر شود، استراتژی حتی با وجود سودآوری کل از گیت آماری رد (Rejected) می‌شود.",
  },

  // 4. Strategy Categories (All 16 backend pluggable strategies)
  {
    id: "strat-ema-cross",
    category: "strategies",
    title: "تقاطع میانگین‌های متحرک — EMA Cross (20/50/200)",
    tag: "تکنیکال · ema_cross",
    tagVariant: "info",
    keywords: ["ema", "ema_cross", "میانگین متحرک", "تقاطع", "20/50/200", "تکنیکال"],
    whatIs:
      "رصد تقاطع صعودی یا نزولی EMA(20) و EMA(50) و موقعیت قیمت نسبت به روند بلندمدت EMA(200) برای تشخیص تغییر یا تداوم روند.",
    howItHelps:
      "ورودهای تمیز همراه با موج اصلی روند را در بازارهای جهت‌دار شناسایی می‌کند و از گرفتارشدن در اصلاح‌های موقت جلوگیری می‌نماید.",
    whenItFails:
      "در بازارهای رنج و نوسانی بی‌جهت، EMAهای سریع مدام همدیگر را قطع می‌کنند و سیگنال‌های ضربدری پرضرر (Whipsaw) می‌سازند.",
  },
  {
    id: "strat-rsi-mr",
    category: "strategies",
    title: "بازگشت به میانگین RSI با فیلتر کم‌نوسانی — RSI Mean Reversion",
    tag: "تکنیکال · rsi_mean_reversion",
    tagVariant: "info",
    keywords: ["rsi", "rsi_mean_reversion", "اشباع خرید", "اشباع فروش", "تکنیکال"],
    whatIs:
      "شناسایی سطوح اشباع فروش/خرید RSI(14) در کنار حمایت و مقاومت، به‌شرط آنکه نوسان بازار پایین باشد (صدک ATR زیر ۵۰٪ یا پهنای بولینگر کمتر از میانه ۵۰ کندلی).",
    howItHelps:
      "در فازهای آرام و رنج بازار، نقاط چرخش قیمت روی سطوح حمایت و مقاومت را با ریسک کنترل‌شده شکار می‌کند.",
    whenItFails:
      "در ریزش‌ها و رالی‌های پرشتاب با ATR بالا (که توسط فیلتر کم‌نوسانی رد می‌شود)، RSI می‌تواند برای مدت طولانی در ناحیه اشباع بماند و ورود خلاف روند پرخطر باشد.",
  },
  {
    id: "strat-donchian",
    category: "strategies",
    title: "شکست کانال دونچین (۲۰ کندلی) — Donchian Breakout",
    tag: "تکنیکال · donchian_breakout",
    tagVariant: "info",
    keywords: ["donchian", "donchian_breakout", "دونچین", "کانال", "شکست", "تکنیکال"],
    whatIs:
      "بررسی شکست و بسته‌شدن قیمت بالاتر از بالاترین سقف یا پایین‌تر از پایین‌ترین کف ۲۰ کندل اخیر با فیلتر تایید مومنتوم.",
    howItHelps:
      "آغاز موج‌های شکست قیمتی و خروج از نواحی تراکم را با قاعده شفاف و بدون قضاوت ذهنی دنبال می‌کند.",
    whenItFails:
      "در شکست‌های فیک سقف و کف کانال یا زمانی که حجم و رژیم بازار از ادامه حرکت پشتیبانی نکنند، قیمت سریعاً به داخل کانال بازمی‌گردد.",
  },
  {
    id: "strat-bb-squeeze",
    category: "strategies",
    title: "فشردگی بولینگر و کلتنر — Bollinger Squeeze",
    tag: "تکنیکال · bollinger_squeeze",
    tagVariant: "info",
    keywords: ["bollinger", "keltner", "squeeze", "bollinger_squeeze", "فشردگی", "تکنیکال"],
    whatIs:
      "ردیابی قرارگیری باندهای بولینگر درون کانال کلتنر (تراکم شدید نوسان) و معامله در لحظه انفجار و خروج قیمت از فشردگی.",
    howItHelps:
      "کمک می‌کند دقیقاً پیش از شروع حرکات انفجاری (Expansion) از سکون بازار، در جهت رهاسازی نوسان هم‌مسیر شویم.",
    whenItFails:
      "اگر شکست اولیه ناشی از شکار نقدینگی بدون ادامه مومنتوم باشد یا نوسان کل بازار پیش‌تر اشباع شده باشد، رهاسازی با برگشت سریع باطل می‌شود.",
  },
  {
    id: "strat-vwap",
    category: "strategies",
    title: "بازگشت به میانگین وزنی حجم — Session VWAP Reversion",
    tag: "تکنیکال · vwap_reversion",
    tagVariant: "info",
    keywords: ["vwap", "vwap_reversion", "میانگین وزنی حجم", "تعادل", "تکنیکال"],
    whatIs:
      "محاسبه میانگین قیمت وزنی حجم در سشن معاملاتی و انحراف استاندارد قیمت از آن برای شکار بازگشت از نقاط کشیده‌شده به سمت قیمت منصفانه (VWAP).",
    howItHelps:
      "انحراف‌های بیش از حد قیمت از ارزش میانگین حجمی معاملات سشن را با تارگت بازگشت به تعادل تشخیص می‌دهد.",
    whenItFails:
      "در روزهای روندی تک‌جهته و پرحجم (Trend Days)، قیمت ممکن است در طول کل روز از VWAP فاصله بگیرد و به میانگین برنگردد.",
  },
  {
    id: "strat-mtf-ema",
    category: "strategies",
    title: "هم‌راستایی EMA چندتایم‌فریمی (20/50) — MTF EMA Alignment",
    tag: "تکنیکال · mtf_ema_alignment",
    tagVariant: "info",
    keywords: ["mtf", "mtf_ema_alignment", "چند تایم فریمی", "ema", "تکنیکال"],
    whatIs:
      "بررسی هم‌زمان ترتیب صعودی یا نزولی قیمت و میانگین‌های EMA(20) و EMA(50) در تایم‌فریم جاری (مثلاً 1h) و تایم‌فریم بالاتر (4h).",
    howItHelps:
      "فقط زمانی سیگنال می‌دهد که موج کوتاه‌مدت و روند تایم‌فریم بالاتر دقیقاً هم‌سو باشند و نرخ موفقیت روند را ارتقا می‌دهد.",
    whenItFails:
      "هنگام تضاد بین دو تایم‌فریم یا در مراحل پایانی یک روند فرسوده که فاصله EMA20 و EMA50 بیش از حد باز شده است.",
  },
  {
    id: "strat-macro-news",
    category: "strategies",
    title: "فیلتر اخبار اقتصادی و رویدادهای کلان — Macro News Filter",
    tag: "فاندامنتال · macro_news_filter",
    tagVariant: "secondary",
    keywords: ["macro", "news", "calendar", "cpi", "nfp", "fomc", "macro_news_filter", "اخبار", "فاندامنتال"],
    whatIs:
      "پایش پنجره انتشار داده‌های کلان پرریسک (CPI، NFP، FOMC، نرخ بهره) و اعمال سکوت معاملاتی از ۳۰ دقیقه پیش تا ۱۵ دقیقه پس از خبر.",
    howItHelps:
      "سرمایه را از وایدشدن ناگهانی اسپرد و شدوهای دوطرفه هنگام انتشار اخبار حساس آمریکا و اروپا محافظت می‌کند (نیازمند پایش زنده LIVE_PAPER_REQUIRED).",
    whenItFails:
      "در تحلیل تاریخی بدون فید لحظه‌ای تقویم، اثر رویدادهای غیرمنتظره یا لغو زمانبندی‌شده بازتاب کامل ندارد و باید روی حساب زنده/Paper ارزیابی شود.",
  },
  {
    id: "strat-macro-bias",
    category: "strategies",
    title: "سوگیری کلان شاخص دلار (DXY) و هم‌بستگی کلان — Macro Trend Bias",
    tag: "فاندامنتال · macro_trend_bias",
    tagVariant: "secondary",
    keywords: ["dxy", "dx-y.nyb", "macro_trend_bias", "شاخص دلار", "بیت کوین", "فاندامنتال"],
    whatIs:
      "تحلیل روند واقعی شاخص دلار آمریکا (DX-Y.NYB) برای جفت‌ارزهای فارکس و طلا (GC=F) و تحلیل روند بیت‌کوین و فاصله از ATH برای بازار کریپتو.",
    howItHelps:
      "جریان باد موافق یا مخالف دلار جهانی را روشن می‌کند؛ مثلاً تقویت قطعی DXY فشار نزولی کلان روی طلا و EURUSD وارد می‌کند.",
    whenItFails:
      "وقتی دارایی تحت تاثیر یک شوک اختصاصی قرار گیرد و موقتاً ارتباط معکوس تاریخی خود با شاخص دلار یا بیت‌کوین را از دست بدهد.",
  },
  {
    id: "strat-inflation",
    category: "strategies",
    title: "سوگیری کلان تورم و بازده واقعی — Inflation Trend Bias",
    tag: "فاندامنتال · inflation_trend_bias",
    tagVariant: "secondary",
    keywords: ["inflation", "yield", "gc=f", "cl=f", "inflation_trend_bias", "تورم", "بازده واقعی", "نفت", "طلا", "فاندامنتال"],
    whatIs:
      "سنجش روند هم‌زمان کالاهای حساس به تورم (طلا GC=F و نفت خام CL=F) همراه با تقویم رویدادهای تورمی/بانکی برای تشخیص فشار بازده واقعی.",
    howItHelps:
      "سوگیری اقتصاد کلان در فازهای رشد انتظارات تورمی یا انقباض نرخ بهره را بدون نیاز به تحلیل اخبار دستی روی تصمیم سبد اثر می‌دهد.",
    whenItFails:
      "هنگام واگرایی بین روند طلا و نفت (سیگنال تورمی متناقض) یا در پنجره ممنوعیت فوری اخبار CPI/FOMC که استراتژی خودکار خنثی می‌شود.",
  },
  {
    id: "strat-vol-break",
    category: "strategies",
    title: "شکست رژیم نوسان — Volatility Regime Break (ATR% + ADX)",
    tag: "کمی · volatility_regime_break",
    tagVariant: "default",
    keywords: ["volatility", "atr", "adx", "volatility_regime_break", "نوسان", "کمی"],
    whatIs:
      "ترکیب صدک نوسان ATR(14) با شاخص قدرت روند ADX(14) و خطوط جهت‌دار +DI/-DI برای شناسایی آغاز فاز انبساط جهت‌دار.",
    howItHelps:
      "ورود به روندهای پرانرژی را زمانی صادر می‌کند که هم نوسان از خواب بیدار شده و هم قدرت روند از نظر آماری بالا باشد.",
    whenItFails:
      "اگر جهش ATR ناشی از یک اسپایک تک‌کندلی در انتهای روند باشد (خستگی روند)، احتمال اصلاح فوری و شکست ناموفق زیاد است.",
  },
  {
    id: "strat-ms-ob-fvg",
    category: "strategies",
    title: "هم‌گرایی ساختار، OB/FVG و تایم بالاتر — Market Structure OB/FVG",
    tag: "کمی · market_structure_ob_fvg",
    tagVariant: "default",
    keywords: ["market_structure_ob_fvg", "ob", "fvg", "bos", "htf", "کمی"],
    whatIs:
      "مدل‌سازی کمی ترکیب شکست ساختار (BOS)، بازگشت قیمت به نواحی مصرف‌نشده Order Block یا FVG، و الزام به هم‌جهتی با تایم‌فریم بالاتر (HTF).",
    howItHelps:
      "بهترین ترکیب Smart Money را به قانون عددی بدون احساسات تبدیل می‌کند و ورود خلاف جهت روند HTF را بدون Sweep نقدینگی مسدود می‌سازد.",
    whenItFails:
      "در نبود نواحی OB/FVG تمیز نزدیک به قیمت، یا هنگامی که قیمت بدون هیچ پولبکی مستقیماً در جهت شکست شتاب بگیرد.",
  },
  {
    id: "strat-momentum-factor",
    category: "strategies",
    title: "فاکتور مومنتوم تعدیل‌شده به ریسک (۱۲ ساعته) — Momentum Factor",
    tag: "کمی · momentum_factor",
    tagVariant: "default",
    keywords: ["momentum", "momentum_factor", "بازده ۱۲ ساعته", "atr", "فاکتور", "کمی"],
    whatIs:
      "محاسبه بازده قیمتی ۱۲ ساعته تقسیم بر ATR(14) یعنی (Return_12h / ATR) و رتبه‌بندی صدکی آن نسبت به تاریخچه همان نماد.",
    howItHelps:
      "قدرت حرکت را بر نوسان طبیعی دارایی نرمال‌سازی می‌کند تا تنها امواج مومنتوم واقعی (بزرگ‌تر از 1.5 ATR) سیگنال شوند.",
    whenItFails:
      "در نقاط اوج اشباع و فرسودگی روند، ممکن است فاکتور مومنتوم همچنان امتیاز بالایی نشان دهد در حالی که بازار آماده اصلاح است.",
  },
  {
    id: "strat-corr-break",
    category: "strategies",
    title: "شکست همبستگی پیرسون (۲۰ کندلی) — Correlation Breakdown",
    tag: "کمی · correlation_breakdown",
    tagVariant: "default",
    keywords: ["correlation", "pearson", "correlation_breakdown", "همبستگی", "پیرسون", "کمی"],
    whatIs:
      "محاسبه ضریب همبستگی غلتان ۲۰ کندلی پیرسون در برابر شاخص مرجع (BTCUSDT برای کریپتو و EURUSD=X برای فارکس/طلا) و ردیابی سقوط همبستگی از بالای ۰.۷۰ به زیر ۰.۲۵.",
    howItHelps:
      "لحظه‌ای که یک دارایی از شاخص مادر جدا شده و حرکت مستقل (آلفای اختصاصی) را آغاز می‌کند با دقت آماری شناسایی می‌کند.",
    whenItFails:
      "اگر جدایی همبستگی ناشی از بی‌تصمیمی و نوسان تصادفی بدون جهت‌گیری مستقل (حرکت کمتر از 0.75 ATR) باشد، سیگنال خنثی باقی می‌ماند.",
  },
  {
    id: "strat-zscore",
    category: "strategies",
    title: "بازگشت آماری به میانگین — Z-Score Mean Reversion (20)",
    tag: "کمی · zscore_mean_reversion",
    tagVariant: "default",
    keywords: ["zscore", "z-score", "zscore_mean_reversion", "انحراف معیار", "رنج", "کمی"],
    whatIs:
      "محاسبه فاصله استاندارد قیمت از میانگین متحرک ۲۰ کندلی: (Close - SMA20) / StdDev20 و صدور سیگنال در مقادیر افراطی Z <= -2.0 (خرید) و Z >= +2.0 (فروش).",
    howItHelps:
      "انحراف‌های آماری نادر را در رژیم‌های رنج و کم‌نوسان شکار کرده و تا بازگشت قیمت به میانگین با کنترل ریسک 2R هدف‌گذاری می‌کند.",
    whenItFails:
      "به‌طور صریح به رژیم رنج و صدک ATR زیر ۶۰٪ محدود شده است؛ در روندهای قوی یا جهش نوسانی، کشش قیمت به بالای ۲ انحراف معیار می‌تواند ادامه‌دار شود.",
  },
  {
    id: "strat-funding-oi",
    category: "strategies",
    title: "سنتیمنت فاندینگ، OI و دفتر سفارش — Funding & OI Sentiment",
    tag: "آن‌چین / مشتقات · funding_oi_sentiment",
    tagVariant: "info",
    keywords: ["funding", "oi", "open interest", "order book", "funding_oi_sentiment", "فاندینگ", "مشتقات"],
    whatIs:
      "تحلیل نرخ تامین مالی فیوچرز بایننس، حجم قراردادهای باز (Open Interest) و عدم تعادل ۲۰ سطح دفتر سفارش اسپات برای تشخیص ازدحام معامله‌گران اهرمی.",
    howItHelps:
      "از ورود خرید در شرایط Crowded Long (فاندینگ بسیار مثبت) جلوگیری می‌کند و موقعیت‌های شورت‌اسکوئیز را با تکیه بر جریان واقعی سفارشات شکار می‌کند.",
    whenItFails:
      "به تله‌متری لحظه‌ای فیوچرز و دفتر سفارش نیاز دارد (در تاریخچه کندلی صرف قابل بکتست نیست و با وضعیت LIVE_PAPER_REQUIRED در محیط زنده ارزیابی می‌شود).",
  },
  {
    id: "strat-onchain-spike",
    category: "strategies",
    title: "جهش فعالیت آن‌چین و سرعت گردش حجم — On-Chain Activity Spike",
    tag: "آن‌چین / مشتقات · onchain_activity_spike",
    tagVariant: "info",
    keywords: ["onchain", "volume", "turnover", "onchain_activity_spike", "آنچین", "حجم", "گردش"],
    whatIs:
      "تشخیص جهش غیرعادی حجم (Volume Z-Score >= 2.0) همراه با قراردادهای باز و نسبت سرعت گردش ۲۴ ساعته حجم به ارزش بازار (CoinGecko Volume/MCap) در رمزارزها.",
    howItHelps:
      "تمایز میان نوسان‌های بی‌رمق و ورود/خروج سنگین نقدینگی نهادی (انباشت در کلوز قدرتمند کندل یا توزیع در کلوز ضعیف) را مشخص می‌کند.",
    whenItFails:
      "در دارایی‌های غیررمزارزی غیرفعال است و برای اعتبارسنجی دقیق نیازمند تله‌متری زنده/آزمایشی (LIVE_PAPER_REQUIRED) در طول زمان است.",
  },
];

type ConceptsGuideModalProps = {
  open: boolean;
  onClose: () => void;
  initialCategory?: GuideCategoryKey;
  initialSearch?: string;
};

export function ConceptsGuideModal({
  open,
  onClose,
  initialCategory = "all",
  initialSearch = "",
}: ConceptsGuideModalProps) {
  const [mounted, setMounted] = useState(false);
  const [activeCategory, setActiveCategory] = useState<GuideCategoryKey>(initialCategory);
  const [search, setSearch] = useState(initialSearch);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    setMounted(true);
  }, []);

  useEffect(() => {
    if (!open) return;
    setActiveCategory(initialCategory);
    setSearch(initialSearch);
    const t = window.setTimeout(() => {
      searchInputRef.current?.focus();
    }, 30);
    return () => window.clearTimeout(t);
  }, [open, initialCategory, initialSearch]);

  useEffect(() => {
    if (!open) return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        onClose();
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener("keydown", handleKeyDown);
    };
  }, [open, onClose]);

  const countsByCategory = useMemo(() => {
    const q = search.trim().toLowerCase();
    const matchesSearch = (item: ConceptItem) => {
      if (!q) return true;
      return (
        item.title.toLowerCase().includes(q) ||
        item.tag.toLowerCase().includes(q) ||
        item.whatIs.toLowerCase().includes(q) ||
        item.howItHelps.toLowerCase().includes(q) ||
        item.whenItFails.toLowerCase().includes(q) ||
        item.keywords.some((kw) => kw.toLowerCase().includes(q))
      );
    };

    const counts: Record<GuideCategoryKey, number> = {
      all: 0,
      price_action: 0,
      signals: 0,
      validation: 0,
      strategies: 0,
    };

    for (const item of GUIDE_CONCEPTS) {
      if (matchesSearch(item)) {
        counts.all += 1;
        counts[item.category] += 1;
      }
    }
    return counts;
  }, [search]);

  const filteredItems = useMemo(() => {
    const q = search.trim().toLowerCase();
    return GUIDE_CONCEPTS.filter((item) => {
      if (activeCategory !== "all" && item.category !== activeCategory) {
        return false;
      }
      if (!q) return true;
      return (
        item.title.toLowerCase().includes(q) ||
        item.tag.toLowerCase().includes(q) ||
        item.whatIs.toLowerCase().includes(q) ||
        item.howItHelps.toLowerCase().includes(q) ||
        item.whenItFails.toLowerCase().includes(q) ||
        item.keywords.some((kw) => kw.toLowerCase().includes(q))
      );
    });
  }, [activeCategory, search]);

  if (!mounted || !open) return null;

  return createPortal(
    <div
      dir="rtl"
      role="dialog"
      aria-modal="true"
      aria-label="راهنمای جامع مفاهیم معاملاتی تریدبات"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
      className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 p-3 backdrop-blur-[2px] sm:p-6"
    >
      <div className="flex max-h-[90vh] w-full max-w-4xl flex-col overflow-hidden rounded-2xl border border-slate-200 bg-slate-50 shadow-2xl">
        {/* Header & Search */}
        <div className="flex flex-col gap-3 border-b border-slate-200 bg-white px-5 py-4">
          <div className="flex items-start justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-emerald-100 text-emerald-700">
                <BookOpen className="h-5 w-5" />
              </span>
              <div>
                <h2 className="text-base font-bold text-slate-900 sm:text-lg">
                  راهنمای مفاهیم پرایس اکشن، سیگنال‌ها، اعتبارسنجی و استراتژی‌ها
                </h2>
                <p className="text-xs text-slate-500">
                  توضیح شفاف هر مفهوم در ۳ بخش: چیست؟ · چطور کمک می‌کند؟ · چه زمانی نامعتبر می‌شود؟
                </p>
              </div>
            </div>

            <Button
              type="button"
              size="icon"
              variant="ghost"
              onClick={onClose}
              aria-label="بستن راهنمای مفاهیم"
              className="h-8 w-8 shrink-0 text-slate-500 hover:text-slate-900"
            >
              <X className="h-4 w-4" />
            </Button>
          </div>

          <div className="relative">
            <Search className="pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
            <Input
              ref={searchInputRef}
              dir="auto"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="جستجو در مفاهیم (مثلاً BOS، FVG، Sharpe، Z-Score، نرخ فاندینگ...)"
              className="ps-9 pe-20"
            />
            {search.trim() !== "" && (
              <button
                type="button"
                onClick={() => setSearch("")}
                className="absolute end-3 top-1/2 -translate-y-1/2 text-xs font-medium text-slate-500 hover:text-slate-900"
              >
                پاک‌کردن
              </button>
            )}
          </div>

          {/* Category Filter Pills */}
          <div className="flex flex-wrap items-center gap-1.5">
            {CATEGORY_TABS.map((tab) => {
              const Icon = tab.icon;
              const active = activeCategory === tab.key;
              return (
                <button
                  key={tab.key}
                  type="button"
                  onClick={() => setActiveCategory(tab.key)}
                  className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                    active
                      ? "border-slate-900 bg-slate-900 text-white"
                      : "border-slate-200 bg-slate-50 text-slate-700 hover:bg-slate-100"
                  }`}
                >
                  <Icon className="h-3.5 w-3.5" />
                  <span>{tab.label}</span>
                  <span
                    dir="ltr"
                    className={`rounded px-1.5 py-0.5 font-mono text-[10px] ${
                      active ? "bg-white/20 text-white" : "bg-white text-slate-600"
                    }`}
                  >
                    {countsByCategory[tab.key]}
                  </span>
                </button>
              );
            })}
          </div>
        </div>

        {/* Content List */}
        <div className="flex-1 overflow-y-auto p-4 sm:p-5">
          {filteredItems.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-slate-300 bg-white p-10 text-center">
              <p className="text-sm font-medium text-slate-700">
                هیچ مفهومی مطابق عبارت «{search}» در این دسته پیدا نشد.
              </p>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => {
                  setSearch("");
                  setActiveCategory("all");
                }}
              >
                نمایش همه مفاهیم
              </Button>
            </div>
          ) : (
            <div className="grid gap-3.5 sm:grid-cols-2">
              {filteredItems.map((item) => (
                <article
                  key={item.id}
                  className="flex flex-col gap-3 rounded-xl border border-slate-200 bg-white p-4 shadow-sm"
                >
                  <div className="flex items-start justify-between gap-2 border-b border-slate-100 pb-2.5">
                    <h3 className="text-sm font-bold leading-snug text-slate-900">{item.title}</h3>
                    <Badge
                      variant={item.tagVariant ?? "secondary"}
                      dir="auto"
                      className="shrink-0 font-mono text-[10px]"
                    >
                      {item.tag}
                    </Badge>
                  </div>

                  <div className="space-y-2.5 text-xs leading-relaxed">
                    <div className="rounded-lg bg-slate-50 p-2.5">
                      <p className="mb-1 flex items-center gap-1.5 font-semibold text-slate-800">
                        <HelpCircle className="h-3.5 w-3.5 shrink-0 text-sky-600" />
                        <span>چیست؟</span>
                      </p>
                      <p className="text-slate-600">{item.whatIs}</p>
                    </div>

                    <div className="rounded-lg bg-emerald-50/70 p-2.5">
                      <p className="mb-1 flex items-center gap-1.5 font-semibold text-emerald-900">
                        <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-600" />
                        <span>چطور به معامله کمک می‌کند؟</span>
                      </p>
                      <p className="text-emerald-950/90">{item.howItHelps}</p>
                    </div>

                    <div className="rounded-lg bg-amber-50/80 p-2.5">
                      <p className="mb-1 flex items-center gap-1.5 font-semibold text-amber-950">
                        <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-amber-600" />
                        <span>چه زمانی سیگنال نامعتبر می‌شود؟</span>
                      </p>
                      <p className="text-amber-950/90">{item.whenItFails}</p>
                    </div>
                  </div>
                </article>
              ))}
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-slate-200 bg-white px-5 py-3 text-xs text-slate-500">
          <span>برای بستن می‌توانید کلید Esc را فشار دهید یا بیرون از کادر کلیک کنید.</span>
          <Button type="button" size="sm" variant="outline" onClick={onClose}>
            بستن راهنما
          </Button>
        </div>
      </div>
    </div>,
    document.body
  );
}
