import { Link } from "react-router-dom";
import { Check, ExternalLink, Eye } from "lucide-react";

import { tmdbImage } from "../api/client";
import type { HistoryItem } from "../api/types";
import { cn, formatDuration, movieTitleLines } from "../lib/format";
import { CountryBadge, TechBadges } from "./MovieCard";

// Where a not-in-library card links: the detail page when the film is still
// indexed (file-less), otherwise the film's Trakt page (or TMDB as fallback).
function externalUrl(it: HistoryItem): string {
  if (it.trakt_slug) return `https://trakt.tv/movies/${it.trakt_slug}`;
  if (it.tmdb_id) return `https://www.themoviedb.org/movie/${it.tmdb_id}`;
  return "";
}

function formatWatchDate(unix: number): string {
  if (!unix) return "时间未知";
  const d = new Date(unix * 1000);
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  return `${d.getFullYear()}-${mm}-${dd}`;
}

// HistoryCard is a watched film on the history page. The two states are
// meant to read apart at a glance:
//   in library  - full-colour poster, solid card with an emerald ring and an
//                 "在库" badge, plus the usual tech badges; opens the detail page.
//   not in it   - the same full-colour poster (it must stay recognizable),
//                 but an unfilled card in a dashed outline, a hollow dashed
//                 "未收藏" badge and no tech badges; opens Trakt.
export function HistoryCard({ item, size = 160 }: { item: HistoryItem; size?: number }) {
  const owned = item.in_library;
  const poster = tmdbImage(item.poster_path, "w500");
  const { primary, secondary } = movieTitleLines(item);
  const ext = item.movie_id ? "" : externalUrl(item);

  const body = (
    <>
      <div className="relative aspect-[2/3] overflow-hidden bg-bg">
        {poster ? (
          <img
            src={poster}
            alt={primary}
            loading="lazy"
            className="h-full w-full object-cover transition duration-300 group-hover:scale-105"
          />
        ) : (
          <div
            className={cn(
              "flex h-full w-full items-center justify-center px-2 text-center text-xs",
              "text-ink-dim"
            )}
          >
            {primary}
            {item.year ? ` (${item.year})` : ""}
          </div>
        )}

        {owned && (
          <div className="absolute left-2 top-2">
            <TechBadges movie={{ ...item, has_files: true }} className="flex-col" />
          </div>
        )}
        <div className="absolute right-2 top-2">
          {owned ? (
            <span className="badge gap-0.5 bg-emerald-600/90 text-white shadow" title="资料库里有这部电影">
              <Check className="h-3 w-3" />
              在库
            </span>
          ) : item.movie_id ? (
            <span
              className="badge border border-dashed border-slate-300/70 bg-black/60 text-slate-100 backdrop-blur-sm"
              title="资料库里有条目，但没有文件"
            >
              无文件
            </span>
          ) : (
            <span
              className="badge border border-dashed border-slate-300/70 bg-black/60 text-slate-100 backdrop-blur-sm"
              title="看过，但资料库里没有"
            >
              未收藏
            </span>
          )}
        </div>
        {item.plays > 1 && (
          <div className="absolute bottom-2 right-2">
            <span
              className="badge gap-0.5 bg-black/70 text-ink"
              title={`看过 ${item.plays} 次`}
            >
              <Eye className="h-3 w-3" />
              {item.plays}
            </span>
          </div>
        )}
      </div>

      <div className="p-2.5">
        <div
          className={cn(
            "flex items-center gap-1 truncate font-medium",
            "text-ink",
            size < 140 ? "text-[11px]" : size < 220 ? "text-sm" : "text-base"
          )}
          title={primary}
        >
          <span className="truncate">{primary}</span>
          {ext && <ExternalLink className="h-3 w-3 shrink-0 text-ink-dim" />}
        </div>
        {secondary && (
          <div className="mt-0.5 truncate text-xs text-ink-dim" title={secondary}>
            {secondary}
          </div>
        )}
        <div className="mt-0.5 flex flex-wrap items-center gap-x-2 whitespace-nowrap text-xs text-ink-muted">
          {item.year ? <span>{item.year}</span> : null}
          {item.runtime > 0 && <span>{formatDuration(item.runtime * 60)}</span>}
          {item.vote_average > 0 && (
            <span className="text-amber-400">
              ★ {item.vote_average.toFixed(1)}
            </span>
          )}
          <CountryBadge movie={item} />
        </div>
        <div className="mt-1 text-[11px] text-ink-dim" title="最近一次观看">
          看过 · {formatWatchDate(item.last_watched_at)}
        </div>
      </div>
    </>
  );

  const cls = cn(
    "group block overflow-hidden rounded-lg transition",
    owned
      ? "bg-bg-card ring-1 ring-emerald-500/40 hover:bg-bg-hover hover:ring-emerald-400/70"
      : "border border-dashed border-slate-500/70 bg-transparent hover:border-slate-300 hover:bg-bg-card/60"
  );

  if (item.movie_id) {
    return (
      <Link to={`/movie/${item.movie_id}`} className={cls} style={{ maxWidth: size }}>
        {body}
      </Link>
    );
  }
  if (ext) {
    return (
      <a href={ext} target="_blank" rel="noreferrer" className={cls} style={{ maxWidth: size }} title="在 Trakt 上查看">
        {body}
      </a>
    );
  }
  return (
    <div className={cls} style={{ maxWidth: size }}>
      {body}
    </div>
  );
}
