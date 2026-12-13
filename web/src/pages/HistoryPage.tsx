import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Home, Popcorn, Search } from "lucide-react";

import { listHistory } from "../api/client";
import type { HistoryItem, HistoryLocation, HistoryScope, HistorySort } from "../api/types";
import { CardSizeSlider } from "../components/CardSizeSlider";
import { HistoryCard } from "../components/HistoryCard";
import { HistoryFilterPanel } from "../components/HistoryFilterPanel";
import { cn } from "../lib/format";
import { useCardSize } from "../lib/useCardSize";
import { useHistoryQuery } from "../lib/useHistoryQuery";

// Sort options mirror the library's, with 添加时间 (a library-only notion)
// swapped for the history-specific 最近观看 and 观看次数. `desc` is the
// direction a field starts in when picked; clicking the active one flips it.
const SORTS: Array<{ value: HistorySort; label: string; desc: boolean }> = [
  { value: "last_watched", label: "最近观看", desc: true },
  { value: "title", label: "标题", desc: false },
  { value: "year", label: "年份", desc: true },
  { value: "vote_average", label: "评分", desc: true },
  { value: "runtime", label: "片长", desc: false },
  { value: "plays", label: "观看次数", desc: true },
];

const SCOPES: Array<{ value: HistoryScope; label: string; hint: string }> = [
  { value: "all", label: "全部", hint: "所有看过的电影" },
  { value: "library", label: "在库", hint: "资料库里有文件的电影" },
  { value: "missing", label: "未收藏", hint: "看过，但资料库里没有文件" },
];

// Where any of a film's viewings happened. A viewing with no location
// recorded counts as home.
const LOCATIONS: Array<{ value: HistoryLocation; label: string; hint: string }> = [
  { value: "", label: "全部", hint: "不按观看地点筛选" },
  { value: "theater", label: "影院", hint: "至少有一次在影院看" },
  { value: "home", label: "在家", hint: "至少有一次不在影院看（包括没填地点的）" },
];

