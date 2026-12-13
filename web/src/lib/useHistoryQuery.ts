import { useCallback, useState } from "react";
import type { HistoryQuery } from "../api/types";

// The history page's scope / sort / search, persisted like the library's
// query so it survives opening a movie and navigating back.
const QUERY_KEY = "darknight:historyQuery";
const QUERY_DEFAULT: HistoryQuery = { sort: "last_watched", desc: true, scope: "all", location: "", q: "" };

function readStored(): HistoryQuery {
  try {
    const raw = localStorage.getItem(QUERY_KEY);
    if (!raw) return { ...QUERY_DEFAULT };
    return { ...QUERY_DEFAULT, ...(JSON.parse(raw) as Partial<HistoryQuery>) };
  } catch {
    return { ...QUERY_DEFAULT };
  }
}

export function useHistoryQuery(): [HistoryQuery, (q: HistoryQuery) => void] {
  const [query, setQuery] = useState<HistoryQuery>(readStored);
  const set = useCallback((q: HistoryQuery) => {
    setQuery(q);
    try {
      localStorage.setItem(QUERY_KEY, JSON.stringify(q));
    } catch {
      // ignore quota / disabled storage
    }
  }, []);
  return [query, set];
}
