import { useEffect, useMemo, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";

import { cn } from "../lib/format";
import { formatDateInput, pad2 } from "../lib/watch";

const WEEKDAYS = ["一", "二", "三", "四", "五", "六", "日"] as const;

// MonthCalendar: compact month grid with year/month jump controls so older
// release years are reachable without dozens of arrow clicks.
export function MonthCalendar({
  value,
  onChange,
}: {
  value: string; // YYYY-MM-DD
  onChange: (next: string) => void;
}) {
  const selected = useMemo(() => {
    const [y, m, d] = value.split("-").map(Number);
    return { y, m, d };
  }, [value]);
  const [viewYear, setViewYear] = useState(selected.y);
  const [viewMonth, setViewMonth] = useState(selected.m); // 1-12

  useEffect(() => {
    setViewYear(selected.y);
    setViewMonth(selected.m);
  }, [selected.y, selected.m]);

  const today = formatDateInput(new Date());
  const firstDow = new Date(viewYear, viewMonth - 1, 1).getDay(); // 0=Sun
  // Convert to Monday-first offset (0=Mon ... 6=Sun).
  const offset = (firstDow + 6) % 7;
  const daysInMonth = new Date(viewYear, viewMonth, 0).getDate();
  // Always fill 6 weeks (42 cells) so months with 5 vs 6 rows keep a stable
  // height and the prev/next arrows don't jump when navigating.
  const cells: Array<number | null> = [
    ...Array.from({ length: offset }, () => null),
    ...Array.from({ length: daysInMonth }, (_, i) => i + 1),
  ];
  while (cells.length < 42) cells.push(null);

  const shiftMonth = (delta: number) => {
    const d = new Date(viewYear, viewMonth - 1 + delta, 1);
    setViewYear(d.getFullYear());
    setViewMonth(d.getMonth() + 1);
  };

  const years = useMemo(() => {
    const nowY = new Date().getFullYear();
    const from = Math.min(selected.y, nowY) - 80;
    const to = Math.max(selected.y, nowY) + 5;
    const out: number[] = [];
    for (let y = to; y >= from; y--) out.push(y);
    return out;
  }, [selected.y]);

  return (
    <div className="rounded-md border border-border bg-bg p-3">
      <div className="mb-2 flex items-center gap-1">
        <button
          type="button"
          onClick={() => shiftMonth(-1)}
          className="rounded p-1 text-ink-dim hover:bg-bg-hover hover:text-ink"
          aria-label="上一月"
        >
          <ChevronLeft className="h-4 w-4" />
        </button>
        <select
          value={viewYear}
          onChange={(e) => setViewYear(Number(e.target.value))}
          className="min-w-0 flex-1 rounded-md border border-border bg-bg-panel px-2 py-1 text-sm text-ink outline-none"
          aria-label="年"
        >
          {years.map((y) => (
            <option key={y} value={y}>
              {y}年
            </option>
          ))}
        </select>
        <select
          value={viewMonth}
          onChange={(e) => setViewMonth(Number(e.target.value))}
          className="rounded-md border border-border bg-bg-panel px-2 py-1 text-sm text-ink outline-none"
          aria-label="月"
        >
          {Array.from({ length: 12 }, (_, i) => i + 1).map((m) => (
            <option key={m} value={m}>
              {m}月
            </option>
          ))}
        </select>
        <button
          type="button"
          onClick={() => shiftMonth(1)}
          className="rounded p-1 text-ink-dim hover:bg-bg-hover hover:text-ink"
          aria-label="下一月"
        >
          <ChevronRight className="h-4 w-4" />
        </button>
      </div>

      <div className="mb-1 grid grid-cols-7 gap-0.5 text-center text-[10px] text-ink-dim">
        {WEEKDAYS.map((w) => (
          <div key={w} className="py-1">
            {w}
          </div>
        ))}
      </div>
      <div className="grid h-48 grid-cols-7 grid-rows-6 gap-0.5">
        {cells.map((day, i) => {
          if (day == null) {
            return <div key={`e-${i}`} className="min-h-0" aria-hidden />;
          }
          const iso = `${viewYear}-${pad2(viewMonth)}-${pad2(day)}`;
          const isSelected = iso === value;
          const isToday = iso === today;
          return (
            <button
              key={iso}
              type="button"
              onClick={() => onChange(iso)}
              className={cn(
                "box-border flex min-h-0 items-center justify-center rounded-md border text-sm transition",
                isSelected
                  ? "border-accent bg-accent font-medium text-white"
                  : isToday
                    ? "border-accent/50 text-accent hover:bg-accent/10"
                    : "border-transparent text-ink-muted hover:bg-bg-hover hover:text-ink"
              )}
            >
              {day}
            </button>
          );
        })}
      </div>

      <div className="mt-2 flex items-center justify-between text-xs text-ink-dim">
        <span>已选 {value}</span>
        <button
          type="button"
          onClick={() => {
            const now = new Date();
            onChange(formatDateInput(now));
            setViewYear(now.getFullYear());
            setViewMonth(now.getMonth() + 1);
          }}
          className="text-accent hover:underline"
        >
          今天
        </button>
      </div>
    </div>
  );
}
