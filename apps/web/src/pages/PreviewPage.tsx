import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { skipToken, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, ArrowLeft, Ban, Check, CheckCircle2, ChevronLeft, ChevronRight, Clock, Download, ExternalLink, Eye, FileText, Film, Image as ImageIcon, Images, Loader2, Search, Trash2, Undo2, XCircle } from "lucide-react";
import Button from "@douyinfe/semi-ui/lib/es/button";
import { IgnoredList, ignoredKey } from "../components/preview/IgnoredList";
import { PreviewAccounts, PreviewProfileCard, previewAccountsKey } from "../components/preview/PreviewAccounts";
import { SharedPost, type SharedPostLink } from "../components/preview/SharedPost";
import { AuthorMenu } from "../components/tweets/AuthorMenu";
import { TweetText } from "../components/tweets/TweetCard";
import { formatDateTime, getErrorMessage } from "../components/common/CommonUI";
import { Checkbox, Input, Select } from "../components/semi/controls";
import { Tag } from "../components/semi/data";
import { Alert, Empty, ListSkeleton, Progress } from "../components/semi/feedback";
import { MediaModal, Modal, Popconfirm } from "../components/semi/overlays";
import { toast } from "../components/semi/toast";
import { ApiError, ignorePost, unignore, type ArchiveMode, type Media } from "../lib/api";
import { localizeBackend } from "../lib/backendText";
import { cn } from "../lib/cn";
import { t, useTranslation } from "../lib/i18n";
import {
  applyStatus,
  authorOf,
  downloadPreview,
  filterPosts,
  getPreviewStatus,
  isActiveJob,
  isRepost,
  isSaved,
  isMissing,
  storedState,
  type PreviewSort,
  type PreviewStored,
  loadMorePreview,
  recheckPreview,
  matchesType,
  parseSharedLink,
  previewKinds,
  selectRange,
  startPreview,
  type PreviewFilter,
  type PreviewKind,
  type PreviewPost,
  type PreviewProfile,
  type PreviewStatus,
} from "../lib/postPreview";
import { resolveTweetDisplay, smallTwimgUrl } from "../lib/tweetDisplay";
import { invalidateWorkbenchQueries } from "../lib/useDashboardEvents";

/** Whether ignored posts are hidden; kept across visits, on unless turned off. */
const hideIgnoredKey = "preview.hideIgnored";

interface PreviewState {
  id: string;
  kind: PreviewKind;
  input: string;
  posts: PreviewPost[];
  complete: boolean;
  selected: string[];
  profile?: PreviewProfile;
  /** Set while every page is being loaded; kept in the cache so it survives leaving the page. */
  loadingAll?: boolean;
  /** Why loading every page stopped early. */
  loadAllError?: string;
  /** Set for a saved list shown again. */
  savedAt?: string;
  newCount?: number;
  refreshError?: string;
  /** Set while the whole list is walked again. */
  rechecking?: boolean;
}

const previewStateKey = ["post-preview"] as const;
const previewStatusKey = ["post-preview-status"] as const;
// X allows a few hundred timeline requests per window; a short pause keeps a long list
// from using them up at once.
const loadAllPause = 1200;
const stopLoading = new Set<string>();
const storedFilters: PreviewStored[] = ["all", "new", "saved", "missing", "busy", "failed", "gone"];
const previewSorts: PreviewSort[] = ["list", "newest", "oldest", "likes", "views"];
type TileSize = "s" | "m" | "l";
const tileSizes: TileSize[] = ["s", "m", "l"];
const tileSizeKey = "open-xdownload-preview-size";
function readTileSize(): TileSize {
  try {
    const value = localStorage.getItem(tileSizeKey);
    return value === "s" || value === "l" ? value : "m";
  } catch {
    return "m";
  }
}
function saveTileSize(value: TileSize) {
  try {
    localStorage.setItem(tileSizeKey, value);
  } catch {
    // The size still applies for this visit.
  }
}
const typeFilters: PreviewFilter[] = ["all", "photo", "video", "animated_gif", "text"];
const needsInput = (kind: PreviewKind) => kind === "user_media" || kind === "user_tweets";

// What the address asks for: a list (?kind=&input=), or a link shared from the X app
// (the installed app's share target sends ?shared_url=&shared_text=&shared_title=).
function readRequest(): { request: { kind: PreviewKind; input: string } | null; post: SharedPostLink | null } {
  const params = new URLSearchParams(window.location.search);
  if (["shared_url", "shared_text", "shared_title"].some((name) => params.has(name))) {
    const shared = parseSharedLink(params.get("shared_url"), params.get("shared_text"), params.get("shared_title"));
    const request = shared?.type === "list" ? { kind: shared.kind, input: shared.input } : null;
    window.history.replaceState(null, "", request ? `/preview?${new URLSearchParams({ kind: request.kind, ...(request.input ? { input: request.input } : {}) })}` : "/preview");
    sharedLaunch = shared?.type === "post" ? shared : null;
    return { request, post: sharedLaunch };
  }
  const kind = params.get("kind") as PreviewKind;
  return { request: previewKinds.includes(kind) ? { kind, input: params.get("input") ?? "" } : null, post: sharedLaunch };
}

