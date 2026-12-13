// Types mirroring the Go backend's JSON. Kept hand-written (no codegen) for
// simplicity — the surface is small and stable.

export interface Library {
  id: number;
  name: string;
  root_path: string;
  scan_interval: number;
  last_scan_at: number;
  created_at: number;
  updated_at: number;
}

export interface Movie {
  id: number;
  title: string;
  sort_title: string;
  year: number;
  release_date: string;
  runtime: number;
  synopsis: string;
  poster_path: string;
  backdrop_path: string;
  tmdb_id: number;
  imdb_id: string;
  vote_average: number;
  vote_count: number;
  collection_id: number;
  country: string;
  countries: string;
  original_language: string;
  original_title: string;
  title_en: string;
  title_zh: string;
  // Match state machine + audit fields, emitted by the backend on every movie
  // response. The console's data-health panel relies on them.
  match_status: string; // matched | pending | unmatched | manual
  fail_reason: string;
  created_at: number;
  updated_at: number;
}

// Genre attached to the movie detail response.
export interface Genre {
  id: number;
  name: string;
}

// A system movie collection (series / anthology), sourced from TMDB during
// scan. Listed under the "合集" tab.
export interface Collection {
  id: number;
  name: string;
  tmdb_id: number;
  poster_path: string;
  backdrop_path: string;
  overview: string;
  created_at: number;
  updated_at: number;
}

// A collection plus how many of its member movies are present in the library,
// and the total number of films in the TMDB collection. The grid badge renders
// "已有/总数 部"; total_parts is 0 when the collection was never refreshed
// against TMDB, in which case the UI falls back to "已有/已有".
export interface CollectionWithCount extends Collection {
  movie_count: number;
  total_parts: number;
}

// One member movie of a collection, cached from TMDB's /collection/{id} parts
// array (release order). local_movie_id is the row id of the matching local
// movie (joined on tmdb_id) when the film is in the library, or null when it
// is missing. The detail page interleaves owned and missing films in order.
export interface CollectionPart {
  id: number;
  collection_id: number;
  tmdb_id: number;
  title: string;
  original_title: string;
  release_date: string;
  poster_path: string;
  overview: string;
  vote_average: number;
  order: number;
  local_movie_id: number | null;
}

// How much of a viewing's date is known, and where it was watched.
export type WatchPrecision = "day" | "month" | "quarter" | "year" | "unknown";
export type WatchLocation = "" | "home" | "theater";

// One viewing of a film. id=0 is a viewing without a record of its own yet
// (a Trakt mark); editing it creates the record.
export interface WatchPlay {
  id: number;
  movie_id: number; // 0 = film not in the local index
  watched_at: number; // unix seconds; end of the period when imprecise, 0 = unknown
  has_time: boolean;
  precision: WatchPrecision;
  period: string; // "2023-06" | "2023-Q2" | "2023"; "" for day and unknown
  location: WatchLocation;
  theater: string;
  screen: string; // theater screen, "Screen 10"
  seat: string; // theater seat(s), "G-11"
  people: number; // people watching together, counting me: 1 = alone
  source: string; // manual | trakt | status
  created_at: number;
}

// The editable part of a WatchPlay. watched_at / has_time go with the day
// precision, period with month, quarter and year.
export interface WatchInput {
  precision: WatchPrecision;
  watched_at?: number;
  has_time?: boolean;
  period?: string;
  location: WatchLocation;
  theater: string;
  screen: string;
  seat: string;
  people: number;
}

// MovieDetail is the response shape of GET /api/movies/:id - a Movie plus the
// genres, watch summary, and history the detail page renders inline.
export interface MovieDetail extends Movie {
  genres: Genre[];
  watched: boolean;
  watch_count: number;
  last_watched_at: number;
  watches: WatchPlay[];
}

// Cast / crew returned by GET /api/movies/:id/cast.
export interface Person {
  id: number;
  name: string;
  tmdb_id: number;
  profile_path: string;
}
export interface Credit {
  movie_id: number;
  person_id: number;
  role: "cast" | "crew";
  job: string;
  character: string;
  order: number;
}
export interface CastResponse {
  cast: Credit[];
  crew: Credit[];
  people: Record<number, Person>;
}

