// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import userEvent from "@testing-library/user-event";
import React from "react";
import { beforeEach, expect, it, vi } from "vitest";
import { archiveScheduleQueryRoot, type ArchiveSchedule } from "../lib/api";
import i18n from "../lib/i18n";
import { filterPosts, storedState, normalizeUserTarget, schedulesForUser, selectRange, type PreviewPost } from "../lib/postPreview";
import { renderWithProviders, screen, waitFor, within } from "../test/render";
import { PreviewPage } from "./PreviewPage";

function post(id: string, overrides: Partial<PreviewPost> = {}): PreviewPost {
  return {
    id, url: `https://x.com/alice/status/${id}`, text: `post ${id}`, createdAt: "2026-11-01T00:00:00Z",
    author: { id: "1", name: "Alice", screenName: "alice" },
    media: [{ id: `m${id}`, type: "photo", url: `https://pbs.twimg.com/media/${id}.jpg`, previewUrl: "", bestUrl: "", variants: [] }],
    savedMedia: 0, archived: false, ...overrides,
  };
}

const schedule = (id: number, name: string, inputs: string[]): ArchiveSchedule => ({
  id, name, enabled: true, intervalMinutes: 360, items: inputs.map((input) => ({ kind: "user", input })),
  nextRunAt: "2026-12-01T00:00:00Z", lastJobIds: [], createdAt: "", updatedAt: "",
});

const calls: { path: string; method: string; body: unknown }[] = [];
let schedules: ArchiveSchedule[] = [];
let statusReply: unknown;
let morePages = 0;
let moreTotal = 1;
let moreFailsAt = 0;
let rechecked = false;
let savedReply: unknown = null;

beforeEach(async () => {
  await i18n.changeLanguage("en");
  window.history.replaceState(null, "", "/preview");
  calls.length = 0;
  statusReply = { jobs: [], posts: [] };
  morePages = 0;
  moreTotal = 1;
  moreFailsAt = 0;
  rechecked = false;
  savedReply = null;
  schedules = [schedule(3, "Daily", ["someone"])];
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const path = String(url);
    const method = init?.method ?? "GET";
    calls.push({ path, method, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (path === "/api/preview" && savedReply) return json(savedReply);
    if (path === "/api/preview") return json({ id: "p1", complete: false, profile: { id: "1", screenName: "alice", name: "Alice", avatarUrl: "", bannerUrl: "", description: "bio", location: "Tokyo", website: "https://example.com", joinedAt: "2019-02-01T00:00:00Z", posts: 14598, following: 2629, followers: 8295, media: 268, protected: false }, items: [post("1"), post("2", { savedMedia: 1 }), post("3", { media: [], author: { id: "2", name: "Bob", screenName: "bob" } })] });
    if (path === "/api/preview/p1/more") {
      morePages += 1;
      if (moreFailsAt === morePages) return new Response(JSON.stringify({ error: "限流" }), { status: 429 });
      return json({ id: "p1", complete: morePages >= moreTotal, items: [post(String(100 + morePages))] });
    }
    if (path === "/api/preview/accounts") return json({ items: [
      { userId: "1", screenName: "alice", name: "Alice", avatarUrl: "", mediaCount: 12, totalBytes: 2048, latestAt: "2026-11-02T00:00:00Z", scheduled: false },
      { userId: "2", screenName: "bob", name: "Bob", avatarUrl: "", mediaCount: 0, totalBytes: 0, scheduled: true },
    ] });
    if (path === "/api/preview/p1/recheck") { rechecked = true; return new Response(null, { status: 204 }); }
    if (path === "/api/preview/p1/status") return json(statusReply);
    if (path === "/api/preview/p1/download") return json({ id: 77 });
    if (path === "/api/archive-schedules" && method === "GET") return json(schedules);
    if (path.startsWith("/api/archive-schedules/3/users")) {
      schedules = [schedule(3, "Daily", method === "POST" ? ["someone", "alice"] : ["someone"])];
      return json(schedules[0]);
    }
    if (path.startsWith("/api/archive/tweets")) return json({ items: [], pagination: { page: 1, pageSize: 1, total: 12, totalPages: 12 } });
    if (path.startsWith("/api/library/downloads")) return json({ items: [], pagination: { page: 1, pageSize: 1, total: 34, totalPages: 34 } });
    return json({});
  }));
});