// The page can mount again while the app signs in (a launch from another app comes without
// the session cookie), after the first mount already cleaned the URL: the shared post is
// kept here until it is closed.
let sharedLaunch: SharedPostLink | null = null;

/** The highest quality MP4: browsers cannot play the HLS playlists X also lists. */
function playableUrl(media: Media) {
  if (/\.mp4(\?|$)/i.test(media.bestUrl)) return media.bestUrl;
  const mp4 = (media.variants ?? []).filter((variant) => variant.contentType === "video/mp4" || /\.mp4(\?|$)/i.test(variant.url));
  mp4.sort((a, b) => (b.bitrate ?? 0) - (a.bitrate ?? 0));
  return mp4[0]?.url || media.bestUrl || media.url;
}

const thumbnailOf = (media?: Media) => smallTwimgUrl(media?.previewUrl || media?.url);

/** The download record of the copy of this media stored on the server, or 0. */
const localOf = (post: PreviewPost, media?: Media) => (media?.id ? post.localMedia?.[media.id] ?? 0 : 0);
const localFile = (id: number, part: "file" | "thumbnail" | "preview") => `/api/library/downloads/${id}/${part}`;

export function PreviewPage({ offlineThumbnails = false }: { offlineThumbnails?: boolean }) {
  const { i18n } = useTranslation();
  const client = useQueryClient();
  const opened = useMemo(readRequest, []);
  const request = opened.request;
  const [sharedPost, setSharedPostState] = useState<SharedPostLink | null>(opened.post);
  const setSharedPost = useCallback((post: SharedPostLink | null) => {
    sharedLaunch = post;
    setSharedPostState(post);
  }, []);
  // Kept in the query cache so a visit to another page does not lose the list.
  const { data: state } = useQuery<PreviewState>({ queryKey: previewStateKey, queryFn: skipToken, gcTime: Infinity, staleTime: Infinity });
  const setState = useCallback(
    (update: (current: PreviewState | undefined) => PreviewState | undefined) => client.setQueryData<PreviewState>(previewStateKey, update),
    [client],
  );

  const [kind, setKind] = useState<PreviewKind>(request?.kind ?? state?.kind ?? "user_media");
  const [input, setInput] = useState(request?.input ?? state?.input ?? "");
  const [home, setHome] = useState(!state && !request);
  const [type, setType] = useState<PreviewFilter>("all");
  const [author, setAuthor] = useState("");
  const [stored, setStored] = useState<PreviewStored>("all");
  const [sort, setSort] = useState<PreviewSort>("list");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [size, setSize] = useState<TileSize>(readTileSize);
  const [hideReposts, setHideReposts] = useState(false);
  const [hideIgnored, setHideIgnored] = useState(() => localStorage.getItem(hideIgnoredKey) !== "0");
  const [mode, setMode] = useState<ArchiveMode>("both");
  const [detailId, setDetailId] = useState<string | null>(null);
  const lastClicked = useRef<string | null>(null);

  const start = useMutation({
    mutationFn: (next: { kind: PreviewKind; input: string }) => startPreview(next.kind, next.input),
    onSuccess: (page, next) => {
      lastClicked.current = null;
      setAuthor("");
      setType("all");
      setState((current) => ({ id: page.id, kind: next.kind, input: next.input, posts: page.items, complete: page.complete, selected: current?.id === page.id ? current.selected : [], profile: page.profile, savedAt: page.savedAt, newCount: page.newCount, refreshError: page.refreshError }));
      setHome(false);
    },
  });
  const more = useMutation({
    mutationFn: (id: string) => loadMorePreview(id),
    onSuccess: (page, id) =>
      setState((current) => (current?.id === id ? { ...current, posts: page.replace ? page.items : [...current.posts, ...page.items], complete: page.complete, rechecking: page.complete ? false : current.rechecking } : current)),
  });
  // Loads page after page until the list ends, the user stops, or X says to wait.
  const loadAll = useCallback(
    async (id: string) => {
      const update = (change: Partial<PreviewState>) => setState((current) => (current?.id === id ? { ...current, ...change } : current));
      stopLoading.delete(id);
      update({ loadingAll: true, loadAllError: undefined });
      try {
        for (;;) {
          const current = client.getQueryData<PreviewState>(previewStateKey);
          if (current?.id !== id || current.complete || stopLoading.has(id)) break;
          const page = await loadMorePreview(id);
          setState((latest) => (latest?.id === id ? { ...latest, posts: page.replace ? page.items : [...latest.posts, ...page.items], complete: page.complete, rechecking: page.complete ? false : latest.rechecking } : latest));
          if (page.complete || stopLoading.has(id)) break;
          await new Promise((resolve) => setTimeout(resolve, loadAllPause));
        }
      } catch (failure) {
        update({ loadAllError: failure instanceof ApiError && failure.status === 429 ? t("preview.loadAllLimited") : getErrorMessage(failure) });
      } finally {
        stopLoading.delete(id);
        update({ loadingAll: false });
      }
    },
    [client, setState],
  );

  // Walks the whole saved list again. Posts no longer on X stay, marked, with their files.
  const recheck = useCallback(
    async (id: string) => {
      if (!window.confirm(t("preview.recheckConfirm"))) return;
      try {
        await recheckPreview(id);
      } catch (failure) {
        setState((current) => (current?.id === id ? { ...current, loadAllError: getErrorMessage(failure) } : current));
        return;
      }
      setState((current) => (current?.id === id ? { ...current, complete: false, rechecking: true } : current));
      await loadAll(id);
    },
    [loadAll, setState],
  );

  const download = useMutation({
    mutationFn: (next: { id: string; ids: string[] }) => downloadPreview(next.id, next.ids, mode),
    onSuccess: (job, next) => {
      const done = new Set(next.ids);
      setState((current) => (current?.id === next.id ? { ...current, selected: current.selected.filter((id) => !done.has(id)) } : current));
      void client.invalidateQueries({ queryKey: [...previewStatusKey, next.id] });
      void client.invalidateQueries({ queryKey: previewAccountsKey });
      void invalidateWorkbenchQueries(client);
      toast.success({ message: t("preview.queued", { value0: next.ids.length }), description: `#JOB-${job.id}` });
    },
  });

  // A link such as the one in the account card opens its preview right away.
  const requested = useRef(false);
  useEffect(() => {
    if (requested.current || !request || (needsInput(request.kind) && !request.input.trim())) return;
    requested.current = true;
    if (state?.kind === request.kind && state.input === request.input) return;
    start.mutate(request);
  }, [request, start, state]);

  // Follows the downloads started here, also after coming back from another page.
  const status = useQuery({
    queryKey: [...previewStatusKey, state?.id],
    queryFn: ({ signal }) => getPreviewStatus(state!.id, signal),
    enabled: Boolean(state),
    retry: false,
    staleTime: 0,
    gcTime: Infinity,
    refetchOnWindowFocus: true,
    refetchInterval: (query) => (!query.state.error && query.state.data?.jobs.some(isActiveJob) ? 1500 : false),
  });

  const posts = useMemo(() => applyStatus(state?.posts ?? [], status.data), [state?.posts, status.data]);
  const markIgnored = useCallback((id: string, change: { ignored: boolean; removed?: boolean }) => {
    setState((current) => current && {
      ...current,
      posts: current.posts.map((post) => post.id !== id ? post : change.removed ? { ...post, ignored: change.ignored, savedMedia: 0, missingMedia: 0, archived: false, localMedia: undefined } : { ...post, ignored: change.ignored }),
      selected: change.ignored ? current.selected.filter((item) => item !== id) : current.selected,
    });
    if (change.removed) void client.invalidateQueries({ queryKey: previewAccountsKey });
  }, [client, setState]);
  const [ignoredOpen, setIgnoredOpen] = useState(false);
  // Ignores the checked posts, one request each; with remove it also deletes what was saved.
  const ignoreSelected = useMutation({
    mutationFn: async (next: { posts: PreviewPost[]; remove: boolean }) => {
      let deletedFiles = 0;
      const done: string[] = [];
      for (const post of next.posts) {
        const shown = resolveTweetDisplay(post).tweet;
        const first = (post.media.length > 0 ? post.media : shown.media)[0];
        const result = await ignorePost({ tweetId: post.id, authorId: shown.author.id, screenName: shown.author.screenName, text: shown.text, previewUrl: first?.previewUrl || first?.url }, next.remove);
        deletedFiles += result.deletedFiles ?? 0;
        done.push(post.id);
      }
      return { done, deletedFiles };
    },
    onSuccess: ({ done, deletedFiles }, next) => {
      for (const id of done) markIgnored(id, { ignored: true, removed: next.remove });
      void client.invalidateQueries({ queryKey: ignoredKey });
      toast.success({
        message: t(next.remove ? "preview.removedIgnoredMany" : "preview.ignoredMany", { value0: done.length }),
        description: deletedFiles ? t("同时移除了 {{value0}} 个本地文件", { value0: deletedFiles }) : undefined,
      });
    },
    onError: (failure) => toast.error({ message: t("preview.ignoreFailed"), description: localizeBackend(getErrorMessage(failure)) }),
  });
  const selected = useMemo(() => new Set(state?.selected ?? []), [state?.selected]);
  // The post open in the detail view stays while it is open, even once it is ignored.
  const visible = useMemo(
    () => filterPosts(posts, { type, author, stored, hideReposts, hideIgnored, keep: detailId ?? undefined, from, to, sort }),
    [posts, type, author, stored, hideReposts, hideIgnored, detailId, from, to, sort],
  );
  const ignoredCount = useMemo(() => posts.filter((post) => post.ignored).length, [posts]);
  const authors = useMemo(() => {
    const names = new Map<string, string>();
    for (const post of posts) {
      const { screenName, name } = authorOf(post);
      names.set(screenName, name ? `${name} (@${screenName})` : `@${screenName}`);
    }
    return [...names].map(([value, label]) => ({ value, label })).sort((a, b) => a.label.localeCompare(b.label));
  }, [posts]);
  const setSelected = useCallback(
    (update: (current: Set<string>) => Iterable<string>) => setState((current) => current && { ...current, selected: [...update(new Set(current.selected))] }),
    [setState],
  );
  const toggle = useCallback(
    (id: string, range: boolean) => {
      const from = range ? lastClicked.current : null;
      lastClicked.current = id;
      setSelected((current) => selectRange(current, visible, from, id));
    },
    [setSelected, visible],
  );

  const openPreview = (nextKind: PreviewKind, nextInput: string) => {
    if (selected.size > 0 && !window.confirm(t("preview.discardSelection", { value0: selected.size }))) return;
    setKind(nextKind);
    setInput(nextInput);
    setHome(false);
    window.history.replaceState(null, "", `/preview?${new URLSearchParams({ kind: nextKind, ...(nextInput ? { input: nextInput } : {}) })}`);
    start.mutate({ kind: nextKind, input: nextInput });
  };
  const goHome = () => {
    start.reset();
    more.reset();
    setHome(true);
    window.history.replaceState(null, "", "/preview");
  };

  // Escape with a post open in the viewer closes the viewer, not the whole preview.
  const closeSession = () => (detailId ? setDetailId(null) : goHome());

  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    // A pasted X link (the way in on phones that cannot share to the app) opens what it points at.
    const link = /(?:x|twitter)\.com\//i.test(input) ? parseSharedLink(input) : null;
    if (link?.type === "post") {
      setSharedPost(link);
      setInput("");
      return;
    }
    if (link) {
      setInput(link.input);
      openPreview(link.kind, link.input);
      return;
    }
    const next = { kind, input: input.trim() };
    if (needsInput(kind) && !next.input) return;
    openPreview(next.kind, next.input);
  };

  const shownKind = start.variables?.kind ?? state?.kind ?? kind;
  const shownInput = start.variables?.input ?? state?.input ?? "";
  const kindLabel = t(shownKind === "likes" && !shownInput ? "preview.myLikes" : `preview.kind.${shownKind}`);
  const sessionTitle = !shownInput ? kindLabel : shownKind === "user_media" ? `@${shownInput.replace(/^@/, "")}` : `${kindLabel} · @${shownInput.replace(/^@/, "")}`;
  const detailIndex = visible.findIndex((post) => post.id === detailId);
  const error = start.error ?? more.error ?? download.error;
  const hiddenSelected = selected.size - visible.filter((post) => selected.has(post.id)).length;

  return (
    <div className="flex flex-col gap-4" lang={i18n.language}>
      <div className="preview-heading">
        <h1 className="page-title">{t("preview.title")}</h1>
        {home && state && (
          <Button type="tertiary" onClick={() => setHome(false)}>
            {t("preview.resume", { value0: state.posts.length })}
          </Button>
        )}
      </div>

      <form className="preview-source" onSubmit={submit}>
        <Select
          ariaLabel={t("preview.source")}
          value={kind}
          onChange={(value) => setKind(value as PreviewKind)}
          options={previewKinds.map((value) => ({ value, label: t(`preview.kind.${value}`) }))}
        />
        {kind !== "bookmarks" && (
          <Input
            containerClassName="preview-input"
            aria-label={t("preview.user")}
            placeholder={needsInput(kind) ? t("preview.userPlaceholder") : t("preview.likesPlaceholder")}
            value={input}
            onChange={(event) => setInput(event.target.value)}
          />
        )}
        <Button htmlType="submit" type="primary" theme="solid" icon={<Search size={16} />} loading={start.isPending} disabled={start.isPending || (needsInput(kind) && !input.trim())}>
          {t("preview.fetch")}
        </Button>
      </form>

      {sharedPost && (
        <SharedPost
          post={sharedPost}
          onClose={() => setSharedPost(null)}
          onPreview={(screenName) => {
            setSharedPost(null);
            openPreview("user_media", screenName);
          }}
        />
      )}

      <PreviewAccounts onOpen={openPreview} />

      {/* A preview opens over the account list, so closing it returns to the list as it was. */}
      <Modal open={!home} onClose={closeSession} title={sessionTitle} width="min(98vw, 1600px)" className="preview-session-modal" bodyClassName="flex flex-col gap-4">
        <div>
          <Button type="tertiary" theme="borderless" icon={<ArrowLeft size={18} />} onClick={goHome}>
            {t("preview.backToAccounts")}
          </Button>
        </div>
          {error && (
            <Alert
              type="error"
              message={t("preview.failed")}
              description={
                <>
                  {getErrorMessage(error)}
                  {start.isError && needsInput(start.variables?.kind ?? kind) && (
                    <a className="ml-2 text-brand-600" href={`/gallery?user=${encodeURIComponent((start.variables?.input ?? input).replace(/^@/, ""))}`}>
                      {t("preview.openStored")}
                    </a>
                  )}
                </>
              }
            />
          )}

          {start.isPending ? (
            <ListSkeleton rows={4} />
          ) : start.isError ? null : !state ? (
            <Empty description={t("preview.empty")} />
          ) : (
            <>
              {state.savedAt && (
                <div className="preview-saved" role="note">
                  <span>
                    {t("preview.savedList", { time: formatDateTime(state.savedAt) })}
                    {state.newCount ? ` · ${t("preview.newOnTop", { value0: state.newCount })}` : ""}
                    {state.rechecking ? ` · ${t("preview.rechecking")}` : ""}
                  </span>
                  {state.refreshError && <span className="text-danger">{t("preview.refreshFailed", { reason: state.refreshError })}</span>}
                  {!state.loadingAll && (
                    <Button size="small" type="tertiary" onClick={() => void recheck(state.id)}>
                      {t("preview.recheck")}
                    </Button>
                  )}
                </div>
              )}
              {state.profile && <PreviewProfileCard profile={state.profile} offline={offlineThumbnails} />}
              <div className="preview-toolbar">
                <div className="preview-types" role="group" aria-label={t("preview.types")}>
                  {typeFilters.map((value) => (
                    <Button key={value} size="small" theme={type === value ? "solid" : "light"} type={type === value ? "primary" : "tertiary"} aria-pressed={type === value} onClick={() => setType(value)}>
                      {t(`preview.type.${value}`)} {posts.filter((post) => matchesType(post, value)).length}
                    </Button>
                  ))}
                </div>
                <Select ariaLabel={t("archive.author")} value={author} onChange={setAuthor} options={[{ value: "", label: t("preview.allAuthors") }, ...authors]} />
                <Select
                  ariaLabel={t("preview.stored")}
                  value={stored}
                  onChange={(value) => setStored(value as PreviewStored)}
                  options={storedFilters.map((value) => ({ value, label: `${t(`preview.stored.${value}`)}${value === "all" ? "" : ` ${posts.filter((post) => (value === "gone" ? Boolean(post.goneAt) : storedState(post) === value)).length}`}` }))}
                />
                <Select
                  ariaLabel={t("preview.sort")}
                  value={sort}
                  onChange={(value) => setSort(value as PreviewSort)}
                  options={previewSorts.map((value) => ({ value, label: t(`preview.sort.${value}`) }))}
                />
                <span className="preview-dates">
                  <input type="date" aria-label={t("preview.from")} value={from} max={to || undefined} onChange={(event) => setFrom(event.target.value)} />
                  <span aria-hidden="true">–</span>
                  <input type="date" aria-label={t("preview.to")} value={to} min={from || undefined} onChange={(event) => setTo(event.target.value)} />
                </span>
                <span className="preview-sizes" role="group" aria-label={t("preview.size")}>
                  {tileSizes.map((value) => (
                    <Button key={value} size="small" theme={size === value ? "solid" : "light"} type={size === value ? "primary" : "tertiary"} aria-pressed={size === value} onClick={() => { setSize(value); saveTileSize(value); }}>
                      {t(`preview.size.${value}`)}
                    </Button>
                  ))}
                </span>
                <Checkbox checked={hideReposts} onChange={setHideReposts} label={t("preview.hideReposts")} />
                <Checkbox
                  checked={hideIgnored}
                  onChange={(value) => { setHideIgnored(value); localStorage.setItem(hideIgnoredKey, value ? "1" : "0"); }}
                  label={t("preview.hideIgnored", { value0: ignoredCount })}
                />
              </div>

              <div className="preview-actions">
                <span className="text-sm text-fg-muted" role="status">
                  {t("preview.count", { value0: visible.length, value1: posts.length })}
                  {hiddenSelected > 0 && ` · ${t("preview.hiddenSelected", { value0: hiddenSelected })}`}
                  {!state.complete && !state.loadingAll && (
                    <Button className="ml-2" size="small" type="primary" theme="borderless" disabled={more.isPending} onClick={() => void loadAll(state.id)}>
                      {t("preview.loadAll")}
                    </Button>
                  )}
                  {state.loadingAll && (
                    <Button className="ml-2" size="small" type="tertiary" theme="borderless" onClick={() => stopLoading.add(state.id)}>
                      {t("preview.stopLoading")}
                    </Button>
                  )}
                </span>
                <span className="preview-action-buttons">
                  <Button size="small" type="tertiary" disabled={visible.length === 0} onClick={() => setSelected((current) => [...current, ...visible.map((post) => post.id)])}>
                    {t("preview.selectLoaded", { value0: visible.length })}
                  </Button>
                  <Button size="small" type="tertiary" disabled={selected.size === 0} onClick={() => setSelected(() => [])}>
                    {t("preview.clear")}
                  </Button>
                  <Button
                    size="small"
                    icon={<Ban size={14} />}
                    loading={ignoreSelected.isPending && !ignoreSelected.variables?.remove}
                    disabled={selected.size === 0 || ignoreSelected.isPending}
                    onClick={() => ignoreSelected.mutate({ posts: posts.filter((post) => selected.has(post.id)), remove: false })}
                  >
                    {t("preview.ignoreSelected", { value0: selected.size })}
                  </Button>
                  <Popconfirm
                    danger
                    title={t("preview.removeIgnoreManyTitle", { value0: selected.size })}
                    description={t("preview.removeIgnoreHint")}
                    okText={t("preview.removeIgnore")}
                    onConfirm={() => ignoreSelected.mutate({ posts: posts.filter((post) => selected.has(post.id)), remove: true })}
                  >
                    <Button
                      size="small"
                      type="danger"
                      icon={<Trash2 size={14} />}
                      loading={ignoreSelected.isPending && ignoreSelected.variables?.remove}
                      disabled={selected.size === 0 || ignoreSelected.isPending}
                    >
                      {t("preview.removeIgnoreSelected", { value0: selected.size })}
                    </Button>
                  </Popconfirm>
                  <Button size="small" type="tertiary" icon={<Ban size={14} />} onClick={() => setIgnoredOpen(true)}>
                    {t("ignore.open")}
                  </Button>
                  <Select
                    ariaLabel={t("author.content")}
                    value={mode}
                    onChange={(value) => setMode(value as ArchiveMode)}
                    options={[
                      { value: "both", label: t("archive.both") },
                      { value: "media", label: t("archive.mediaOnly") },
                      { value: "tweets", label: t("archive.textOnly") },
                    ]}
                  />
                  <Button
                    type="primary"
                    theme="solid"
                    icon={<Download size={16} />}
                    loading={download.isPending}
                    disabled={selected.size === 0 || download.isPending}
                    onClick={() => download.mutate({ id: state.id, ids: posts.filter((post) => selected.has(post.id)).map((post) => post.id) })}
                  >
                    {t("preview.download", { value0: selected.size })}
                  </Button>
                </span>
              </div>

              {status.data && status.data.jobs.length > 0 && <PreviewDownloads jobs={status.data.jobs} />}

              {visible.length === 0 ? (
                <Empty description={posts.length === 0 ? t("preview.noPosts") : t("preview.noMatch")} />
              ) : (
                <div className={`preview-grid preview-grid-${size}`}>
                  {visible.map((post) => (
                    <PreviewTile key={post.id} post={post} selected={selected.has(post.id)} offline={offlineThumbnails} onToggle={toggle} onOpen={setDetailId} />
                  ))}
                </div>
              )}

              <div className="preview-more">
                {state.complete ? (
                  <span className="text-sm text-fg-muted">{t("preview.complete")}</span>
                ) : state.loadingAll ? (
                  <>
                    <span className="text-sm text-fg-muted" role="status">{t("preview.loadingAll", { value0: state.posts.length })}</span>
                    <Button type="tertiary" onClick={() => stopLoading.add(state.id)}>{t("preview.stopLoading")}</Button>
                  </>
                ) : (
                  <>
                    <Button type="tertiary" loading={more.isPending} disabled={more.isPending} onClick={() => more.mutate(state.id)}>
                      {t("preview.more")}
                    </Button>
                    <Button type="primary" theme="light" disabled={more.isPending} onClick={() => void loadAll(state.id)}>
                      {t("preview.loadAll")}
                    </Button>
                  </>
                )}
                {state.loadAllError && !state.loadingAll && <span className="text-sm text-danger" role="alert">{state.loadAllError}</span>}
              </div>
            </>
          )}

      </Modal>

      {detailIndex >= 0 && (
        <PreviewDetail
          post={visible[detailIndex]}
          position={`${detailIndex + 1} / ${visible.length}`}
          selected={selected.has(visible[detailIndex].id)}
          offline={offlineThumbnails}
          onToggle={() => toggle(visible[detailIndex].id, false)}
          onIgnored={markIgnored}
          onPrevious={detailIndex > 0 ? () => setDetailId(visible[detailIndex - 1].id) : undefined}
          onNext={detailIndex < visible.length - 1 ? () => setDetailId(visible[detailIndex + 1].id) : undefined}
          onClose={() => setDetailId(null)}
        />
      )}
      <IgnoredList open={ignoredOpen} onClose={() => setIgnoredOpen(false)} />
    </div>
  );
}

