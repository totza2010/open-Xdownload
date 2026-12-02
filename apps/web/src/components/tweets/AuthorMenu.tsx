import React, { useContext, useState } from "react";
import { QueryClientContext, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CalendarClock, Clock, Download, ExternalLink, Eye, Filter } from "lucide-react";
import Button from "@douyinfe/semi-ui/lib/es/button";
import {
  archiveScheduleQueryRoot,
  createArchiveSchedule,
  createJob,
  getArchiveSchedules,
  getLibraryDownloadsPage,
  type ArchiveMode,
  type ArchiveSchedule,
} from "../../lib/api";
import { getTweets } from "../../lib/archive";
import { localizeTitle } from "../../lib/backendText";
import { cn } from "../../lib/cn";
import { t, useTranslation } from "../../lib/i18n";
import { addScheduleUser, defaultWatchMinutes, isWatchSchedule, removeScheduleUser, schedulesForUser, watchMinuteOptions } from "../../lib/postPreview";
import { invalidateWorkbenchQueries } from "../../lib/useDashboardEvents";
import { formatDateTime, formatIntervalMinutes, notifyError } from "../common/CommonUI";
import { Field, NumberInput, Select } from "../semi/controls";
import { Alert } from "../semi/feedback";
import { Modal } from "../semi/overlays";
import { toast } from "../semi/toast";

export interface AuthorMenuProps {
  screenName: string;
  userId?: string;
  name?: string;
  className?: string;
  ariaLabel?: string;
  /** Offered as "only show this author" where the page can filter. */
  onFilter?: (screenName: string) => void;
  /** The caller already shows whether the account is scheduled. */
  hideIcon?: boolean;
  children: React.ReactNode;
}

const frequencies = [60, 360, 720, 1440];
const defaultFrequency = 360;

/** A clickable account name that opens its card: what is stored, and whether to fetch it on a schedule. */
export function AuthorMenu(props: AuthorMenuProps) {
  const client = useContext(QueryClientContext);
  if (!client || !props.screenName) return <span className={props.className}>{props.children}</span>;
  return <AuthorMenuTrigger {...props} />;
}

function AuthorMenuTrigger(props: AuthorMenuProps) {
  useTranslation();
  const [open, setOpen] = useState(false);
  // The app shell already loads the schedules; a name only reads them.
  const schedules = useQuery({ queryKey: archiveScheduleQueryRoot, queryFn: ({ signal }) => getArchiveSchedules(signal), enabled: false });
  const scheduled = schedulesForUser(schedules.data, props.screenName, props.userId).length > 0;
  return (
    <>
      <button
        type="button"
        className={cn("author-menu-trigger", props.className)}
        aria-haspopup="dialog"
        aria-label={props.ariaLabel}
        title={t("author.open")}
        onClick={(event) => {
          event.stopPropagation();
          setOpen(true);
        }}
      >
        {props.children}
        {scheduled && !props.hideIcon && <Clock size={13} className="author-menu-scheduled" role="img" aria-label={t("author.scheduled")} />}
      </button>
      {open && (
        // Portals bubble React events, so a click in the dialog must not reach the card behind it.
        <span onClick={(event) => event.stopPropagation()}>
          <AuthorDialog {...props} onClose={() => setOpen(false)} />
        </span>
      )}
    </>
  );
}