export interface MovieListItem extends Movie {
  has_files: boolean;
  file_count: number;
  best_resolution: string;
  best_source: string;
  best_hdr: string;
  dolby_vision: boolean;
  watched: boolean;
  has_chi_subtitle: boolean;
  has_external_subtitle: boolean;
}

export interface MovieFile {
  id: number;
  movie_id: number;
  library_id: number;
  library_name: string;
  dir_path: string;
  file_name: string;
  is_disc: boolean;
  file_size: number;
  file_modified: number;
  release_group: string;
  edition: string;
  source: string;
  resolution: string;
  video_codec: string;
  audio_codec: string;
  audio_channels: string;
  hdr: string;
  dolby_vision: boolean;
  bit_depth: number;
  audio_count: number;
  language: string;
  is_collection: boolean;
  raw_name: string;
  duration_sec: number;
  video_bitrate: number;
  frame_rate: number;
  width: number;
  height: number;
  container: string;
  nfo_path: string;
  scanned_at: number;
}

export interface AudioTrack {
  id: number;
  movie_file_id: number;
  language: string;
  codec: string;
  channels: number;
  title: string;
  is_default: boolean;
  is_lossless: boolean;
  order: number;
}

export interface Subtitle {
  id: number;
  movie_file_id: number;
  file_path: string;
  language: string;
  format: string;
  is_embedded: boolean;
  is_default: boolean;
  order: number;
  file_size: number;
}

export interface MovieFileDetail extends MovieFile {
  audio_tracks: AudioTrack[];
  subtitles: Subtitle[];
}

export interface MovieListResponse {
  items: MovieListItem[];
  total: number;
  limit: number;
  offset: number;
}

// One row of GET /countries: an ISO production-country code and how many
// movies in the whole library carry it, unfiltered.
export interface CountryCount {
  code: string;
  count: number;
}

// Result of GET /movies/facets: for the currently active filters, how many
// movies would match if each chip were (additionally) selected.
export interface MovieFacets {
  resolution: Record<string, number>;
  source: Record<string, number>;
  video_codec: Record<string, number>;
  hdr: Record<string, number>;
  dolby_vision: number;
  country: Record<string, number>;
  subtitle_lang: Record<string, number>;
  external_subtitle: number;
  no_chi_subtitle: number;
  watched: Record<string, number>;
  // Data-health buckets. "unmatched" is the union of no_files + no_tmdb, so
  // its count is not the sum of the two.
  match_issue: Record<string, number>;
  // Match state machine counts (matched/pending/unmatched/manual).
  match_status: Record<string, number>;
  // Runtime histogram bands: "0-1" | "1-2" | "2-3" | "3-inf".
  runtime: Record<string, number>;
}

// Query params for the movies list. Empty values are omitted.
export interface MovieQuery {
  q?: string;
  genre?: string;
  year_from?: number;
  year_to?: number;
  // Runtime histogram band: "0-1" | "1-2" | "2-3" | "3-inf".
  runtime_bucket?: string;
  resolution?: string;
  source?: string;
  codec?: string;
  hdr?: string;
  dolby_vision?: boolean;
  collection?: number;
  watched?: string;
  country?: string;
  subtitle_lang?: string;
  external_subtitle?: boolean;
  no_chi_subtitle?: boolean;
  // Data-health filter: "unmatched" | "no_files" | "no_tmdb" | "multi_version".
  match_issue?: string;
  // Match state machine: "matched" | "pending" | "unmatched" | "manual".
  match_status?: string;
  sort?: string;
  desc?: boolean;
  limit?: number;
  offset?: number;
}

// ----- SQL console -----

export interface TableColumn {
  cid: number;
  name: string;
  type: string;
  notnull: number;
  pk: number;
}

export interface TableInfo {
  name: string;
  columns: TableColumn[];
}

