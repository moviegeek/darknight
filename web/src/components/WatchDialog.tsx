import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Clock, Film, Home, Popcorn, Users, X } from "lucide-react";

import { listTheaters } from "../api/client";
import type { WatchInput, WatchLocation, WatchPlay, WatchPrecision } from "../api/types";
import { cn } from "../lib/format";
import { formatDateInput, formatTimeInput, formatWatch, invalidateWatches, pad2 } from "../lib/watch";
import { MonthCalendar } from "./MonthCalendar";

const PRECISIONS: Array<{ value: WatchPrecision; label: string }> = [
  { value: "day", label: "具体日期" },
  { value: "month", label: "年月" },
  { value: "quarter", label: "季度" },
  { value: "year", label: "仅年份" },
  { value: "unknown", label: "不记得" },
];

const LOCATIONS: Array<{ value: WatchLocation; label: string }> = [
  { value: "", label: "不填" },
  { value: "theater", label: "影院" },
  { value: "home", label: "家里" },
];

const COMPANY: Array<{ value: "alone" | "friends"; label: string }> = [
  { value: "alone", label: "一个人" },
  { value: "friends", label: "和朋友" },
];

const FIRST_YEAR = 1930;
const MAX_SUGGESTIONS = 6;

export function LocationIcon({
  location,
  theater,
  screen,
  seat,
  className,
}: {
  location: WatchLocation;
  theater?: string;
  screen?: string;
  seat?: string;
  className?: string;
}) {
  if (!location) return null;
  const Icon = location === "home" ? Home : Popcorn;
  const where = [theater, screen, seat && `座位 ${seat}`].filter(Boolean).join(" · ");
  const label = location === "home" ? "在家观看" : where ? `影院：${where}` : "影院观看";
  return (
    <span title={label} aria-label={label} role="img" className="shrink-0">
      <Icon className={cn("h-3 w-3", className)} />
    </span>
  );
}

// FriendsIcon marks a viewing (or a film) watched together with other people.
// The count is only in the tooltip.
export function FriendsIcon({ people, className }: { people?: number; className?: string }) {
  if (!people || people < 2) return null;
  const label = people > 2 ? `和朋友一起看（${people} 人）` : "和朋友一起看";
  return (
    <span title={label} aria-label={label} role="img" className="shrink-0">
      <Users className={cn("h-3 w-3", className)} />
    </span>
  );
}

// Converts a date (YYYY-MM-DD) plus optional HH:MM into local unix seconds.
function toUnix(date: string, time: string): number {
  const [y, mo, d] = date.split("-").map(Number);
  const [h, mi] = time ? time.split(":").map(Number) : [0, 0];
  return Math.floor(new Date(y, mo - 1, d, h, mi).getTime() / 1000);
}

// Normalizes a TMDB-style release_date ("YYYY-MM-DD" or longer ISO) to YYYY-MM-DD.
function normalizeReleaseDate(raw: string | undefined): string | null {
  const m = raw?.trim().match(/^(\d{4}-\d{2}-\d{2})/);
  if (!m) return null;
  return formatDateInput(new Date(toUnix(m[1], "") * 1000)) === m[1] ? m[1] : null;
}