function AuthorDialog({ screenName, userId, name, onFilter, onClose }: AuthorMenuProps & { onClose: () => void }) {
  useTranslation();
  const client = useQueryClient();
  const [plan, setPlan] = useState("new");
  const [frequency, setFrequency] = useState("watch");
  const [watchMinutes, setWatchMinutes] = useState(String(defaultWatchMinutes));
  const [customMinutes, setCustomMinutes] = useState<number | null>(defaultFrequency);
  const [mode, setMode] = useState<ArchiveMode>("both");
  const [start, setStart] = useState<"all" | "new">("all");

  const schedules = useQuery({ queryKey: archiveScheduleQueryRoot, queryFn: ({ signal }) => getArchiveSchedules(signal) });
  const posts = useQuery({
    queryKey: ["author-menu", "tweets", screenName],
    queryFn: ({ signal }) => getTweets(new URLSearchParams({ author: screenName, page: "1", pageSize: "1" }), signal),
  });
  const files = useQuery({
    queryKey: ["author-menu", "files", screenName],
    queryFn: ({ signal }) => getLibraryDownloadsPage({ page: 1, pageSize: 1, kind: "all", user: screenName, search: "", omitUsers: true }, signal),
  });

  const current = schedulesForUser(schedules.data, screenName, userId);
  const available = (schedules.data ?? []).filter((schedule) => !current.includes(schedule));
  const watch = frequency === "watch";
  const minutes = watch ? Number(watchMinutes) : frequency === "custom" ? customMinutes ?? 0 : Number(frequency);
  const minutesValid = Number.isInteger(minutes) && minutes >= 5 && minutes <= 43_200;
  const filter = start === "new" ? { sinceDate: new Date().toISOString().slice(0, 10) } : null;

  const schedule = useMutation({
    mutationFn: async (): Promise<ArchiveSchedule> => {
      const item = { kind: "user" as const, input: screenName, title: "", archiveMode: mode, ...(filter ? { filter } : {}) };
      return plan === "new"
        ? createArchiveSchedule({ name: `@${screenName}`, enabled: true, intervalMinutes: minutes, items: [watch ? { ...item, watch: {} } : item] })
        : addScheduleUser(Number(plan), screenName, userId, item);
    },
    onSuccess: (saved) => {
      setPlan("new");
      void client.invalidateQueries({ queryKey: archiveScheduleQueryRoot });
      void client.invalidateQueries({ queryKey: ["preview-accounts"] });
      toast.success({ message: t("author.added"), description: localizeTitle(saved.name) });
    },
    onError: notifyError(t("author.addFailed")),
  });
  const remove = useMutation({
    mutationFn: (id: number) => removeScheduleUser(id, screenName, userId),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: archiveScheduleQueryRoot });
      void client.invalidateQueries({ queryKey: ["preview-accounts"] });
      toast.success({ message: t("author.removed") });
    },
    onError: notifyError(t("author.removeFailed")),
  });
  const fetchNow = useMutation({
    mutationFn: () => createJob("user", screenName, "", { archiveMode: mode, backfill: false, ...(filter ? { filter } : {}) }),
    onSuccess: () => {
      void invalidateWorkbenchQueries(client);
      toast.success({ message: t("author.fetchQueued") });
    },
    onError: notifyError(t("author.fetchFailed")),
  });

  return (
    <Modal open onClose={onClose} title={name ? `${name} (@${screenName})` : `@${screenName}`} width="min(94vw, 480px)">
      <div className="author-menu">
        <p className="text-xs text-fg-muted">
          {t("author.stored", { posts: posts.data?.pagination.total ?? "…", files: files.data?.pagination.total ?? "…" })}
        </p>

        <section className="author-menu-section">
          <h3><CalendarClock size={16} aria-hidden="true" />{t("author.schedule")}</h3>
          {schedules.isError ? (
            <Alert type="error" message={schedules.error.message} />
          ) : current.length === 0 ? (
            <p className="text-xs text-fg-muted">{t("author.notScheduled")}</p>
          ) : (
            <ul className="author-menu-plans">
              {current.map((item) => (
                <li key={item.id}>
                  <span className="min-w-0">
                    <strong className="block truncate">{localizeTitle(item.name)}</strong>
                    <span className="text-xs text-fg-muted">
                      {isWatchSchedule(item) ? t("schedule.onNewPosts") : item.cronExpr || formatIntervalMinutes(item.intervalMinutes)} · {item.enabled ? t("author.nextRun", { time: formatDateTime(item.nextRunAt) }) : t("author.paused")}
                    </span>
                  </span>
                  <Button size="small" type="danger" loading={remove.isPending && remove.variables === item.id} disabled={remove.isPending} aria-label={t("author.removeFrom", { name: localizeTitle(item.name) })} onClick={() => remove.mutate(item.id)}>
                    {t("author.remove")}
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <div className="author-menu-form">
            <Field label={t("author.plan")}>
              <Select
                value={plan}
                onChange={setPlan}
                options={[
                  { value: "new", label: t("author.newPlan") },
                  ...available.map((item) => ({ value: String(item.id), label: localizeTitle(item.name) })),
                ]}
              />
            </Field>
            {plan === "new" && (
              <Field label={t("author.frequency")}>
                <Select
                  value={frequency}
                  onChange={setFrequency}
                  options={[{ value: "watch", label: t("schedule.onNewPosts") }, ...frequencies.map((value) => ({ value: String(value), label: formatIntervalMinutes(value) })), { value: "custom", label: t("自定义") }]}
                />
              </Field>
            )}
            {plan === "new" && watch && (
              <Field label={t("schedule.checkEvery")}>
                <Select value={watchMinutes} onChange={setWatchMinutes} options={watchMinuteOptions.map((value) => ({ value: String(value), label: formatIntervalMinutes(value) }))} />
              </Field>
            )}
            {plan === "new" && frequency === "custom" && (
              <Field label={t("author.minutes")}>
                <NumberInput value={customMinutes} onChange={setCustomMinutes} min={5} max={43_200} />
              </Field>
            )}
            <Field label={t("author.content")}>
              <Select
                value={mode}
                onChange={(value) => setMode(value as ArchiveMode)}
                options={[
                  { value: "both", label: t("archive.both") },
                  { value: "media", label: t("archive.mediaOnly") },
                  { value: "tweets", label: t("archive.textOnly") },
                ]}
              />
            </Field>
            <Field label={t("author.start")}>
              <Select
                value={start}
                onChange={(value) => setStart(value as "all" | "new")}
                options={[
                  { value: "all", label: t("author.startAll") },
                  { value: "new", label: t("author.startNew") },
                ]}
              />
            </Field>
          </div>
          {plan === "new" && watch && <p className="text-xs text-fg-muted">{t("schedule.watchHint")}</p>}
          {plan === "new" && !watch && minutesValid && minutes < 60 && <Alert type="warning" message={t("author.tooOften")} />}
          <div className="flex flex-wrap gap-2">
            <Button type="primary" theme="solid" icon={<Clock size={16} />} loading={schedule.isPending} disabled={schedule.isPending || (plan === "new" && !minutesValid)} onClick={() => schedule.mutate()}>
              {t("author.add")}
            </Button>
            <Button type="tertiary" icon={<Download size={16} />} loading={fetchNow.isPending} disabled={fetchNow.isPending} onClick={() => fetchNow.mutate()}>
              {t("author.fetchNow")}
            </Button>
          </div>
        </section>

        <div className="author-menu-links">
          {onFilter && (
            <Button theme="borderless" type="tertiary" icon={<Filter size={16} />} onClick={() => { onFilter(screenName); onClose(); }}>
              {t("筛选此作者")}
            </Button>
          )}
          <a className="semi-button semi-button-borderless semi-button-tertiary" href={`/preview?kind=user_media&input=${encodeURIComponent(screenName)}`}>
            <Eye size={16} aria-hidden="true" /><span>{t("author.preview")}</span>
          </a>
          <a className="semi-button semi-button-borderless semi-button-tertiary" href={`https://x.com/${encodeURIComponent(screenName)}`} target="_blank" rel="noreferrer">
            <ExternalLink size={16} aria-hidden="true" /><span>{t("author.openX")}</span>
          </a>
        </div>
      </div>
    </Modal>
  );
}