/** The dialog showing text; the preview itself is a dialog too, under the ones it opens. */
const dialogWith = (text: string) =>
  waitFor(() => {
    const found = screen.getAllByRole("dialog").find((dialog) => within(dialog).queryAllByText(text).length > 0);
    if (!found) throw new Error(`no dialog shows "${text}"`);
    return found;
  });

/** The request that opened the preview; the account list asks for its own data first. */
const previewRequest = () => calls.find((call) => call.path === "/api/preview")?.body;

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(archiveScheduleQueryRoot, schedules);
  renderWithProviders(<QueryClientProvider client={client}><PreviewPage /></QueryClientProvider>);
  return client;
}

it("previews without downloading, then queues only the selected posts", async () => {
  const user = userEvent.setup();
  renderPage();
  await screen.findByRole("button", { name: "Preview @alice" });
  expect(calls.map((call) => call.path)).toEqual(["/api/preview/accounts"]);
  calls.length = 0;
  await user.click(await screen.findByRole("button", { name: /My bookmarks/ }));
  const first = await screen.findByRole("checkbox", { name: /post 1/ });
  expect(calls.find((call) => call.path === "/api/preview")).toMatchObject({ path: "/api/preview", body: { kind: "bookmarks", input: "" } });
  expect(calls.some((call) => call.path.endsWith("/download"))).toBe(false);

  await user.click(first);
  await user.click(screen.getByRole("button", { name: "Load more" }));
  await user.click(await screen.findByRole("checkbox", { name: /post 101/ }));
  expect(screen.getByText("Everything is loaded")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Download selected (2)" }));
  await waitFor(() => expect(calls.find((call) => call.path.endsWith("/download"))?.body).toEqual({ tweetIds: ["1", "101"], archiveMode: "both" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Download selected (0)" })).toHaveProperty("disabled", true));
});

it("shows each post moving from queued to done or failed", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: /My bookmarks/ }));
  await user.click(await screen.findByRole("checkbox", { name: /post 1/ }));
  await user.click(screen.getByRole("checkbox", { name: /post 3/ }));
  statusReply = {
    jobs: [{ id: 77, status: "downloading", message: "", total: 2, done: 0, failed: 0 }],
    posts: [{ id: "1", state: "downloading", savedMedia: 0, archived: false }, { id: "3", state: "queued", savedMedia: 0, archived: false }],
  };
  await user.click(screen.getByRole("button", { name: "Download selected (2)" }));
  const downloads = await screen.findByRole("list", { name: "Downloads from this preview" });
  expect(within(downloads).getByText("0/2 done")).toBeTruthy();
  expect(screen.getAllByText("Downloading")).toHaveLength(2);
  expect(screen.getByText("Queued")).toBeTruthy();

  statusReply = {
    jobs: [{ id: 77, status: "completed_with_errors", message: "", total: 2, done: 1, failed: 1 }],
    posts: [{ id: "1", state: "done", savedMedia: 1, archived: true }, { id: "3", state: "failed", error: "媒体永久不可用", savedMedia: 0, archived: true }],
  };
  await within(downloads).findByText("1 failed", undefined, { timeout: 4000 });
  expect(screen.getByText("Done")).toBeTruthy();
  expect(screen.queryByText("Queued")).toBeNull();
  expect(screen.getAllByText("Failed")).toHaveLength(2);
  const settled = calls.length;
  await new Promise((resolve) => setTimeout(resolve, 1800));
  expect(calls.length).toBe(settled);
});