// WatchDialog adds or edits one viewing: how precisely the date is known,
// the date itself, and optionally where the film was watched.
export function WatchDialog({
  title,
  subtitle,
  initial,
  releaseDate,
  save,
  onClose,
}: {
  title: string;
  subtitle?: string;
  initial?: WatchPlay;
  releaseDate?: string;
  save: (input: WatchInput) => Promise<unknown>;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const release = normalizeReleaseDate(releaseDate);

  // Every picker starts from the date already on record, so switching to a
  // coarser precision keeps its year and month.
  const start = new Date(initial?.watched_at ? initial.watched_at * 1000 : Date.now());
  const [py, pm] = (initial?.period ?? "").split("-"); // "2023", "06" | "Q2"
  const startMonth = pm?.startsWith("Q")
    ? Number(pm.slice(1)) * 3
    : pm
      ? Number(pm)
      : start.getMonth() + 1;

  const [precision, setPrecision] = useState<WatchPrecision>(initial?.precision ?? "day");
  const [date, setDate] = useState(() => formatDateInput(start));
  const [time, setTime] = useState(() => (initial?.has_time ? formatTimeInput(start) : ""));
  const [year, setYear] = useState(py ? Number(py) : start.getFullYear());
  const [month, setMonth] = useState(startMonth);
  const [location, setLocation] = useState<WatchLocation>(initial?.location ?? "");
  const [theater, setTheater] = useState(initial?.theater ?? "");
  const [screen, setScreen] = useState(initial?.screen ?? "");
  const [seat, setSeat] = useState(initial?.seat ?? "");
  // people watching together, counting me; kept as text while typing
  const [people, setPeople] = useState(String(Math.max(initial?.people ?? 1, 1)));
  const withFriends = Number(people) > 1;
  const quarter = Math.ceil(month / 3);

  const input = useMemo<WatchInput>(() => {
    const inTheater = location === "theater";
    const where = {
      location,
      theater: inTheater ? theater.trim() : "",
      screen: inTheater ? screen.trim() : "",
      seat: inTheater ? seat.trim() : "",
      people: Math.min(Math.max(Math.round(Number(people)) || 1, 1), 99),
    };
    switch (precision) {
      case "day": {
        const unix = toUnix(date, time);
        // the picker drops seconds: an unchanged date keeps the original instant
        const same =
          initial?.precision === "day" &&
          initial.has_time === !!time &&
          Math.floor(initial.watched_at / 60) === Math.floor(unix / 60);
        return { precision, watched_at: same ? initial.watched_at : unix, has_time: !!time, ...where };
      }
      case "month":
        return { precision, period: `${year}-${pad2(month)}`, ...where };
      case "quarter":
        return { precision, period: `${year}-Q${quarter}`, ...where };
      case "year":
        return { precision, period: String(year), ...where };
      default:
        return { precision, ...where };
    }
  }, [precision, date, time, year, month, quarter, location, theater, screen, seat, people, initial]);

  const mut = useMutation({
    mutationFn: () => save(input),
    onSuccess: () => {
      invalidateWatches(qc);
      onClose();
    },
  });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50"
      onClick={onClose}
    >
      <form
        role="dialog"
        aria-label={title}
        className="mx-4 max-h-[92vh] w-full max-w-sm overflow-y-auto rounded-lg border border-border bg-bg-panel p-5 shadow-xl"
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault();
          if (!mut.isPending) mut.mutate();
        }}
      >
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h3 className="font-semibold text-ink">{title}</h3>
            {subtitle && <p className="mt-0.5 truncate text-sm text-ink-muted">{subtitle}</p>}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded p-1 text-ink-dim hover:bg-bg hover:text-ink"
            aria-label="关闭"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="mt-4 text-xs text-ink-dim">什么时候看的？</div>
        <Segmented options={PRECISIONS} value={precision} onChange={setPrecision} />

        <div className="mt-3 space-y-3">
          {precision === "day" && (
            <>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  className="chip"
                  onClick={() => {
                    const now = new Date();
                    setDate(formatDateInput(now));
                    setTime(formatTimeInput(now));
                  }}
                >
                  <Clock className="h-3 w-3" />
                  刚刚
                </button>
                {release && (
                  <button
                    type="button"
                    className="chip"
                    onClick={() => {
                      setDate(release);
                      setTime("");
                    }}
                  >
                    <Film className="h-3 w-3" />
                    上映日 {release}
                  </button>
                )}
              </div>
              <MonthCalendar value={date} onChange={setDate} />
              <label className="block text-xs text-ink-dim">
                时间（可选）
                <input
                  type="time"
                  value={time}
                  onChange={(e) => setTime(e.target.value)}
                  className="mt-1 w-full rounded-md border border-border bg-bg px-3 py-1.5 text-sm text-ink outline-none focus:border-ink-dim"
                />
              </label>
            </>
          )}
          {(precision === "month" || precision === "quarter" || precision === "year") && (
            <YearSelect value={year} onChange={setYear} />
          )}
          {precision === "month" && (
            <div className="grid grid-cols-4 gap-1.5">
              {Array.from({ length: 12 }, (_, i) => i + 1).map((m) => (
                <PickButton key={m} active={month === m} onClick={() => setMonth(m)}>
                  {m}月
                </PickButton>
              ))}
            </div>
          )}
          {precision === "quarter" && (
            <div className="grid grid-cols-4 gap-1.5">
              {[1, 2, 3, 4].map((q) => (
                <PickButton key={q} active={quarter === q} onClick={() => setMonth(q * 3)}>
                  <span className="block font-medium">Q{q}</span>
                  <span className="block text-[10px] opacity-70">
                    {q * 3 - 2}–{q * 3}月
                  </span>
                </PickButton>
              ))}
            </div>
          )}
          {precision === "unknown" && (
            <p className="rounded-md border border-border bg-bg px-3 py-2 text-sm text-ink-muted">
              会记为「日期未知」，排在观看历史的最后。
            </p>
          )}
        </div>

        <div className="mt-4 text-xs text-ink-dim">在哪里看的？（可选）</div>
        <Segmented options={LOCATIONS} value={location} onChange={setLocation} />
        {location === "theater" && (
          <>
            <TheaterInput value={theater} onChange={setTheater} />
            <div className="mt-2 grid grid-cols-2 gap-2">
              <input
                value={screen}
                onChange={(e) => setScreen(e.target.value)}
                placeholder="影厅（可选），如 Screen 10"
                aria-label="影厅"
                maxLength={50}
                autoComplete="off"
                className="w-full rounded-md border border-border bg-bg px-3 py-1.5 text-sm text-ink outline-none placeholder:text-ink-dim focus:border-ink-dim"
              />
              <input
                value={seat}
                onChange={(e) => setSeat(e.target.value)}
                placeholder="座位（可选），如 G-11"
                aria-label="座位"
                maxLength={50}
                autoComplete="off"
                className="w-full rounded-md border border-border bg-bg px-3 py-1.5 text-sm text-ink outline-none placeholder:text-ink-dim focus:border-ink-dim"
              />
            </div>
          </>
        )}

        <div className="mt-4 text-xs text-ink-dim">和谁一起？</div>
        <div className="flex items-center gap-2">
          <div className="flex-1">
            <Segmented
              options={COMPANY}
              value={withFriends ? "friends" : "alone"}
              onChange={(v) => setPeople(v === "friends" ? (withFriends ? people : "2") : "1")}
            />
          </div>
          {withFriends && (
            <label className="mt-1.5 flex items-center gap-1.5 text-xs text-ink-muted">
              共
              <input
                type="number"
                min={2}
                max={99}
                value={people}
                onChange={(e) => setPeople(e.target.value)}
                onBlur={() => setPeople(String(Math.min(Math.max(Math.round(Number(people)) || 2, 2), 99)))}
                aria-label="一起看的人数（包括自己）"
                className="w-14 rounded-md border border-border bg-bg px-2 py-1 text-sm text-ink outline-none focus:border-ink-dim"
              />
              人
            </label>
          )}
        </div>

        {mut.error && <p className="mt-3 text-xs text-rose-300">保存失败：{String(mut.error)}</p>}
        <div className="mt-5 flex items-center justify-between gap-2">
          <span className="text-xs text-ink-dim">
            {formatWatch(
              {
                precision: input.precision,
                period: input.period ?? "",
                watched_at: input.watched_at ?? 0,
                has_time: !!input.has_time,
              },
              true
            )}
          </span>
          <button
            type="submit"
            disabled={mut.isPending}
            className="inline-flex items-center gap-1.5 rounded-md bg-accent px-4 py-1.5 text-sm font-medium text-white hover:bg-accent/90 disabled:opacity-40"
          >
            <Check className="h-3.5 w-3.5" />
            保存
          </button>
        </div>
      </form>
    </div>
  );
}

