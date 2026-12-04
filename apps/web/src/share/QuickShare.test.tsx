// @vitest-environment jsdom
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import i18n from "../lib/i18n";
import { render, screen, waitFor } from "../test/render";
import { isQuickShareLaunch } from "./launch";
import { QuickShare } from "./QuickShare";

const calls: { path: string; method: string; body: unknown }[] = [];
let authenticated = true;

function at(search: string) {
  return { pathname: "/preview", search } as Location;
}

beforeEach(async () => {
  await i18n.changeLanguage("en");
  calls.length = 0;
  authenticated = true;
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    calls.push({ path: String(url), method, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (url === "/api/auth/session") return new Response(JSON.stringify({ configured: true, authenticated }), { status: 200 });
    if (url === "/api/jobs") return new Response(JSON.stringify({ id: 41 + calls.length }), { status: 200 });
    return new Response("{}", { status: 200 });
  }));
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it("recognises share launches but not the full app", () => {
  expect(isQuickShareLaunch(at("?shared_text=https%3A%2F%2Fx.com%2Fa%2Fstatus%2F1"))).toBe(true);
  expect(isQuickShareLaunch(at("?shared_text=x&full=1"))).toBe(false);
  expect(isQuickShareLaunch(at("?kind=user_media&input=a"))).toBe(false);
  expect(isQuickShareLaunch({ pathname: "/tasks", search: "?shared_url=x" })).toBe(false);
});

it("queues a shared post at once and then tries to close", async () => {
  const close = vi.spyOn(window, "close").mockImplementation(() => undefined);
  render(<QuickShare location={at("?shared_text=" + encodeURIComponent("Look https://x.com/bob/status/555?s=20"))} />);
  expect(await screen.findByText(/Post queued for archiving/)).toBeTruthy();
  const job = calls.find((call) => call.path === "/api/jobs");
  expect(job?.body).toMatchObject({ kind: "tweet_link", input: "https://x.com/bob/status/555" });
  await waitFor(() => expect(close).toHaveBeenCalled(), { timeout: 3000 });
  expect(await screen.findByText("Done. Press Back to return to X.")).toBeTruthy();

  await userEvent.click(screen.getByRole("button", { name: "Archive the thread" }));
  expect(await screen.findByText(/Thread queued for archiving/)).toBeTruthy();
  expect(calls.filter((call) => call.path === "/api/jobs").map((call) => (call.body as { kind: string }).kind)).toEqual(["tweet_link", "thread"]);
  expect(screen.getByRole("link", { name: "Open the app" }).getAttribute("href")).toContain("full=1");
});

it("asks to sign in instead of queueing when signed out", async () => {
  authenticated = false;
  render(<QuickShare location={at("?shared_url=" + encodeURIComponent("https://x.com/bob/status/556"))} />);
  expect(await screen.findByText("Sign in to the app first, then share again.")).toBeTruthy();
  expect(calls.some((call) => call.path === "/api/jobs")).toBe(false);
});
