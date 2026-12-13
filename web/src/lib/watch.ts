// Helpers for watch records: dates of varying precision and cache upkeep.
import type { QueryClient } from "@tanstack/react-query";

import type { WatchPlay } from "../api/types";

export function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

export function formatDateInput(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

export function formatTimeInput(d: Date): string {
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

// "2023-06-01", "2023-06", "2023 · Q2", "2023" or "日期未知"; withTime adds
// the clock time of an exact date when it is known.
export function formatWatch(
  p: Pick<WatchPlay, "precision" | "period" | "watched_at" | "has_time">,
  withTime = false
): string {
  if (p.precision === "unknown") return "日期未知";
  if (p.precision !== "day") return p.period.replace("-Q", " · Q");
  const d = new Date(p.watched_at * 1000);
  const date = formatDateInput(d);
  return withTime && p.has_time ? `${date} ${formatTimeInput(d)}` : date;
}

// Everything that shows watch data, refetched after a record changes.
export function invalidateWatches(qc: QueryClient) {
  for (const key of ["movie", "movies", "history", "movie-facets", "theaters"]) {
    qc.invalidateQueries({ queryKey: [key] });
  }
}
