import { useState } from "react";
import { ChevronDown, ChevronUp, Eye, EyeOff, RotateCcw } from "lucide-react";

import type { CountryCount, HistoryFacets, HistoryQuery } from "../api/types";
import { cn, countryFlagEmoji } from "../lib/format";
import { Chip, FilterGroup, MIN_COUNTRY_CHIP_COUNT, RuntimeHistogram } from "./FilterPanel";

// The history page's filter sidebar, built from the library sidebar's parts.
// Only dimensions that apply to every watched film are kept: the file-based
// ones (resolution, source, codec, HDR, subtitles) describe owned copies
// only, and watch/match state is meaningless here. Scope, sort and search
// stay in the page's top bar.

// Watch years shown before the "更早" toggle; a long Trakt history spans
// decades and would otherwise push every other group off screen.
const RECENT_YEARS = 12;
export function HistoryFilterPanel({
  query,
  onChange,
  total,
  facets,
  showCounts,
  onToggleCounts,
  countries,
  watchYears,
}: {
  query: HistoryQuery;
  onChange: (q: HistoryQuery) => void;
  total: number;
  facets?: HistoryFacets;
  showCounts: boolean;
  onToggleCounts: (show: boolean) => void;
  countries: CountryCount[];
  watchYears: Array<{ year: number; count: number }>;
}) {
  const [allYears, setAllYears] = useState(false);
  const hiddenYears = watchYears.length - RECENT_YEARS;
  // never hide the active year
  const showAllYears =
    allYears || watchYears.findIndex((y) => y.year === query.watch_year) >= RECENT_YEARS;
  const visibleYears = showAllYears ? watchYears : watchYears.slice(0, RECENT_YEARS);
  const set = (patch: Partial<HistoryQuery>) => onChange({ ...query, ...patch });
  const hasFilters = !!(query.country || query.runtime_bucket || query.watch_year || query.rewatched);
  const reset = () =>
    set({ country: undefined, runtime_bucket: undefined, watch_year: undefined, rewatched: undefined });
  const shown = (n: number | undefined) => (showCounts && facets ? (n ?? 0) : undefined);

  const mainCountries = countries.filter((c) => c.count >= MIN_COUNTRY_CHIP_COUNT);
  const otherCodes = countries.filter((c) => c.count < MIN_COUNTRY_CHIP_COUNT).map((c) => c.code);
  const otherValue = otherCodes.join(",");
  // approximate (a film with two "other" countries counts twice); the filter
  // itself is an exact any-of server-side
  const otherCount = otherCodes.reduce((sum, c) => sum + (facets?.country[c] ?? 0), 0);

  return (
    <aside className="w-64 shrink-0 space-y-5 border-r border-border bg-bg-panel px-4 py-5">
      <div className="space-y-2">
        {hasFilters && (
          <button
            onClick={reset}
            className="flex w-full items-center justify-center gap-1.5 rounded-md border border-border py-1.5 text-xs text-ink-muted hover:text-ink"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            重置筛选
          </button>
        )}
        <button
          onClick={() => onToggleCounts(!showCounts)}
          className="flex w-full items-center justify-center gap-1.5 rounded-md border border-border py-1.5 text-xs text-ink-muted hover:text-ink"
        >
          {showCounts ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
          {showCounts ? "隐藏数量" : "显示数量"}
        </button>
      </div>

      <FilterGroup label="观看年份">
        {visibleYears.map(({ year }) => (
          <Chip
            key={year}
            active={query.watch_year === year}
            count={shown(facets?.watch_year[String(year)])}
            title="最近一次观看在这一年"
            onClick={() => set({ watch_year: query.watch_year === year ? undefined : year })}
          >
            {year}
          </Chip>
        ))}
        {hiddenYears > 0 && (
          <button
            type="button"
            onClick={() => setAllYears(!showAllYears)}
            className={cn(
              "flex items-center gap-0.5 px-1 text-xs text-ink-dim hover:text-ink",
              showAllYears && "basis-full"
            )}
          >
            {showAllYears ? (
              <>
                收起 <ChevronUp className="h-3.5 w-3.5" />
              </>
            ) : (
              <>
                更早 {hiddenYears} 年 <ChevronDown className="h-3.5 w-3.5" />
              </>
            )}
          </button>
        )}
      </FilterGroup>

      <FilterGroup label="观看次数">
        <Chip
          active={!!query.rewatched}
          count={shown(facets?.rewatched)}
          onClick={() => set({ rewatched: !query.rewatched || undefined })}
        >
          看过多次
        </Chip>
      </FilterGroup>

      <FilterGroup label="制作国家">
        {mainCountries.map((c) => (
          <Chip
            key={c.code}
            active={query.country === c.code}
            count={shown(facets?.country[c.code])}
            onClick={() => set({ country: query.country === c.code ? undefined : c.code })}
          >
            {countryFlagEmoji(c.code)} {c.code}
          </Chip>
        ))}
        {otherCodes.length > 0 && (
          <Chip
            active={query.country === otherValue}
            count={shown(otherCount)}
            onClick={() => set({ country: query.country === otherValue ? undefined : otherValue })}
          >
            其他
          </Chip>
        )}
      </FilterGroup>

      <FilterGroup label="片长">
        <RuntimeHistogram
          selected={query.runtime_bucket}
          counts={facets?.runtime}
          onSelect={(runtime_bucket) => set({ runtime_bucket })}
        />
      </FilterGroup>

      <div className="border-t border-border pt-3 text-xs text-ink-dim">共 {total} 部</div>
    </aside>
  );
}
