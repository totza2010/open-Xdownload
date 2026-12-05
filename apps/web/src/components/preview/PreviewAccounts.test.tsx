// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import React from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import i18n from "../../lib/i18n";
import { renderWithProviders, screen } from "../../test/render";
import { matchesSchedule, PreviewAccounts } from "./PreviewAccounts";

beforeEach(async () => {
  await i18n.changeLanguage("en");
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// With a real layout, thousands of accounts put only the rows near the screen in the page.
it("draws only the account cards near the screen", async () => {
  const items = Array.from({ length: 2000 }, (_, index) => ({
    userId: String(index), screenName: `user${index}`, name: `User ${index}`, avatarUrl: "", mediaCount: 1, totalBytes: 1, scheduled: false,
  }));
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ items }), { headers: { "Content-Type": "application/json" } })));
  // jsdom has no layout: give the grid a width, so four cards fit in a row.
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(1200);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  renderWithProviders(<QueryClientProvider client={client}><PreviewAccounts onOpen={() => {}} /></QueryClientProvider>);

  const list = await screen.findByRole("list", { name: "Accounts" });
  const drawn = list.querySelectorAll(".preview-account").length;
  expect(drawn).toBeGreaterThan(0);
  expect(drawn).toBeLessThan(100);
  expect(screen.getByRole("button", { name: "Preview @user0" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Preview @user1999" })).toBeNull();
  // The list keeps the height of every row, so the scrollbar matches all 2000 accounts.
  expect(parseFloat(list.style.height)).toBeGreaterThan(400 * 78);
});

it("filters accounts by schedule", () => {
  const scheduled = { scheduled: true };
  const unscheduled = { scheduled: false };
  expect([matchesSchedule(scheduled, "all"), matchesSchedule(unscheduled, "all")]).toEqual([true, true]);
  expect([matchesSchedule(scheduled, "scheduled"), matchesSchedule(unscheduled, "scheduled")]).toEqual([true, false]);
  expect([matchesSchedule(scheduled, "unscheduled"), matchesSchedule(unscheduled, "unscheduled")]).toEqual([false, true]);
});
