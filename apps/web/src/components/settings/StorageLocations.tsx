import React from "react";
import { formatBytes, type LocationSplit, type StorageLocations } from "../../lib/api";
import { t, useTranslation } from "../../lib/i18n";
import { Alert } from "../semi/feedback";

/** Sizes on the local disk and on the remote, plus what could not be placed. */
export function LocationSplitText({ split }: { split: LocationSplit }) {
  useTranslation();
  const parts = [
    `${t("本地")} ${formatBytes(split.local.bytes)}`,
    `${t("远端")} ${formatBytes(split.remote.bytes)}`,
  ];
  if (split.pending.count > 0) parts.push(`${t("检查中")} ${formatBytes(split.pending.bytes)}`);
  if (split.missing.count > 0) parts.push(`${t("未找到")} ${split.missing.count.toLocaleString()}`);
  return <div className="text-fg-subtle tabular-nums">{parts.join(" · ")}</div>;
}

export function LocationNotes({ locations }: { locations: StorageLocations }) {
  useTranslation();
  if (!locations.localAvailable) {
    return <Alert type="warning" message={t("本地磁盘目录无法读取，暂不区分本地与远端：{{value0}}", { value0: locations.localPath })} />;
  }
  return (
    <>
      {locations.checking && <p className="text-xs text-fg-subtle">{t("正在检查远端文件，数字会自动更新。")}</p>}
      {locations.missing.count > 0 && (
        <Alert type="warning" message={t("有 {{value0}} 个文件在本地和远端都未找到。文件可能已丢失，也可能是远端未挂载；确认前请勿清理断链记录。", { value0: locations.missing.count.toLocaleString() })} />
      )}
    </>
  );
}
