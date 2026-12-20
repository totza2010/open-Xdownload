// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { beforeEach, expect, it, vi } from "vitest";
import * as api from "../../lib/api";
import i18n from "../../lib/i18n";
import { renderWithProviders, screen } from "../../test/render";
import { MaintenanceSettings } from "./MaintenanceSettings";

vi.mock("../../lib/api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/api")>(),
  getMaintenanceStats: vi.fn(),
}));

const GB = 1024 ** 3;
const none = { count: 0, bytes: 0 };
const split = { local: { count: 2, bytes: 3 * GB }, remote: { count: 4, bytes: 5 * GB }, missing: none, pending: none, outside: none };
const stats: api.StorageStats = {
  downloadDir: "/downloads", diskPath: "/mnt/local/downloads", diskTotalBytes: 100 * GB, diskFreeBytes: 35 * GB, diskAvailable: true,
  totalTweets: 1, totalDownloads: 6, totalBytes: 8 * GB, byKind: {}, duplicateGroups: 0, duplicateBytes: 0, databaseBytes: 0,
  topUsers: [{ screenName: "alice", displayName: "", avatarUrl: "", mediaCount: 6, totalBytes: 8 * GB, latestAt: "", locations: split }],
  locations: { ...split, unionPath: "/downloads", localPath: "/mnt/local/downloads", localAvailable: true, checking: false },
};

function show(value: api.StorageStats) {
  vi.mocked(api.getMaintenanceStats).mockResolvedValue(value);
  renderWithProviders(
    <QueryClientProvider client={new QueryClient()}>
      <MaintenanceSettings draft={{} as api.AppConfig} onChange={() => {}} />
    </QueryClientProvider>,
  );
}

beforeEach(async () => { await i18n.changeLanguage("en"); });

it("shows local and remote sizes and the local disk", async () => {
  show(stats);
  // Once for the library and once for the account.
  expect(await screen.findAllByText("Local 3.0 GB · Remote 5.0 GB")).toHaveLength(2);
  expect(screen.getByText(/\(\/mnt\/local\/downloads\)/)).toBeTruthy();
  expect(screen.getByText(/\(65%\)/)).toBeTruthy();
});

it("shows no split while the local disk cannot be read", async () => {
  show({ ...stats, topUsers: [], locations: { ...stats.locations!, localAvailable: false } });
  expect(await screen.findByText(/local path cannot be read/)).toBeTruthy();
  expect(screen.queryByText(/Remote 5\.0 GB/)).toBeNull();
});

it("warns about files found in neither place", async () => {
  show({ ...stats, locations: { ...stats.locations!, missing: { count: 7, bytes: GB } } });
  expect(await screen.findByText(/7 files were found neither/)).toBeTruthy();
});