export interface SqlResult {
  columns: string[];
  rows: unknown[][];
  rows_affected: number;
  last_insert_id?: number;
  duration_ms: number;
}

// ----- manual matching & rename -----

// One scored TMDB search result, as returned by the candidates endpoint and
// stored on pending movie rows.
export interface MatchCandidate {
  tmdb_id: number;
  title: string;
  original_title: string;
  year: number;
  poster_path: string;
  overview: string;
  score: number;
  year_diff: number;
}

export interface CandidatesResponse {
  candidates: MatchCandidate[];
}

// One filesystem rename computed server-side: from -> to, both absolute
// server paths (display only - the client never sends paths back).
export interface RenameMove {
  from: string;
  to: string;
  kind: "video" | "subtitle" | "nfo" | "other";
}

export interface RenamePlan {
  dir_old: string;
  dir_new: string;
  moves: RenameMove[];
}

// Per-release rename preview attached to a successful manual match.
export interface RenamePreview {
  movie_file_id: number;
  plan: RenamePlan;
}

export interface MatchResponse {
  movie_id: number;
  tmdb_id: number;
  status: string;
  merged_into?: number;
  files_moved?: number;
  rename_preview?: RenamePreview[];
}

export interface RenameResponse {
  changed: boolean;
  dry_run?: boolean;
  plan: RenamePlan;
  dir_old?: string;
  dir_new?: string;
}

// ----- subtitle upload -----

// One uploaded subtitle as confirmed by the user: the file (already staged by
// the browser) and the language they picked for it.
export interface SubtitleUploadItem {
  filename: string;
  lang: string; // display name; the backend resolves ISO 639-2
  size: number;
}

export interface SubtitleUploadResult {
  original_name: string;
  final_name: string;
  lang: string;
  size: number;
}

// ----- watch history (观看历史) -----

// One watched film on the history page. movie_id 0 = not in the local index
// at all (known only from Trakt); in_library = at least one file on disk.
export interface HistoryItem {
  key: string;
  movie_id: number;
  in_library: boolean;
  trakt_id: number;
  trakt_slug: string;
  tmdb_id: number;
  imdb_id: string;
  title: string;
  original_title: string;
  title_en: string;
  title_zh: string;
  original_language: string;
  year: number;
  runtime: number;
  poster_path: string;
  vote_average: number;
  country: string;
  countries: string;
  last_watched_at: number; // unix seconds, 0 = unknown
  watch_year: number; // calendar year of the latest viewing, 0 = unknown
  last_watch: WatchPlay; // the latest viewing
  plays: number;
  in_theater: boolean; // any viewing in a theater
  at_home: boolean; // any viewing not in a theater (home or not recorded)
  with_friends: boolean; // any viewing with more than one person
  file_count: number;
  best_resolution: string;
  best_hdr: string;
  dolby_vision: boolean;
  has_chi_subtitle: boolean;
}

export type HistorySort = "last_watched" | "title" | "year" | "vote_average" | "runtime" | "plays";
export type HistoryScope = "all" | "library" | "missing";
// where any of a film's viewings happened; "" = no filter
export type HistoryLocation = "" | "theater" | "home";

export interface HistoryQuery {
  sort: HistorySort;
  desc: boolean;
  scope: HistoryScope;
  location?: HistoryLocation;
  q?: string;
  country?: string; // comma-separated ISO codes, any-of
  runtime_bucket?: string; // "0-1" | "1-2" | "2-3" | "3-inf"
  watch_year?: number;
  rewatched?: boolean;
}

// Per-chip counts: how many films a chip would show given the other filters.
export interface HistoryFacets {
  scope: Record<HistoryScope, number>;
  location: Record<"all" | "theater" | "home", number>;
  country: Record<string, number>;
  runtime: Record<string, number>;
  watch_year: Record<string, number>;
  rewatched: number;
}

export interface HistoryResponse {
  items: HistoryItem[];
  total: number;
  facets: HistoryFacets;
  countries: CountryCount[]; // unfiltered, most films first
  watch_years: Array<{ year: number; count: number }>; // unfiltered, newest first
}