it("starts with pinned lists and known accounts, and opens an account with its profile", async () => {
  const user = userEvent.setup();
  renderPage();
  await screen.findByRole("button", { name: "Preview @bob" });
  expect(screen.getByRole("button", { name: /My likes/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /My bookmarks/ })).toBeTruthy();
  // Choose from the Schedule select, then wait for the account list to follow it.
  const chooseSchedule = async (name: string, shown: string[], hidden: string[]) => {
    await user.click(screen.getByRole("combobox", { name: "Schedule" }));
    const option = (await screen.findAllByRole("option", { name })).at(-1)!;
    await user.click(option);
    await waitFor(() => {
      for (const account of shown) expect(screen.getByRole("button", { name: `Preview @${account}` })).toBeTruthy();
      for (const account of hidden) expect(screen.queryByRole("button", { name: `Preview @${account}` })).toBeNull();
    });
  };
  await chooseSchedule("Scheduled only", ["bob"], ["alice"]);
  await chooseSchedule("Not scheduled", ["alice"], ["bob"]);
  await chooseSchedule("All accounts", ["alice", "bob"], []);
  await user.type(screen.getByRole("textbox", { name: "Search accounts" }), "@ali");
  expect(screen.queryByRole("button", { name: "Preview @bob" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "Preview @alice" }));
  await screen.findByRole("checkbox", { name: /post 1/ });
  expect(calls.find((call) => call.path === "/api/preview")?.body).toEqual({ kind: "user_media", input: "alice" });
  expect(screen.getByText("14,598 posts · 2,629 following · 8,295 followers · 268 media")).toBeTruthy();
  // The preview opens over the account list; closing it shows the same list without asking again.
  expect(screen.getByRole("dialog", { name: "@alice" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Accounts" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByRole("textbox", { name: "Search accounts" })).toHaveProperty("value", "@ali");
  expect(calls.filter((call) => call.path === "/api/preview/accounts")).toHaveLength(1);
  await screen.findByRole("button", { name: "Preview @alice" });
  await user.click(screen.getByRole("button", { name: "Back to 3 loaded posts" }));
  expect(screen.getByRole("checkbox", { name: /post 1/ })).toBeTruthy();
});

it("creates a schedule that runs on new posts", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: "Schedule @alice" }));
  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByRole("button", { name: "Schedule fetching" }));
  await waitFor(() => expect(calls.find((call) => call.path === "/api/archive-schedules" && call.method === "POST")?.body).toMatchObject({ name: "@alice", intervalMinutes: 15, items: [{ kind: "user", input: "alice", watch: {} }] }));
});

it("filters by download status and warns about selected posts hidden by filters", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: /My bookmarks/ }));
  await user.click(await screen.findByRole("checkbox", { name: /post 2/ }));
  expect(screen.getByText("Saved")).toBeTruthy();
  await user.click(screen.getByRole("combobox", { name: "Download status" }));
  await user.click(await screen.findByRole("option", { name: "Not downloaded 2" }));
  expect(screen.queryByRole("checkbox", { name: /post 2/ })).toBeNull();
  expect(screen.getByRole("status", { name: "" }).textContent).toContain("1 selected posts hidden by filters");
  await user.click(screen.getByRole("button", { name: /^Text/ }));
  expect(screen.getByRole("checkbox", { name: /post 3/ })).toBeTruthy();
  expect(screen.queryByRole("checkbox", { name: /post 1/ })).toBeNull();
});