/** Downloads started from this preview, newest first. */
function PreviewDownloads({ jobs }: { jobs: PreviewStatus["jobs"] }) {
  useTranslation();
  const recent = [...jobs].reverse().slice(0, 5);
  return (
    <ul className="preview-downloads" aria-label={t("preview.downloads")}>
      {recent.map((job) => {
        const active = isActiveJob(job);
        const finished = job.done + job.failed;
        const state = job.status === "pending" ? "queued" : active ? "downloading" : job.status === "canceled" ? "canceled" : job.failed > 0 || job.status === "failed" ? "failed" : "done";
        return (
          <li key={job.id}>
            <PostStateTag state={state} />
            <a href="/tasks">#JOB-{job.id}</a>
            <span className="tabular-nums">{t("preview.progress", { value0: job.done, value1: job.total })}</span>
            {job.failed > 0 && <span className="text-danger tabular-nums">{t("preview.progressFailed", { value0: job.failed })}</span>}
            {active ? (
              <span className="preview-download-bar"><Progress percent={job.total ? (finished / job.total) * 100 : 0} status="active" /></span>
            ) : (
              <span className="preview-download-message">{localizeBackend(job.message)}</span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

const stateIcons = { queued: Clock, downloading: Loader2, done: CheckCircle2, failed: AlertCircle, canceled: XCircle };
const stateTones = { queued: "neutral", downloading: "info", done: "success", failed: "danger", canceled: "warning" } as const;

function PostStateTag({ state, error }: { state: NonNullable<PreviewPost["state"]>; error?: string }) {
  const Icon = stateIcons[state];
  return (
    <Tag size="sm" tone={stateTones[state]} icon={<Icon size={12} className={state === "downloading" ? "animate-spin" : undefined} aria-hidden="true" />} title={localizeBackend(error)}>
      {t(`preview.state.${state}`)}
    </Tag>
  );
}

const PreviewTile = React.memo(function PreviewTile({ post, selected, offline, onToggle, onOpen }: {
  post: PreviewPost;
  selected: boolean;
  offline: boolean;
  onToggle: (id: string, range: boolean) => void;
  onOpen: (id: string) => void;
}) {
  useTranslation();
  const shown = resolveTweetDisplay(post).tweet;
  const media = post.media[0] ?? shown.media[0];
  const local = localOf(post, media);
  // A stored copy is served by this server, so it shows without reaching X (offline too).
  const thumbnail = local ? localFile(local, "thumbnail") : offline ? undefined : thumbnailOf(media);
  const Icon = !media ? FileText : media.type === "photo" ? ImageIcon : Film;
  const label = `@${shown.author.screenName} · ${shown.text.slice(0, 80) || shown.id}`;
  return (
    <article className={cn("preview-tile", selected && "preview-tile-selected", (post.state === "queued" || post.state === "downloading") && "preview-tile-busy")}>
      <button type="button" className="preview-tile-media" role="checkbox" aria-checked={selected} aria-label={label} onClick={(event) => onToggle(post.id, event.shiftKey)}>
        {thumbnail ? <img src={thumbnail} alt="" loading="lazy" decoding="async" referrerPolicy={local ? undefined : "no-referrer"} /> : <span className="preview-tile-text">{shown.text || <Icon size={24} />}</span>}
        <span className="preview-tile-check" aria-hidden="true">{selected && <Check size={16} />}</span>
        <span className="preview-tile-badges">
          {media && <span className="preview-badge"><Icon size={12} aria-hidden="true" />{post.media.length > 1 ? post.media.length : null}</span>}
          {isRepost(post) && <span className="preview-badge">{t("preview.repost")}</span>}
        </span>
      </button>
      <div className="preview-tile-info">
        <AuthorMenu screenName={shown.author.screenName} userId={shown.author.id} name={shown.author.name} className="preview-tile-author">
          {shown.author.name || `@${shown.author.screenName}`}
        </AuthorMenu>
        <Button size="small" theme="borderless" type="tertiary" icon={<Eye size={16} />} aria-label={`${t("preview.open")} ${label}`} onClick={() => onOpen(post.id)} />
      </div>
      <div className="preview-tile-meta">
        <time dateTime={shown.createdAt}>{formatDateTime(shown.createdAt)}</time>
        {post.goneAt && <Tag size="sm" tone="warning" title={t("preview.goneHint", { time: formatDateTime(post.goneAt) })}>{t("preview.gone")}</Tag>}
        {post.ignored && <Tag size="sm" title={t("preview.ignoredHint")}>{t("preview.ignored")}</Tag>}
        {post.state ? <PostStateTag state={post.state} error={post.stateError} /> : isMissing(post) ? <Tag size="sm" tone="danger" title={t("preview.missingHint")}>{t("preview.missing")}</Tag> : isSaved(post) ? <Tag size="sm" tone="success">{t("preview.saved")}</Tag> : post.savedMedia > 0 ? <Tag size="sm" tone="warning">{t("preview.partSaved", { value0: post.savedMedia, value1: post.media.length })}</Tag> : null}
      </div>
    </article>
  );
});

function PreviewDetail({ post, position, selected, offline, onToggle, onIgnored, onPrevious, onNext, onClose }: {
  post: PreviewPost;
  position: string;
  selected: boolean;
  offline: boolean;
  onToggle: () => void;
  onIgnored: (id: string, change: { ignored: boolean; removed?: boolean }) => void;
  onPrevious?: () => void;
  onNext?: () => void;
  onClose: () => void;
}) {
  useTranslation();
  const shown = resolveTweetDisplay(post).tweet;
  const allMedia = post.media.length > 0 ? post.media : shown.media;
  // Offline, only the copies stored on the server can be shown.
  const media = offline ? allMedia.filter((item) => localOf(post, item)) : allMedia;
  const firstVideo = media.find((item) => item.type !== "photo");
  const saved = post.savedMedia > 0 || post.archived;
  const ignore = useMutation({
    mutationFn: async (action: "ignore" | "remove" | "undo") => {
      if (action === "undo") {
        await unignore("tweet", post.id);
        return { action, ignored: 0 };
      }
      const first = allMedia[0];
      const result = await ignorePost({ tweetId: post.id, authorId: shown.author.id, screenName: shown.author.screenName, text: shown.text, previewUrl: first?.previewUrl || first?.url }, action === "remove");
      return { action, ignored: result.ignored ?? 0, deletedFiles: result.deletedFiles };
    },
    onSuccess: ({ action, deletedFiles }) => {
      onIgnored(post.id, { ignored: action !== "undo", removed: action === "remove" });
      toast.success({
        message: action === "undo" ? t("preview.unignored") : action === "remove" ? t("preview.removedIgnored") : t("preview.ignoredDone"),
        description: deletedFiles ? t("同时移除了 {{value0}} 个本地文件", { value0: deletedFiles }) : undefined,
      });
    },
    onError: (failure) => toast.error({ message: t("preview.ignoreFailed"), description: localizeBackend(getErrorMessage(failure)) }),
  });
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.target as HTMLElement | null)?.closest("input, textarea, video, [role=combobox]")) return;
      if (event.key === "ArrowLeft") onPrevious?.();
      if (event.key === "ArrowRight") onNext?.();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onPrevious, onNext]);
  return (
    <MediaModal open onClose={onClose} title={position}>
      <div className="preview-detail">
        <div className="preview-detail-media">
          {media.length === 0 ? (
            <div className="preview-detail-none"><Images size={32} aria-hidden="true" /><span>{offline && allMedia.length > 0 ? t("preview.offline") : t("preview.noMedia")}</span></div>
          ) : (
            media.map((item) => {
              const local = localOf(post, item);
              return item.type === "photo" ? (
                <img key={item.id || item.url} src={local ? localFile(local, "file") : item.url || item.previewUrl} alt={item.altText ?? ""} referrerPolicy={local ? undefined : "no-referrer"} />
              ) : (
                <video
                  key={item.id || item.url}
                  src={local ? localFile(local, "file") : playableUrl(item)}
                  poster={local ? localFile(local, "preview") : item.previewUrl || undefined}
                  controls
                  playsInline
                  autoPlay={item === firstVideo}
                  muted={item.type === "animated_gif"}
                  loop={item.type === "animated_gif"}
                  preload={item === firstVideo ? "auto" : "metadata"}
                />
              );
            })
          )}
        </div>
        <div className="preview-detail-info">
          <AuthorMenu screenName={shown.author.screenName} userId={shown.author.id} name={shown.author.name} className="font-semibold">
            {shown.author.name || shown.author.screenName} <span className="text-fg-muted">@{shown.author.screenName}</span>
          </AuthorMenu>
          <TweetText text={shown.text} compact={false} highlight="" />
          <div className="text-xs text-fg-muted">{formatDateTime(shown.createdAt)}</div>
          {shown.metrics && (
            <div className="text-xs text-fg-muted tabular-nums">
              {t("点赞")} {(shown.metrics.likes ?? 0).toLocaleString()} · {t("转发")} {(shown.metrics.retweets ?? 0).toLocaleString()} · {t("回复")} {(shown.metrics.replies ?? 0).toLocaleString()} · {t("浏览")} {(shown.metrics.views ?? 0).toLocaleString()}
            </div>
          )}
          {/^https?:\/\//i.test(shown.url) && <a className="inline-flex items-center gap-1 text-sm text-brand-600" href={shown.url} target="_blank" rel="noreferrer"><ExternalLink size={14} aria-hidden="true" />{t("archive.original")}</a>}
          {post.state && <PostStateTag state={post.state} error={post.stateError} />}
          {post.state === "failed" && post.stateError && <p className="text-xs text-danger break-words">{localizeBackend(post.stateError)}</p>}
          {media.some((item) => localOf(post, item)) && <p className="text-xs text-fg-muted">{t("preview.localCopy")}</p>}
          <div className="preview-ignore-actions">
            {post.ignored ? (
              <>
                <Tag size="sm" title={t("preview.ignoredHint")}>{t("preview.ignored")}</Tag>
                <Button size="small" icon={<Undo2 size={14} />} loading={ignore.isPending} onClick={() => ignore.mutate("undo")}>{t("preview.unignore")}</Button>
              </>
            ) : (
              <>
                <Button size="small" icon={<Ban size={14} />} loading={ignore.isPending && ignore.variables === "ignore"} disabled={ignore.isPending} onClick={() => ignore.mutate("ignore")}>{t("preview.ignore")}</Button>
                {saved && (
                  <Popconfirm danger title={t("preview.removeIgnoreTitle")} description={t("preview.removeIgnoreHint")} okText={t("preview.removeIgnore")} onConfirm={() => ignore.mutate("remove")}>
                    <Button size="small" type="danger" icon={<Trash2 size={14} />} loading={ignore.isPending && ignore.variables === "remove"} disabled={ignore.isPending}>{t("preview.removeIgnore")}</Button>
                  </Popconfirm>
                )}
              </>
            )}
          </div>
          <div className="preview-detail-actions">
            <Button icon={<ChevronLeft size={16} />} aria-label={t("preview.previous")} disabled={!onPrevious} onClick={onPrevious} />
            <Button type="primary" theme={selected ? "light" : "solid"} icon={selected ? <Check size={16} /> : undefined} aria-pressed={selected} onClick={onToggle}>
              {selected ? t("preview.selected") : t("preview.select")}
            </Button>
            <Button icon={<ChevronRight size={16} />} aria-label={t("preview.next")} disabled={!onNext} onClick={onNext} />
          </div>
        </div>
      </div>
    </MediaModal>
  );
}