function Segmented<T extends string>({
  options,
  value,
  onChange,
}: {
  options: Array<{ value: T; label: string }>;
  value: T;
  onChange: (v: T) => void;
}) {
  return (
    <div className="mt-1.5 flex rounded-md border border-border bg-bg p-0.5 text-xs">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={value === o.value}
          onClick={() => onChange(o.value)}
          className={cn(
            "flex-1 whitespace-nowrap rounded px-1 py-1.5 transition",
            value === o.value ? "bg-accent/15 font-medium text-accent" : "text-ink-muted hover:text-ink"
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

function PickButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={cn(
        "rounded-md border py-1.5 text-center text-sm transition",
        active
          ? "border-accent bg-accent text-white"
          : "border-border text-ink-muted hover:border-ink-dim hover:text-ink"
      )}
    >
      {children}
    </button>
  );
}

function YearSelect({ value, onChange }: { value: number; onChange: (y: number) => void }) {
  const newest = Math.max(new Date().getFullYear(), value);
  const oldest = Math.min(FIRST_YEAR, value);
  return (
    <select
      value={value}
      onChange={(e) => onChange(Number(e.target.value))}
      aria-label="年"
      className="w-full rounded-md border border-border bg-bg px-3 py-1.5 text-sm text-ink outline-none focus:border-ink-dim"
    >
      {Array.from({ length: newest - oldest + 1 }, (_, i) => newest - i).map((y) => (
        <option key={y} value={y}>
          {y}年
        </option>
      ))}
    </select>
  );
}

// Free text with the theaters entered before offered as chips, narrowed as
// the user types.
function TheaterInput({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const { data } = useQuery({ queryKey: ["theaters"], queryFn: listTheaters });
  const needle = value.trim().toLowerCase();
  const suggestions = (data ?? [])
    .filter((n) => n.toLowerCase() !== needle && n.toLowerCase().includes(needle))
    .slice(0, MAX_SUGGESTIONS);
  return (
    <div className="mt-2">
      <input
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="影院名称（可选）"
        aria-label="影院名称"
        maxLength={100}
        autoComplete="off"
        className="w-full rounded-md border border-border bg-bg px-3 py-1.5 text-sm text-ink outline-none placeholder:text-ink-dim focus:border-ink-dim"
      />
      {suggestions.length > 0 && (
        <div className="mt-1.5 flex flex-wrap gap-1.5" aria-label="去过的影院">
          {suggestions.map((n) => (
            <button key={n} type="button" className="chip max-w-full" onClick={() => onChange(n)}>
              <span className="truncate">{n}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