it("adds and removes the author of a post from a schedule", async () => {
  const user = userEvent.setup();
  renderPage();
  await user.click(await screen.findByRole("button", { name: /My bookmarks/ }));
  await user.click((await screen.findAllByRole("button", { name: "Alice" }))[0]);
  const dialog = await dialogWith("Archived 12 posts · 34 files");
  expect(within(dialog).getByText("Not in any schedule yet")).toBeTruthy();
  await user.click(within(dialog).getByRole("combobox", { name: "Add to" }));
  await user.click(await screen.findByRole("option", { name: "Daily" }));
  await user.click(within(dialog).getByRole("button", { name: "Schedule fetching" }));
  await waitFor(() => expect(calls.find((call) => call.path === "/api/archive-schedules/3/users")?.body).toMatchObject({ screenName: "alice", userId: "1", item: { kind: "user", archiveMode: "both" } }));
  await user.click(await within(dialog).findByRole("button", { name: "Remove from Daily" }));
  await within(dialog).findByText("Not in any schedule yet");
  expect(calls.some((call) => call.method === "DELETE" && call.path === "/api/archive-schedules/3/users?screenName=alice&userId=1")).toBe(true);
});

it("opens the requested preview from a link", async () => {
  window.history.replaceState(null, "", "/preview?kind=user_media&input=alice");
  renderPage();
  await screen.findByRole("checkbox", { name: /post 1/ });
  expect(previewRequest()).toEqual({ kind: "user_media", input: "alice" });
});

it("adds the previewed account to a schedule from its profile", async () => {
  window.history.replaceState(null, "", "/preview?kind=user_media&input=alice");
  renderPage();
  await screen.findByRole("checkbox", { name: /post 1/ });
  await userEvent.click(screen.getByRole("button", { name: /Add to a schedule/ }));
  expect(await dialogWith("Not in any schedule yet")).toBeTruthy();
});

it("opens a profile shared from the X app", async () => {
  window.history.replaceState(null, "", "/preview?shared_text=" + encodeURIComponent("Check out https://x.com/alice?s=09"));
  renderPage();
  await screen.findByRole("checkbox", { name: /post 1/ });
  expect(previewRequest()).toEqual({ kind: "user_media", input: "alice" });
  expect(window.location.search).toBe("?kind=user_media&input=alice");
});

it("offers to archive a post shared from the X app", async () => {
  window.history.replaceState(null, "", "/preview?shared_url=" + encodeURIComponent("https://x.com/bob/status/555?s=20"));
  renderPage();
  await userEvent.click(await screen.findByRole("button", { name: "Archive this post" }));
  await waitFor(() => expect(calls.some((call) => call.path === "/api/jobs" && call.method === "POST")).toBe(true));
  const job = calls.find((call) => call.path === "/api/jobs" && call.method === "POST");
  expect(job?.body).toMatchObject({ kind: "tweet_link", input: "https://x.com/bob/status/555" });
  expect(window.location.search).toBe("");
  await userEvent.click(screen.getByRole("button", { name: "Close" }));
  expect(screen.queryByRole("button", { name: "Archive this post" })).toBeNull();
});

