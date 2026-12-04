import { api, LONG_TIMEOUT_MS, type ArchiveMode, type ArchiveSchedule, type ArchiveScheduleItem, type Job, type JobStatus, type TweetData } from "./api";
import { resolveTweetDisplay } from "./tweetDisplay";

export type PreviewKind = "bookmarks" | "likes" | "user_media" | "user_tweets";
export const previewKinds: PreviewKind[] = ["bookmarks", "likes", "user_media", "user_tweets"];

export interface PreviewPost extends TweetData {
  /** How many media of this post are already downloaded. */
  savedMedia: number;
  /** Whether the text of this post is already archived. */
  archived: boolean;
  /** Media downloaded before whose files are gone. */
  missingMedia?: number;
  /** Set when the last check of the whole list no longer found the post on X. */
  goneAt?: string;
  /** Set once the post was sent to download from this preview. */
  state?: PostState;
  stateError?: string;
  /** Media ID → download record of the copy stored on the server. */
  localMedia?: Record<string, number>;
  /** On the ignore list: later runs skip it. */
  ignored?: boolean;
  /** IDs of this post's media on the ignore list. */
  ignoredMedia?: string[];
}

export type PostState = "queued" | "downloading" | "done" | "failed" | "canceled";

export interface PreviewStatus {
  jobs: { id: number; status: JobStatus; message: string; total: number; done: number; failed: number }[];
  posts: { id: string; state: PostState; error?: string; savedMedia: number; missingMedia?: number; archived: boolean; localMedia?: Record<string, number> }[];
}

export interface PreviewProfile {
  id: string;
  screenName: string;
  name: string;
  avatarUrl: string;
  bannerUrl: string;
  description: string;
  location: string;
  website: string;
  joinedAt: string;
  posts: number;
  following: number;
  followers: number;
  media: number;
  protected: boolean;
}

export interface PreviewAccount {
  userId: string;
  screenName: string;
  name: string;
  avatarUrl: string;
  mediaCount: number;
  totalBytes: number;
  latestAt?: string;
  scheduled: boolean;
}

export const getPreviewAccounts = (signal?: AbortSignal) =>
  api<{ items: PreviewAccount[] }>("/api/preview/accounts", { signal, timeoutMs: LONG_TIMEOUT_MS }).then((page) => page.items);

/** How often a "new posts" schedule looks for something new unless told otherwise. */
export const defaultWatchMinutes = 15;
export const watchMinuteOptions = [5, 10, 15, 30, 60];
export const watchableKinds: string[] = ["user", "bookmarks", "likes"];
export const isWatchSchedule = (schedule: Pick<ArchiveSchedule, "items">) => schedule.items.some((item) => Boolean(item.watch));

export interface PreviewPage {
  id: string;
  items: PreviewPost[];
  complete: boolean;
  profile?: PreviewProfile;
  /** Items is the whole list rather than posts to add. */
  replace?: boolean;
  /** A saved list shown again: when it was last updated, what is new on top, and why the top could not be checked. */
  savedAt?: string;
  newCount?: number;
  refreshError?: string;
}

export const startPreview = (kind: PreviewKind, input: string) =>
  api<PreviewPage>("/api/preview", { method: "POST", body: JSON.stringify({ kind, input }), timeoutMs: LONG_TIMEOUT_MS });

export const loadMorePreview = (id: string) =>
  api<PreviewPage>(`/api/preview/${encodeURIComponent(id)}/more`, { method: "POST", timeoutMs: LONG_TIMEOUT_MS });

export const recheckPreview = (id: string) => api<void>(`/api/preview/${encodeURIComponent(id)}/recheck`, { method: "POST" });

export const downloadPreview = (id: string, tweetIds: string[], archiveMode: ArchiveMode) =>
  api<Job>(`/api/preview/${encodeURIComponent(id)}/download`, { method: "POST", body: JSON.stringify({ tweetIds, archiveMode }) });

export const getPreviewStatus = (id: string, signal?: AbortSignal) =>
  api<PreviewStatus>(`/api/preview/${encodeURIComponent(id)}/status`, { signal });

