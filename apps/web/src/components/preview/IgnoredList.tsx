import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, FileText, Image as ImageIcon, Undo2 } from "lucide-react";
import Button from "@douyinfe/semi-ui/lib/es/button";
import { formatDateTime, getErrorMessage } from "../common/CommonUI";
import { Empty, ListSkeleton } from "../semi/feedback";
import { Drawer } from "../semi/overlays";
import { toast } from "../semi/toast";
import { listIgnored, unignore, type IgnoredItem } from "../../lib/api";
import { localizeBackend } from "../../lib/backendText";
import { t, useTranslation } from "../../lib/i18n";
import { smallTwimgUrl } from "../../lib/tweetDisplay";

export const ignoredKey = ["ignored-items"] as const;

/** The posts and media the user deleted and does not want downloaded again. */
export function IgnoredList({ open, onClose }: { open: boolean; onClose: () => void }) {
  useTranslation();
  const client = useQueryClient();
  const list = useQuery({ queryKey: ignoredKey, queryFn: ({ signal }) => listIgnored(signal), enabled: open });
  const restore = useMutation({
    mutationFn: (item: IgnoredItem) => unignore(item.kind, item.key),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ignoredKey });
      toast.success({ message: t("ignore.restored") });
    },
    onError: (failure) => toast.error({ message: t("ignore.restoreFailed"), description: localizeBackend(getErrorMessage(failure)) }),
  });
  const items = list.data?.items ?? [];
  return (
    <Drawer open={open} onClose={onClose} title={t("ignore.title")} width="min(96vw, 32rem)">
      <p className="mb-3 text-sm text-fg-muted">{t("ignore.description")}</p>
      {list.isLoading ? (
        <ListSkeleton />
      ) : items.length === 0 ? (
        <Empty description={t("ignore.empty")} />
      ) : (
        <ul className="ignored-list">
          {items.map((item) => {
            const thumbnail = smallTwimgUrl(item.previewUrl);
            const Icon = item.kind === "tweet" ? FileText : ImageIcon;
            return (
              <li key={`${item.kind}:${item.key}`} className="ignored-item">
                <span className="ignored-thumb" aria-hidden="true">
                  {thumbnail ? <img src={thumbnail} alt="" loading="lazy" referrerPolicy="no-referrer" /> : <Icon size={18} />}
                </span>
                <span className="ignored-body">
                  <span className="ignored-head">
                    <Ban size={12} aria-hidden="true" />
                    {item.kind === "tweet" ? t("ignore.post") : t("ignore.media")}
                    {item.screenName && <span>@{item.screenName}</span>}
                    {item.tweetId && (
                      <a href={`https://x.com/${item.screenName || "i"}/status/${item.tweetId}`} target="_blank" rel="noreferrer">{item.tweetId}</a>
                    )}
                  </span>
                  {item.text && <span className="ignored-text">{item.text}</span>}
                  <time className="ignored-time" dateTime={item.createdAt}>{formatDateTime(item.createdAt)}</time>
                </span>
                <Button
                  size="small"
                  icon={<Undo2 size={14} />}
                  loading={restore.isPending && restore.variables === item}
                  disabled={restore.isPending}
                  onClick={() => restore.mutate(item)}
                >
                  {t("preview.unignore")}
                </Button>
              </li>
            );
          })}
        </ul>
      )}
    </Drawer>
  );
}
