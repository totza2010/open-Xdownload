import React, { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Bookmark, CalendarClock, CalendarDays, Clock, Globe, Heart, MapPin, Pin, Search } from "lucide-react";
import Button from "@douyinfe/semi-ui/lib/es/button";
import { formatBytes } from "../../lib/api";
import { t, useTranslation } from "../../lib/i18n";
import { getPreviewAccounts, type PreviewAccount, type PreviewKind, type PreviewProfile } from "../../lib/postPreview";
import { getErrorMessage } from "../common/CommonUI";
import { Input, Select } from "../semi/controls";
import { Alert, Empty, ListSkeleton } from "../semi/feedback";
import { AuthorMenu } from "../tweets/AuthorMenu";
import { TweetAvatar } from "../tweets/TweetCard";

export const previewAccountsKey = ["preview-accounts"] as const;
type Order = "recent" | "name" | "media";
export type ScheduleFilter = "all" | "scheduled" | "unscheduled";

/** Whether an account passes the Schedule filter. */
export const matchesSchedule = (account: Pick<PreviewAccount, "scheduled">, filter: ScheduleFilter) =>
  filter === "all" || account.scheduled === (filter === "scheduled");

function compare(order: Order) {
  return (a: PreviewAccount, b: PreviewAccount) =>
    order === "name"
      ? (a.name || a.screenName).localeCompare(b.name || b.screenName)
      : order === "media"
        ? b.mediaCount - a.mediaCount
        : (b.latestAt ?? "").localeCompare(a.latestAt ?? "") || Number(b.scheduled) - Number(a.scheduled);
}

/** The preview home: my bookmarks and likes pinned first, then every known account. */
export function PreviewAccounts({ onOpen }: { onOpen: (kind: PreviewKind, input: string) => void }) {
  useTranslation();
  const [search, setSearch] = useState("");
  const [order, setOrder] = useState<Order>("recent");
  const [schedule, setSchedule] = useState<ScheduleFilter>("all");
  // One open handler for every card, so a card only redraws when its account changes.
  const openRef = useRef(onOpen);
  openRef.current = onOpen;
  const open = useCallback((kind: PreviewKind, input: string) => openRef.current(kind, input), []);
  const accounts = useQuery({ queryKey: previewAccountsKey, queryFn: ({ signal }) => getPreviewAccounts(signal), staleTime: 0 });

  const all = useMemo(() => accounts.data ?? [], [accounts.data]);
  const keyword = search.trim().toLowerCase().replace(/^@/, "");
  const shown = useMemo(
    () =>
      all
        .filter((item) => matchesSchedule(item, schedule) && (!keyword || item.screenName.toLowerCase().includes(keyword) || item.name.toLowerCase().includes(keyword)))
        .sort(compare(order)),
    [all, keyword, order, schedule],
  );

  return (
    <section className="preview-home" aria-label={t("preview.accounts")}>
      <div className="preview-account-grid">
        {([["bookmarks", Bookmark], ["likes", Heart]] as const).map(([kind, Icon]) => (
          <div className="preview-account preview-account-pinned" key={kind}>
            <button type="button" className="preview-account-open" onClick={() => onOpen(kind, "")}>
              <span className="preview-account-icon"><Icon size={22} aria-hidden="true" /></span>
              <span className="min-w-0">
                <strong>{t(kind === "likes" ? "preview.myLikes" : "preview.kind.bookmarks")}</strong>
                <span>{t("preview.pinned")}</span>
              </span>
            </button>
            <Pin size={14} className="preview-account-pin" aria-hidden="true" />
          </div>
        ))}
      </div>

      <div className="preview-toolbar">
        <h2 className="preview-home-title">{t("preview.accounts")} ({shown.length})</h2>
        <Input containerClassName="preview-input" aria-label={t("preview.searchAccounts")} placeholder={t("preview.searchAccounts")} prefix={<Search size={16} aria-hidden="true" />} value={search} allowClear onChange={(event) => setSearch(event.target.value)} />
        <Select
          ariaLabel={t("preview.order")}
          value={order}
          onChange={(value) => setOrder(value as Order)}
          options={[
            { value: "recent", label: t("preview.orderRecent") },
            { value: "name", label: t("preview.orderName") },
            { value: "media", label: t("preview.orderMedia") },
          ]}
        />
        <Select
          ariaLabel={t("preview.scheduleFilter")}
          value={schedule}
          onChange={(value) => setSchedule(value as ScheduleFilter)}
          options={[
            { value: "all", label: t("preview.scheduleAll") },
            { value: "scheduled", label: t("preview.scheduledOnly") },
            { value: "unscheduled", label: t("preview.unscheduledOnly") },
          ]}
        />
      </div>

      {accounts.isError ? (
        <Alert type="error" message={getErrorMessage(accounts.error)} action={<Button onClick={() => void accounts.refetch()}>{t("重试")}</Button>} />
      ) : accounts.isPending ? (
        <ListSkeleton rows={4} />
      ) : shown.length === 0 ? (
        <Empty description={all.length === 0 ? t("preview.noAccounts") : t("preview.noAccountMatch")} />
      ) : (
        <VirtualGrid items={shown} itemKey={(item) => item.screenName} label={t("preview.accounts")} renderItem={(item) => <AccountCard item={item} onOpen={open} />} />
      )}
    </section>
  );
}

