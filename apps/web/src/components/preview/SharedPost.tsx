import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Download, ExternalLink, Eye, ListTree, X } from "lucide-react";
import Button from "@douyinfe/semi-ui/lib/es/button";
import { getErrorMessage } from "../common/CommonUI";
import { toast } from "../semi/toast";
import { createJob, type JobKind } from "../../lib/api";
import { t } from "../../lib/i18n";
import { invalidateWorkbenchQueries } from "../../lib/useDashboardEvents";
import { AuthorMenu } from "../tweets/AuthorMenu";

export interface SharedPostLink {
  url: string;
  id: string;
  screenName: string;
}

/** A post shared from the X app or pasted: archive it, its thread, or look at its author. */
export function SharedPost({ post, onPreview, onClose }: { post: SharedPostLink; onPreview: (screenName: string) => void; onClose: () => void }) {
  const client = useQueryClient();
  const archive = useMutation({
    mutationFn: (kind: JobKind) => createJob(kind, post.url, "", { archiveMode: "both", backfill: false }),
    onSuccess: (job, kind) => {
      void invalidateWorkbenchQueries(client);
      toast.success({ message: t(kind === "thread" ? "share.threadQueued" : "share.postQueued"), description: `#JOB-${job.id}` });
    },
    onError: (failure) => toast.error({ message: t("share.failed"), description: getErrorMessage(failure) }),
  });

  return (
    <section className="preview-shared" aria-label={t("share.title")}>
      <div className="preview-shared-head">
        <strong>{t("share.title")}</strong>
        <a href={post.url} target="_blank" rel="noreferrer" className="preview-shared-link">
          {post.screenName ? `@${post.screenName} · ` : ""}
          {post.id}
          <ExternalLink size={13} aria-hidden />
        </a>
        <Button size="small" type="tertiary" theme="borderless" icon={<X size={16} />} aria-label={t("share.close")} onClick={onClose} />
      </div>
      <div className="preview-shared-actions">
        <Button type="primary" theme="solid" icon={<Download size={16} />} loading={archive.isPending && archive.variables === "tweet_link"} disabled={archive.isPending} onClick={() => archive.mutate("tweet_link")}>
          {t("share.archivePost")}
        </Button>
        <Button icon={<ListTree size={16} />} loading={archive.isPending && archive.variables === "thread"} disabled={archive.isPending} onClick={() => archive.mutate("thread")}>
          {t("share.archiveThread")}
        </Button>
        {post.screenName && (
          <>
            <Button icon={<Eye size={16} />} onClick={() => onPreview(post.screenName)}>
              {t("share.previewAuthor", { value0: post.screenName })}
            </Button>
            <AuthorMenu screenName={post.screenName} className="preview-shared-schedule">
              {t("share.scheduleAuthor")}
            </AuthorMenu>
          </>
        )}
      </div>
    </section>
  );
}