const activeStatuses: JobStatus[] = ["pending", "resolving", "downloading"];
export const isActiveJob = (job: { status: JobStatus }) => activeStatuses.includes(job.status);

/** Applies the latest download status to the listed posts. */
export function applyStatus(posts: PreviewPost[], status: PreviewStatus | undefined): PreviewPost[] {
  if (!status?.posts.length) return posts;
  const byId = new Map(status.posts.map((item) => [item.id, item]));
  return posts.map((post) => {
    const item = byId.get(post.id);
    return item ? { ...post, state: item.state, stateError: item.error, savedMedia: item.savedMedia, missingMedia: item.missingMedia ?? 0, archived: item.archived, localMedia: item.localMedia ?? post.localMedia } : post;
  });
}

export const addScheduleUser = (scheduleId: number, screenName: string, userId: string | undefined, item: Partial<ArchiveScheduleItem>) =>
  api<ArchiveSchedule>(`/api/archive-schedules/${scheduleId}/users`, {
    method: "POST",
    body: JSON.stringify({ screenName, userId: userId ?? "", item: { kind: "user", input: screenName, title: "", ...item } }),
  });

export const removeScheduleUser = (scheduleId: number, screenName: string, userId?: string) => {
  const params = new URLSearchParams({ screenName });
  if (userId) params.set("userId", userId);
  return api<ArchiveSchedule>(`/api/archive-schedules/${scheduleId}/users?${params}`, { method: "DELETE" });
};