export default function HistoryPage() {
  const [query, setQuery] = useHistoryQuery();
  const [cardSize, setCardSize] = useCardSize();
  const [showCounts, setShowCounts] = useState(true);

  // the search box is debounced so typing doesn't fire a request per key
  const [search, setSearch] = useState(query.q ?? "");
  useEffect(() => {
    const t = setTimeout(() => {
      if ((query.q ?? "") !== search) setQuery({ ...query, q: search });
    }, 250);
    return () => clearTimeout(t);
  }, [search, query, setQuery]);

  const { data, isLoading, error } = useQuery({
    queryKey: ["history", query],
    queryFn: () => listHistory(query),
    placeholderData: (prev) => prev,
  });
  const items = data?.items ?? [];
  const facets = data?.facets;
  const counts = facets?.scope;
  // keep the sidebar's chip lists stable while a refetch is in flight
  const countries = data?.countries ?? [];
  const watchYears = data?.watch_years ?? [];

  // When sorted by watch time, group the cards by the year of the latest
  // viewing; the server puts unknown dates last. Any other sort is a single
  // flat grid.
  const groups = useMemo(() => {
    if (query.sort !== "last_watched") return [{ label: "", items }];
    const out: Array<{ label: string; items: HistoryItem[] }> = [];
    for (const it of items) {
      const label = it.watch_year ? String(it.watch_year) : "日期未知";
      const last = out[out.length - 1];
      if (last && last.label === label) last.items.push(it);
      else out.push({ label, items: [it] });
    }
    return out;
  }, [items, query.sort]);

  return (
    <div className="flex">
      <HistoryFilterPanel
        query={query}
        onChange={setQuery}
        total={items.length}
        facets={facets}
        showCounts={showCounts}
        onToggleCounts={setShowCounts}
        countries={countries}
        watchYears={watchYears}
      />
      <div className="min-w-0 flex-1 px-6 py-5">
        {/* toolbar */}
        <div className="mb-5 flex flex-wrap items-center gap-x-6 gap-y-3">
          <div className="flex rounded-md border border-border bg-bg-panel p-0.5 text-xs">
            {SCOPES.map((s) => (
              <button
                key={s.value}
                type="button"
                title={s.hint}
                onClick={() => setQuery({ ...query, scope: s.value })}
                className={cn(
                  "flex items-center gap-1.5 rounded px-3 py-1 transition",
                  query.scope === s.value
                    ? "bg-bg-card text-ink"
                    : "text-ink-muted hover:text-ink",
                )}
              >
                {s.value === "library" && (
                  <span className="h-2 w-2 rounded-full bg-emerald-400" />
                )}
                {s.value === "missing" && (
                  <span className="h-2 w-2 rounded-full border border-dashed border-ink-muted" />
                )}
                {s.label}
                {counts && (
                  <span className="text-ink-dim">{counts[s.value]}</span>
                )}
              </button>
            ))}
          </div>

          <div className="flex rounded-md border border-border bg-bg-panel p-0.5 text-xs" aria-label="观看地点">
            {LOCATIONS.map((l) => {
              const active = (query.location ?? "") === l.value;
              const n = facets?.location?.[l.value || "all"];
              return (
                <button
                  key={l.value || "all"}
                  type="button"
                  title={l.hint}
                  aria-pressed={active}
                  onClick={() => setQuery({ ...query, location: l.value })}
                  className={cn(
                    "flex items-center gap-1.5 rounded px-3 py-1 transition",
                    active ? "bg-bg-card text-ink" : "text-ink-muted hover:text-ink",
                  )}
                >
                  {l.value === "theater" && <Popcorn className="h-3 w-3" />}
                  {l.value === "home" && <Home className="h-3 w-3" />}
                  {l.label}
                  {n !== undefined && <span className="text-ink-dim">{n}</span>}
                </button>
              );
            })}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-ink-dim">排序</span>
            {SORTS.map((s) => (
              <button
                key={s.value}
                type="button"
                onClick={() =>
                  query.sort === s.value
                    ? setQuery({ ...query, desc: !query.desc })
                    : setQuery({ ...query, sort: s.value, desc: s.desc })
                }
                className={
                  "chip " + (query.sort === s.value ? "chip-active" : "")
                }
              >
                {s.label}
                {query.sort === s.value &&
                  (query.desc ? (
                    <ArrowDown className="h-3 w-3" />
                  ) : (
                    <ArrowUp className="h-3 w-3" />
                  ))}
              </button>
            ))}
          </div>

          <label className="flex items-center gap-2 rounded-md border border-border bg-bg-panel px-2.5 py-1.5 text-xs text-ink-muted focus-within:border-ink-dim">
            <Search className="h-3.5 w-3.5" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="搜索标题"
              className="w-40 bg-transparent text-ink outline-none placeholder:text-ink-dim"
            />
          </label>

          <div className="ml-auto">
            <CardSizeSlider size={cardSize} onChange={setCardSize} />
          </div>
        </div>

        {error && (
          <div className="rounded-md border border-accent/40 bg-accent/10 px-4 py-3 text-sm text-accent">
            加载失败：{String(error)}
          </div>
        )}

        {isLoading ? (
          <div className="py-24 text-center text-ink-dim">加载中…</div>
        ) : items.length === 0 ? (
          <EmptyState
            filtered={
              !!counts?.all ||
              !!(
                query.q ||
                query.country ||
                query.runtime_bucket ||
                query.watch_year ||
                query.rewatched
              )
            }
          />
        ) : (
          <>
            {groups.map((g, i) => (
              <section
                key={g.label || "all"}
                className={cn("mb-8", i > 0 && "border-t border-border pt-5")}
              >
                {g.label && (
                  <h2 className="mb-3 flex items-baseline gap-2 text-xl font-semibold text-ink">
                    {g.label}
                    <span className="text-xs font-normal text-ink-dim">
                      {g.items.length} 部
                    </span>
                  </h2>
                )}
                <div
                  className="grid gap-4"
                  style={{
                    gridTemplateColumns: `repeat(auto-fill, minmax(${cardSize}px, 1fr))`,
                  }}
                >
                  {g.items.map((it) => (
                    <HistoryCard key={it.key} item={it} size={cardSize} />
                  ))}
                </div>
              </section>
            ))}
            <div className="mt-2 text-center text-xs text-ink-dim">
              共 {items.length} 部
            </div>
          </>
        )}
      </div>
    </div>
  );
}

function EmptyState({ filtered }: { filtered: boolean }) {
  if (filtered) {
    return (
      <div className="py-24 text-center text-ink-muted">
        没有符合条件的观看记录。
      </div>
    );
  }
  return (
    <div className="py-24 text-center">
      <p className="text-lg text-ink">还没有观看记录</p>
      <p className="mt-2 text-sm text-ink-muted">
        在电影详情页标记「已看」，或在「设置」中连接 Trakt 同步观看历史。
      </p>
    </div>
  );
}