// Opened from another app, the page mounts again once the app has signed in; by then the
// first mount has already cleaned the URL.
it("keeps a shared post when the page mounts again", async () => {
  window.history.replaceState(null, "", "/preview?shared_text=" + encodeURIComponent("https://x.com/bob/status/556"));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const first = renderWithProviders(<QueryClientProvider client={client}><PreviewPage /></QueryClientProvider>);
  await screen.findByRole("button", { name: "Archive this post" });
  first.unmount();
  expect(window.location.search).toBe("");
  renderPage();
  expect(await screen.findByRole("button", { name: "Archive this post" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Close" }));
});

it("matches accounts across spellings and selects ranges", () => {
  expect(["@Alice", "https://x.com/alice/media?x=1", "twitter.com/ALICE"].map(normalizeUserTarget)).toEqual(["alice", "alice", "alice"]);
  expect(schedulesForUser([schedule(1, "a", ["https://x.com/Alice"]), schedule(2, "b", ["1"]), schedule(3, "c", ["bob"])], "alice", "1").map((item) => item.id)).toEqual([1, 2]);
  const posts = ["1", "2", "3", "4"].map((id) => post(id));
  expect([...selectRange(new Set(["1"]), posts, "1", "3")]).toEqual(["1", "2", "3"]);
  expect([...selectRange(new Set(["1", "2", "3"]), posts, "1", "3")]).toEqual([]);
  expect([...selectRange(new Set(), posts, "gone", "2")]).toEqual(["2"]);
  expect(filterPosts([post("1", { retweetedTweetId: "9" }), post("2")], { type: "all", author: "", stored: "all", hideReposts: true }).map((item) => item.id)).toEqual(["2"]);
  const ignored = [post("1", { ignored: true }), post("2"), post("3", { ignored: true })];
  expect(filterPosts(ignored, { type: "all", author: "", stored: "all", hideReposts: false, hideIgnored: true }).map((item) => item.id)).toEqual(["2"]);
  expect(filterPosts(ignored, { type: "all", author: "", stored: "all", hideReposts: false, hideIgnored: true, keep: "3" }).map((item) => item.id)).toEqual(["2", "3"]);
  expect(filterPosts(ignored, { type: "all", author: "", stored: "all", hideReposts: false }).map((item) => item.id)).toEqual(["1", "2", "3"]);
});

it("sorts, limits by date and tells missing files apart", () => {
  const at = (id: string, createdAt: string, likes: number, extra: Partial<PreviewPost> = {}) => post(id, { createdAt, metrics: { likes, views: likes * 10 }, ...extra });
  const posts = [at("1", "2026-03-01T00:00:00Z", 5), at("2", "2026-01-01T00:00:00Z", 50), at("3", "2026-02-01T00:00:00Z", 1, { savedMedia: 0, missingMedia: 1 })];
  const view = { type: "all" as const, author: "", stored: "all" as const, hideReposts: false };
  const ids = (extra: object) => filterPosts(posts, { ...view, ...extra }).map((item) => item.id);
  expect(ids({})).toEqual(["1", "2", "3"]);
  expect(ids({ sort: "newest" })).toEqual(["1", "3", "2"]);
  expect(ids({ sort: "oldest" })).toEqual(["2", "3", "1"]);
  expect(ids({ sort: "likes" })).toEqual(["2", "1", "3"]);
  expect(ids({ sort: "views", from: "2026-02-01", to: "2026-02-28" })).toEqual(["3"]);
  expect(posts.map(storedState)).toEqual(["new", "new", "missing"]);
  expect(storedState(at("4", "2026-01-01T00:00:00Z", 0, { savedMedia: 1 }))).toBe("saved");
  expect(storedState(at("5", "2026-01-01T00:00:00Z", 0, { missingMedia: 1, state: "done" }))).toBe("saved");
  expect(ids({ stored: "missing" })).toEqual(["3"]);
});

it("loads every page with one click and stops when X limits requests", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    moreTotal = 3;
    renderPage();
    await user.click(await screen.findByRole("button", { name: /My bookmarks/ }));
    await screen.findByRole("checkbox", { name: /post 1/ });
    await user.click(screen.getAllByRole("button", { name: "Load all" })[0]);
    await screen.findByText("Everything is loaded", undefined, { timeout: 8000 });
    expect(morePages).toBe(3);
    expect(screen.getByRole("checkbox", { name: /post 103/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Load all" })).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

it("reports a rate limit while loading everything", async () => {
  const user = userEvent.setup();
  moreTotal = 5;
  moreFailsAt = 2;
  renderPage();
  await user.click(await screen.findByRole("button", { name: /My bookmarks/ }));
  await screen.findByRole("checkbox", { name: /post 1/ });
  await user.click(screen.getAllByRole("button", { name: "Load all" })[0]);
  expect((await screen.findByRole("alert", {}, { timeout: 8000 })).textContent).toBe("X is limiting requests for now, so loading stopped. Continue later.");
  expect(screen.getByRole("checkbox", { name: /post 101/ })).toBeTruthy();
  expect(screen.getAllByRole("button", { name: "Load all" })).toHaveLength(2);
}, 15000);

it("shows a saved list at once and keeps posts that left X", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "confirm").mockReturnValue(true);
  savedReply = { id: "p1", complete: false, replace: true, savedAt: "2026-11-30T10:00:00Z", newCount: 1, items: [post("9"), post("1", { goneAt: "2026-11-30T09:00:00Z", savedMedia: 1 })] };
  renderPage();
  await user.click(await screen.findByRole("button", { name: /My likes/ }));
  const note = await screen.findByRole("note");
  expect(note.textContent).toContain("1 new on top");
  expect(screen.getByText("No longer on X")).toBeTruthy();
  expect(screen.getByText("Saved")).toBeTruthy();
  // Checking again walks the list; the last page replaces it in the server's order.
  moreTotal = 1;
  await user.click(within(note).getByRole("button", { name: "Check the whole list again" }));
  await waitFor(() => expect(rechecked).toBe(true));
  await screen.findByText("Everything is loaded");
});

it("shows the copy stored on the server and deletes and ignores a post", async () => {
  const user = userEvent.setup();
  savedReply = { id: "p1", complete: true, items: [post("2", { savedMedia: 1, archived: true, localMedia: { m2: 55 } }), post("4")] };
  window.history.replaceState(null, "", "/preview?kind=user_media&input=alice");
  renderPage();
  const tile = await screen.findByRole("checkbox", { name: /post 2/ });
  expect(tile.querySelector("img")?.getAttribute("src")).toBe("/api/library/downloads/55/thumbnail");
  expect(screen.getByRole("checkbox", { name: /post 4/ }).querySelector("img")?.getAttribute("src")).toContain("pbs.twimg.com");

  await user.click(screen.getByRole("button", { name: /View.*post 2/ }));
  const dialog = await dialogWith("Showing the copy saved on the server");
  expect(dialog.querySelector("img")?.getAttribute("src")).toBe("/api/library/downloads/55/file");
  expect(within(dialog).getByText("Showing the copy saved on the server")).toBeTruthy();

  await user.click(within(dialog).getByRole("button", { name: "Delete & ignore" }));
  const confirm = (await screen.findAllByRole("button", { name: "Delete & ignore" })).at(-1)!;
  await user.click(confirm);
  await waitFor(() => expect(calls.find((call) => call.path === "/api/ignored/posts")?.body).toMatchObject({ tweetId: "2", screenName: "alice", remove: true }));
  expect(await within(dialog).findByRole("button", { name: "Download again" })).toBeTruthy();
  expect(within(dialog).getByText("Ignored")).toBeTruthy();
});

it("ignores the posts checked on the grid from the toolbar", async () => {
  const user = userEvent.setup();
  savedReply = { id: "p1", complete: true, items: [post("2"), post("4"), post("6")] };
  window.history.replaceState(null, "", "/preview?kind=user_media&input=alice");
  renderPage();
  await user.click(await screen.findByRole("checkbox", { name: /post 2/ }));
  await user.click(screen.getByRole("checkbox", { name: /post 4/ }));
  await user.click(screen.getByRole("button", { name: "Ignore (2)" }));
  await waitFor(() => expect(calls.filter((call) => call.path === "/api/ignored/posts").map((call) => call.body)).toEqual([
    expect.objectContaining({ tweetId: "2", remove: false }),
    expect.objectContaining({ tweetId: "4", remove: false }),
  ]));
  expect(await screen.findByText("Ignored 2 posts: schedules will skip them")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Ignore (0)" })).toHaveProperty("disabled", true);
  // Ignored posts are hidden until the box is unticked.
  await waitFor(() => expect(screen.queryByRole("checkbox", { name: /post 2/ })).toBeNull());
  expect(screen.getByRole("checkbox", { name: /post 6/ })).toBeTruthy();
  await user.click(screen.getByText("Hide ignored (2)"));
  expect(await screen.findByRole("checkbox", { name: /post 2/ })).toBeTruthy();
  expect(localStorage.getItem("preview.hideIgnored")).toBe("0");
});
