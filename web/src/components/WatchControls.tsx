import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Eye, EyeOff, Pencil, X } from "lucide-react";

import { addWatch, deleteWatch, updateWatch } from "../api/client";
import type { MovieDetail, WatchPlay } from "../api/types";
import { cn } from "../lib/format";
import { formatWatch, invalidateWatches } from "../lib/watch";
import { FriendsIcon, LocationIcon, WatchDialog } from "./WatchDialog";

export function WatchControls({ movie }: { movie: MovieDetail }) {
  const qc = useQueryClient();
  const [addOpen, setAddOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [editing, setEditing] = useState<WatchPlay | null>(null);

  const delMut = useMutation({
    mutationFn: (wid: number | "latest") => deleteWatch(movie.id, wid),
    onSuccess: () => {
      setRemoveOpen(false);
      invalidateWatches(qc);
    },
  });

  const watches = movie.watches ?? [];
  const watched = movie.watched || watches.length > 0;

  return (
    <div className="flex flex-col items-end gap-2">
      <div className="flex flex-wrap items-center justify-end gap-2">
        {watched && (
          <span className="text-xs text-ink-muted">已看 {movie.watch_count || watches.length} 次</span>
        )}
        <button
          type="button"
          onClick={() => setAddOpen(true)}
          className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs text-ink-muted hover:border-accent hover:text-accent"
        >
          <Eye className="h-3.5 w-3.5" />
          标记已看
        </button>
        {watched && (
          <button
            type="button"
            onClick={() => setRemoveOpen(true)}
            className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-xs text-ink-muted hover:border-rose-700 hover:text-rose-300"
          >
            <EyeOff className="h-3.5 w-3.5" />
            取消已看
          </button>
        )}
      </div>

      {watches.length > 0 && (
        <ul className="max-h-40 w-full min-w-56 max-w-xs space-y-0.5 overflow-y-auto" aria-label="观看记录">
          {watches.map((p) => (
            <li key={p.id}>
              <button
                type="button"
                onClick={() => setEditing(p)}
                title="编辑这条观看记录"
                className="group flex w-full items-center gap-2 rounded px-2 py-1 text-left text-xs text-ink-muted hover:bg-bg-hover hover:text-ink"
              >
                <span className="shrink-0">{formatWatch(p, true)}</span>
                <LocationIcon location={p.location} theater={p.theater} screen={p.screen} seat={p.seat} />
                <FriendsIcon people={p.people} />
                {p.theater && <span className="truncate text-ink-dim">{p.theater}</span>}
                {(p.screen || p.seat) && (
                  <span className="shrink-0 text-ink-dim">{[p.screen, p.seat].filter(Boolean).join(" · ")}</span>
                )}
                <Pencil className="ml-auto h-3 w-3 shrink-0 text-ink-dim group-hover:text-accent" />
              </button>
            </li>
          ))}
        </ul>
      )}

      {addOpen && (
        <WatchDialog
          title="标记已看"
          releaseDate={movie.release_date}
          save={(input) => addWatch(movie.id, input)}
          onClose={() => setAddOpen(false)}
        />
      )}
      {editing && (
        <WatchDialog
          title="编辑观看记录"
          initial={editing}
          releaseDate={movie.release_date}
          save={(input) => updateWatch({ movie_id: movie.id }, editing.id, input)}
          onClose={() => setEditing(null)}
        />
      )}
      {removeOpen && (
        <RemoveWatchDialog
          watches={watches}
          busy={delMut.isPending}
          error={delMut.error ? String(delMut.error) : undefined}
          onCancel={() => setRemoveOpen(false)}
          onConfirm={(wid) => delMut.mutate(wid)}
        />
      )}
    </div>
  );
}

function RemoveWatchDialog({
  watches,
  busy,
  error,
  onCancel,
  onConfirm,
}: {
  watches: WatchPlay[];
  busy: boolean;
  error?: string;
  onCancel: () => void;
  onConfirm: (wid: number | "latest") => void;
}) {
  // Default to the most recent play (first in the newest-first list).
  const defaultKey = watches[0] ? String(watches[0].id) : "latest";
  const [selected, setSelected] = useState(defaultKey);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onCancel();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onCancel]);

  const submit = () => {
    if (selected === "latest" || selected === "0") {
      onConfirm("latest");
      return;
    }
    onConfirm(Number(selected));
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50"
      onClick={onCancel}
    >
      <div
        className="mx-4 w-full max-w-sm rounded-lg border border-border bg-bg-panel p-5 shadow-xl"
        onClick={(e) => e.stopPropagation()}
      >
        <h3 className="font-semibold text-ink">取消已看</h3>
        <p className="mt-1 text-sm text-ink-muted">
          {watches.length > 1
            ? "选择要移除的一次观看记录（默认最近一次）。"
            : "将移除这条观看记录。"}
        </p>
        {watches.length > 0 ? (
          <div className="mt-4 max-h-56 space-y-1.5 overflow-y-auto">
            {watches.map((p, i) => {
              const key = String(p.id);
              return (
                <label
                  key={`${p.id}-${p.watched_at}-${i}`}
                  className={cn(
                    "flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm",
                    selected === key
                      ? "border-accent bg-accent/10 text-accent"
                      : "border-border text-ink-muted hover:border-ink-dim"
                  )}
                >
                  <input
                    type="radio"
                    name="watch-play"
                    className="accent-accent"
                    checked={selected === key}
                    onChange={() => setSelected(key)}
                  />
                  <span className="flex-1">{formatWatch(p, true)}</span>
                  {i === 0 && <span className="text-[10px] text-ink-dim">最近</span>}
                </label>
              );
            })}
          </div>
        ) : (
          <p className="mt-4 text-sm text-ink-dim">将清除已看状态。</p>
        )}
        {error && <p className="mt-3 text-xs text-rose-300">{error}</p>}
        <div className="mt-5 flex justify-end gap-2">
          <button
            type="button"
            onClick={onCancel}
            className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-sm text-ink-muted hover:text-ink"
          >
            <X className="h-3.5 w-3.5" />
            取消
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={submit}
            className="rounded-md bg-rose-800 px-4 py-1.5 text-sm font-medium text-rose-50 hover:bg-rose-700 disabled:opacity-40"
          >
            移除
          </button>
        </div>
      </div>
    </div>
  );
}