const AccountCard = React.memo(function AccountCard({ item, onOpen }: { item: PreviewAccount; onOpen: (kind: PreviewKind, input: string) => void }) {
  return (
    <div className="preview-account">
      <button type="button" className="preview-account-open" aria-label={t("preview.openAccount", { name: item.screenName })} onClick={() => onOpen("user_media", item.screenName)}>
        <TweetAvatar name={item.name} screenName={item.screenName} avatarUrl={item.avatarUrl || undefined} />
        <span className="min-w-0">
          <strong>{item.name || item.screenName}</strong>
          <span>@{item.screenName}</span>
          <span>{item.mediaCount > 0 ? t("{{value0}} 个媒体 · {{value1}}", { value0: item.mediaCount, value1: formatBytes(item.totalBytes) }) : t("preview.nothingStored")}</span>
        </span>
      </button>
      <AuthorMenu screenName={item.screenName} userId={item.userId || undefined} name={item.name} className="preview-account-menu" ariaLabel={`${t("author.schedule")} @${item.screenName}`} hideIcon>
        <Clock size={18} className={item.scheduled ? "text-brand-600" : "text-fg-muted"} aria-hidden="true" />
      </AuthorMenu>
    </div>
  );
});

const cardMinWidth = 280;
const gridGap = 12;
const overscanRows = 4;
const firstScreenful = 60;

function scrollParent(element: HTMLElement): HTMLElement | null {
  for (let node = element.parentElement; node; node = node.parentElement) {
    const overflow = getComputedStyle(node).overflowY;
    if (overflow === "auto" || overflow === "scroll") return node;
  }
  return null;
}

/**
 * A card grid that only puts the rows near the screen in the page, so thousands of
 * accounts scroll and filter without drawing every card. Rows are as tall as the
 * first one drawn. Without a layout to measure (as in tests) every card is drawn.
 */
