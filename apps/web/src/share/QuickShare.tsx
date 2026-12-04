import { useEffect, useRef, useState } from "react";
import { ApiError, createJob, getLoginSession, type JobKind } from "../lib/api";
import { localizeBackend } from "../lib/backendText";
import { t, useTranslation } from "../lib/i18n";
import { parseSharedLink, type SharedLink } from "../lib/postPreview";
import "./quickShare.css";

function sharedFrom(location: Location): SharedLink | null {
  const params = new URLSearchParams(location.search);
  return parseSharedLink(params.get("shared_url"), params.get("shared_text"), params.get("shared_title"));
}

/** The same launch in the full app. */
function fullAppUrl(location: Location) {
  const params = new URLSearchParams(location.search);
  params.set("full", "1");
  return `/preview?${params}`;
}

type Phase =
  | { name: "working"; kind: JobKind }
  | { name: "queued"; kind: JobKind; jobId: number }
  | { name: "failed"; kind: JobKind; message: string; signIn: boolean };

// How long the result stays on screen before the app tries to close itself.
const closeAfterMs = 1200;

/**
 * A post shared from the X app is queued at once and the app gets out of the way: it
 * closes itself where the browser allows it, otherwise one Back returns to X. Profiles
 * and lists open in the full app, where there is something to look at.
 */
export function QuickShare({ location = window.location }: { location?: Location }) {
  useTranslation();
  const [shared] = useState(() => sharedFrom(location));
  const [phase, setPhase] = useState<Phase>({ name: "working", kind: "tweet_link" });
  const [closeFailed, setCloseFailed] = useState(false);
  const started = useRef(false);

  const queue = async (kind: JobKind) => {
    if (shared?.type !== "post") return;
    setPhase({ name: "working", kind });
    try {
      const session = await getLoginSession();
      if (!session.authenticated) {
        setPhase({ name: "failed", kind, message: t("quickShare.signIn"), signIn: true });
        return;
      }
      const job = await createJob(kind, shared.url, "", { archiveMode: "both", backfill: false });
      setPhase({ name: "queued", kind, jobId: job.id });
    } catch (failure) {
      const signIn = failure instanceof ApiError && failure.status === 401;
      const message = signIn ? t("quickShare.signIn") : localizeBackend(failure instanceof Error ? failure.message : String(failure));
      setPhase({ name: "failed", kind, message, signIn });
    }
  };

  useEffect(() => {
    if (started.current) return;
    started.current = true;
    if (shared?.type === "list") {
      window.location.replace(`/preview?${new URLSearchParams({ kind: shared.kind, ...(shared.input ? { input: shared.input } : {}) })}`);
      return;
    }
    if (shared?.type === "post") void queue("tweet_link");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (phase.name !== "queued") return;
    const timer = window.setTimeout(() => {
      window.close();
      // Still here: this browser does not let the app close itself.
      window.setTimeout(() => setCloseFailed(true), 300);
    }, closeAfterMs);
    return () => window.clearTimeout(timer);
  }, [phase]);

  if (!shared) {
    return (
      <QuickShareFrame>
        <p className="quick-share-status">{t("quickShare.noLink")}</p>
        <a className="quick-share-link" href="/preview">{t("quickShare.openApp")}</a>
      </QuickShareFrame>
    );
  }
  if (shared.type === "list") {
    return <QuickShareFrame><p className="quick-share-status">{t("quickShare.opening")}</p></QuickShareFrame>;
  }

  const isThread = phase.kind === "thread";
  return (
    <QuickShareFrame>
      <p className="quick-share-target">{shared.screenName ? `@${shared.screenName} · ` : ""}{shared.id}</p>
      {phase.name === "working" && <p className="quick-share-status" role="status">{t(isThread ? "quickShare.queueingThread" : "quickShare.queueingPost")}</p>}
      {phase.name === "queued" && (
        <>
          <p className="quick-share-status quick-share-done" role="status">
            ✓ {t(isThread ? "share.threadQueued" : "share.postQueued")} <span className="quick-share-job">#JOB-{phase.jobId}</span>
          </p>
          {closeFailed && <p className="quick-share-hint">{t("quickShare.pressBack")}</p>}
        </>
      )}
      {phase.name === "failed" && (
        <>
          <p className="quick-share-status quick-share-error" role="alert">{phase.message}</p>
          {!phase.signIn && <button type="button" className="quick-share-button" onClick={() => void queue(phase.kind)}>{t("quickShare.retry")}</button>}
        </>
      )}
      <div className="quick-share-actions">
        {phase.name === "queued" && !isThread && (
          <button type="button" className="quick-share-button" onClick={() => void queue("thread")}>{t("share.archiveThread")}</button>
        )}
        <a className="quick-share-link" href={fullAppUrl(location)}>{t("quickShare.openApp")}</a>
      </div>
    </QuickShareFrame>
  );
}

function QuickShareFrame({ children }: { children: React.ReactNode }) {
  return (
    <main className="quick-share">
      <div className="quick-share-card">
        <div className="quick-share-brand">
          <img src="/icon.svg" alt="" width={28} height={28} />
          <strong>open-Xdownload</strong>
        </div>
        {children}
      </div>
    </main>
  );
}