/** Mirrors storage.NormalizeUserTarget: handle, @handle and profile URL compare equal. */
export function normalizeUserTarget(input: string) {
  return input
    .trim()
    .replace(/^.*?(?:x|twitter)\.com\//i, "")
    .replace(/[/?#].*$/, "")
    .replace(/^@/, "")
    .toLowerCase();
}

/** The schedules that already fetch this account. */
export function schedulesForUser(schedules: ArchiveSchedule[] | undefined, screenName: string, userId?: string) {
  const names = new Set([screenName, userId ?? ""].map(normalizeUserTarget).filter(Boolean));
  return (schedules ?? []).filter((schedule) => schedule.items.some((item) => item.kind === "user" && names.has(normalizeUserTarget(item.input))));
}

export type PreviewFilter = "all" | "photo" | "video" | "animated_gif" | "text";

export type PreviewStored = "all" | "new" | "saved" | "missing" | "busy" | "failed" | "gone";
export type PreviewSort = "list" | "newest" | "oldest" | "likes" | "views";

export interface PreviewView {
  type: PreviewFilter;
  author: string;
  stored: PreviewStored;
  hideReposts: boolean;
  /** Leaves out posts on the ignore list. */
  hideIgnored?: boolean;
  /** A post hideIgnored keeps anyway, such as the one open in the detail view. */
  keep?: string;
  /** Inclusive YYYY-MM-DD bounds on the posting date (UTC). */
  from?: string;
  to?: string;
  sort?: PreviewSort;
}

export const isRepost = (post: PreviewPost) => Boolean(post.retweetedTweetId);

/** A post counts as saved when everything it would download is already here. */
export const isSaved = (post: PreviewPost) => post.state === "done" || (post.media.length > 0 ? post.savedMedia >= post.media.length : post.archived);

export function matchesType(post: PreviewPost, type: PreviewFilter) {
  if (type === "all") return true;
  if (type === "text") return post.media.length === 0;
  return post.media.some((media) => media.type === type);
}

export const authorOf = (post: PreviewPost) => resolveTweetDisplay(post).tweet.author;

/** Downloaded before, but every file of it is gone. */
export const isMissing = (post: PreviewPost) => (post.missingMedia ?? 0) > 0 && post.savedMedia + (post.missingMedia ?? 0) >= post.media.length && post.state !== "done";

export function storedState(post: PreviewPost): Exclude<PreviewStored, "all" | "gone"> {
  if (post.state === "queued" || post.state === "downloading") return "busy";
  if (post.state === "failed" || post.state === "canceled") return "failed";
  if (isMissing(post) || ((post.missingMedia ?? 0) > 0 && !isSaved(post))) return "missing";
  return isSaved(post) ? "saved" : "new";
}

const postedDay = (post: PreviewPost) => (post.createdAt ?? "").slice(0, 10);

export function filterPosts(posts: PreviewPost[], view: PreviewView) {
  const kept = posts.filter(
    (post) =>
      matchesType(post, view.type) &&
      (!view.author || authorOf(post).screenName === view.author) &&
      (view.stored === "all" || (view.stored === "gone" ? Boolean(post.goneAt) : storedState(post) === view.stored)) &&
      !(view.hideReposts && isRepost(post)) &&
      !(view.hideIgnored && post.ignored && post.id !== view.keep) &&
      (!view.from || postedDay(post) >= view.from) &&
      (!view.to || postedDay(post) <= view.to),
  );
  const metric = (post: PreviewPost, key: "likes" | "views") => resolveTweetDisplay(post).tweet.metrics?.[key] ?? -1;
  switch (view.sort) {
    case "newest":
      return kept.sort((a, b) => b.createdAt.localeCompare(a.createdAt));
    case "oldest":
      return kept.sort((a, b) => a.createdAt.localeCompare(b.createdAt));
    case "likes":
    case "views":
      return kept.sort((a, b) => metric(b, view.sort as "likes") - metric(a, view.sort as "likes"));
    default:
      return kept; // The order X lists them in, for saved lists the order they were saved in.
  }
}

/** Applies the clicked state to every post between the last click and this one. */
export function selectRange(selected: ReadonlySet<string>, visible: PreviewPost[], from: string | null, to: string) {
  const next = new Set(selected);
  const value = !selected.has(to);
  const end = visible.findIndex((post) => post.id === to);
  const start = visible.findIndex((post) => post.id === from);
  const [low, high] = start < 0 ? [end, end] : [Math.min(start, end), Math.max(start, end)];
  for (const post of visible.slice(low, high + 1)) {
    if (value) next.add(post.id);
    else next.delete(post.id);
  }
  return next;
}

/** What a link shared from the X app (or pasted) points at. */
export type SharedLink =
  | { type: "post"; url: string; id: string; screenName: string }
  | { type: "list"; kind: PreviewKind; input: string };

// First path segments that are X pages rather than accounts.
const reservedPaths = new Set(["home", "explore", "notifications", "messages", "i", "settings", "search", "compose", "hashtag", "intent", "share", "login", "logout", "tos", "privacy", "jobs"]);

/** Finds the X link in shared text ("Look at this https://x.com/a/status/1?s=20") or a bare @handle. */
export function parseSharedLink(...texts: (string | null | undefined)[]): SharedLink | null {
  const text = texts.filter(Boolean).join(" ");
  const match = text.match(/(?:https?:\/\/)?(?:www\.|mobile\.)?(?:x|twitter)\.com\/[^\s"'<>]*/i);
  if (!match) {
    const handle = text.trim().match(/^@?([A-Za-z0-9_]{1,15})$/);
    return handle ? { type: "list", kind: "user_media", input: handle[1] } : null;
  }
  const url = new URL(/^https?:/i.test(match[0]) ? match[0] : `https://${match[0]}`);
  const parts = url.pathname.split("/").filter(Boolean);
  const status = parts.findIndex((part) => part === "status" || part === "statuses");
  if (status >= 0 && /^\d+$/.test(parts[status + 1] ?? "")) {
    const id = parts[status + 1];
    const screenName = status === 1 && !reservedPaths.has(parts[0].toLowerCase()) ? parts[0] : "";
    return { type: "post", id, screenName, url: `https://x.com/${screenName || "i/web"}/status/${id}` };
  }
  if (parts[0]?.toLowerCase() === "i" && parts[1] === "bookmarks") return { type: "list", kind: "bookmarks", input: "" };
  const handle = parts[0] ?? "";
  if (!/^[A-Za-z0-9_]{1,15}$/.test(handle) || reservedPaths.has(handle.toLowerCase())) return null;
  if (parts[1] === "likes") return { type: "list", kind: "likes", input: handle };
  return { type: "list", kind: parts[1] === "with_replies" ? "user_tweets" : "user_media", input: handle };
}