function VirtualGrid<T>({ items, itemKey, renderItem, label }: { items: T[]; itemKey: (item: T) => string; renderItem: (item: T) => React.ReactNode; label: string }) {
  const outer = useRef<HTMLDivElement>(null);
  const [view, setView] = useState({ columns: 1, rowHeight: 0, first: 0, last: -1 });

  useLayoutEffect(() => {
    const element = outer.current;
    if (!element) return;
    const scroller = scrollParent(element);
    let frame = 0;
    const measure = () => {
      frame = 0;
      const width = element.clientWidth;
      const viewport = scroller ? scroller.clientHeight : window.innerHeight;
      if (width === 0 || viewport === 0) {
        setView((current) => (current.last === Infinity ? current : { columns: 1, rowHeight: 0, first: 0, last: Infinity }));
        return;
      }
      const columns = Math.max(1, Math.floor((width + gridGap) / (cardMinWidth + gridGap)));
      const card = element.querySelector<HTMLElement>(".preview-account");
      const rowHeight = (card?.offsetHeight || 78) + gridGap;
      const top = element.getBoundingClientRect().top - (scroller ? scroller.getBoundingClientRect().top : 0);
      const first = Math.max(0, Math.floor(-top / rowHeight) - overscanRows);
      const last = Math.floor((viewport - top) / rowHeight) + overscanRows;
      setView((current) =>
        current.columns === columns && current.rowHeight === rowHeight && current.first === first && current.last === last ? current : { columns, rowHeight, first, last },
      );
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(measure);
    };
    measure();
    const target: HTMLElement | Window = scroller ?? window;
    target.addEventListener("scroll", schedule, { passive: true });
    window.addEventListener("resize", schedule);
    const resize = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(schedule);
    resize?.observe(element);
    return () => {
      if (frame) cancelAnimationFrame(frame);
      target.removeEventListener("scroll", schedule);
      window.removeEventListener("resize", schedule);
      resize?.disconnect();
    };
  }, [items.length]);

  // Until the first measure, draw one screenful in the normal flow to measure a row from.
  const virtual = view.last !== Infinity && view.rowHeight > 0;
  const rows = Math.ceil(items.length / view.columns);
  const firstRow = virtual ? Math.min(view.first, rows) : 0;
  const slice = view.last === Infinity ? items : virtual ? items.slice(firstRow * view.columns, (Math.min(view.last, rows - 1) + 1) * view.columns) : items.slice(0, firstScreenful);
  return (
    <div ref={outer} role="list" aria-label={label} style={virtual ? { position: "relative", height: Math.max(0, rows * view.rowHeight - gridGap) } : undefined}>
      <div className="preview-account-grid" style={virtual ? { position: "absolute", insetInline: 0, top: firstRow * view.rowHeight } : undefined}>
        {slice.map((item) => (
          <div role="listitem" key={itemKey(item)} className="min-w-0">
            {renderItem(item)}
          </div>
        ))}
      </div>
    </div>
  );
}

const isHttp = (value: string) => /^https?:\/\//i.test(value);

/** Who is being previewed. */
export function PreviewProfileCard({ profile, offline }: { profile: PreviewProfile; offline: boolean }) {
  const { i18n } = useTranslation();
  const joined = profile.joinedAt ? new Intl.DateTimeFormat(i18n.language, { year: "numeric", month: "short" }).format(new Date(profile.joinedAt)) : "";
  const count = (value: number) => value.toLocaleString(i18n.language);
  return (
    <header className="preview-profile">
      {!offline && /^https:\/\/pbs\.twimg\.com\//.test(profile.bannerUrl) && <img className="preview-profile-banner" src={`${profile.bannerUrl.replace(/\/$/, "")}/1500x500`} alt="" referrerPolicy="no-referrer" onError={(event) => { event.currentTarget.hidden = true; }} />}
      <div className="preview-profile-body">
        <TweetAvatar name={profile.name} screenName={profile.screenName} avatarUrl={offline ? undefined : profile.avatarUrl || undefined} size="large" />
        <div className="min-w-0">
          <AuthorMenu screenName={profile.screenName} userId={profile.id} name={profile.name} className="preview-profile-name">
            {profile.name || profile.screenName} <span className="text-fg-muted">@{profile.screenName}</span>
          </AuthorMenu>
          {profile.protected && <span className="text-xs text-fg-muted">{t("preview.protected")}</span>}
          {profile.description && <p className="preview-profile-bio">{profile.description}</p>}
          <div className="preview-profile-meta">
            {profile.location && <span><MapPin size={14} aria-hidden="true" />{profile.location}</span>}
            {isHttp(profile.website) && <a href={profile.website} target="_blank" rel="noreferrer"><Globe size={14} aria-hidden="true" />{profile.website.replace(/^https?:\/\/(www\.)?/i, "").replace(/\/$/, "")}</a>}
            {joined && <span><CalendarDays size={14} aria-hidden="true" />{t("preview.joined", { date: joined })}</span>}
          </div>
          <div className="preview-profile-meta tabular-nums">
            {t("preview.profileCounts", { posts: count(profile.posts), following: count(profile.following), followers: count(profile.followers), media: count(profile.media) })}
          </div>
          <AuthorMenu screenName={profile.screenName} userId={profile.id} name={profile.name} className="preview-schedule-button">
            <CalendarClock size={15} aria-hidden="true" />
            {t("share.scheduleAuthor")}
          </AuthorMenu>
        </div>
      </div>
    </header>
  );
}
