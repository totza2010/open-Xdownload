import { readFileSync, readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import { beforeEach, expect, it } from "vitest";
import i18n from "./i18n";
import { localizeBackend, localizeTitle } from "./backendText";
import { getJobProgressDisplay, parseAggregatedErrors } from "./jobErrors";
import type { Job } from "./api";

beforeEach(async () => {
  await i18n.changeLanguage("en");
});

it.each([
  ["归档完成：用户 3，推文 40，下载 12，失败 1", "Archive complete: users 3, tweets 40, downloaded 12, failed 1"],
  ["排队中", "Queued"],
  ["账号池限流，累计推迟约 2m0s，约 30s 后继续", "Account pool rate limited; delayed about 2m0s in total, continuing in about 30s"],
  ["读取 @alice 的媒体时间线失败: X 客户端暂时全部限流，请稍后重试（最早 2026-01-01T00:00:00Z 恢复）", "Failed to read the media timeline of @alice: All X clients are temporarily rate limited; try again later (earliest recovery 2026-01-01T00:00:00Z)"],
  ["书签归档：已处理 5 条推文，下载 2 个媒体", "Bookmarks archive: 5 tweets processed, 2 media downloaded"],
  ["正在执行书签归档", "Running Bookmarks archive"],
  ["用户已注销或被删除（Deleted）；提示: 账号可能已冻结/注销/受限；若多个不同账号都报此错误，多半是当前 Cookie 已失效，请重新导入 AuthToken 与 CSRFToken", "The user was deactivated or deleted (Deleted); Hint: the account may be suspended, deactivated or restricted; if several accounts report this, the current cookie has probably expired: re-import AuthToken and CSRFToken"],
  ["分钟字段无效: 数值超出范围 [0-59]: 61", "Invalid minute field: value out of bounds [0-59]: 61"],
  ["缺少 auth_token 和 ct0", "Missing auth_token and ct0"],
  ["账号已锁定（code 326）", "The account is locked (code 326)"],
  ["推文 123 推文不可用（已删除或受限）", "Tweet 123 is unavailable (deleted or restricted)"],
  ["推文 123 缺少正文结构", "Tweet 123 is missing its text structure"],
  ["/tmp/a 不是目录","/tmp/a is not a directory"],
  ["推文 123 下载媒体 2 失败: context deadline exceeded", "Failed to download media 2 of tweet 123: context deadline exceeded"],
])("translates %s", (source, expected) => {
  expect(localizeBackend(source)).toBe(expected);
});

it("translates default titles but never user-provided names", () => {
  expect(localizeTitle("搜索 东京 排队中")).toBe("Search 东京 排队中");
  expect(localizeTitle("用户 @alice")).toBe("User @alice");
  expect(localizeTitle("我的搜索 列表")).toBe("我的搜索 列表");
  expect(localizeTitle("批量归档计划")).toBe("Batch archive schedule");
});

it("keeps aggregated error structure while translating its parts", () => {
  const [group] = parseAggregatedErrors("读取媒体时间线失败: 没有可用 X 客户端 (共 2 个账号: @a、@b)");
  expect(group).toMatchObject({ action: "Failed to read the media timeline", reason: "No X client available", count: 2, targets: ["@a", "@b"] });
  expect(getJobProgressDisplay({ status: "pending", message: "定时归档排队中" } as Job).displayMsg).toBe("Scheduled archive queued");
});

it("keeps a newline-terminated X payload and its hint in one translated group", () => {
  const groups = parseAggregatedErrors('X 接口 queryId 可能已失效，请升级程序后重试: X GraphQL queryId 可能已失效（X 接口可能已变更，请升级程序）: X API 请求失败: HTTP 404 {"message":"Query not found"}\n；目标: all；提示: 资源不存在，可能已被删除');
  expect(groups).toHaveLength(1);
  expect(groups[0].action).toBe("The X API queryId may have expired; upgrade the app and retry");
  expect(groups[0].reason).toBe('The X GraphQL queryId may have expired (the X API may have changed; upgrade the app): X API request failed: HTTP 404 {"message":"Query not found"}; Target: all; Hint: the resource does not exist and may have been deleted');
});

it("leaves Chinese untouched when the interface is Chinese", async () => {
  await i18n.changeLanguage("zh-CN");
  expect(localizeBackend("排队中")).toBe("排队中");
  expect(localizeTitle("书签归档")).toBe("书签归档");
});

// Literals that never reach the UI as messages: matching needles, joiners, log
// text, SQL, and documents rendered by the server in the requested language.
const ignoredFiles = /httpapi[\\/](export|rss|tokens)\.go$/;
// "推文 %s %w" only wraps sentinels; its full sentences are asserted above.
const ignored = new Set(["拒绝", "重定向超过", "超时", "代理", "的", " 和 ", "用户", "推文 %s %w"]);

function goFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) return goFiles(path);
    return path.endsWith(".go") && !path.endsWith("_test.go") && !ignoredFiles.test(path) ? [path] : [];
  });
}

it("covers every Chinese message literal in the Go backend", () => {
  const missing: string[] = [];
  let checked = 0;
  for (const file of goFiles(resolve(import.meta.dirname, "../../../../internal"))) {
    for (const rawLine of readFileSync(file, "utf8").split("\n")) {
      const line = rawLine.trim();
      if (/^(\/\/|--)/.test(line) || /\b(log|slog)\.\w+\(|[lL]ogf?\(/.test(line)) continue;
      for (const [, literal] of line.replace(/\s\/\/ .*$/, "").matchAll(/"((?:[^"\\]|\\.)*)"/g)) {
        if (!/[㐀-鿿]/.test(literal) || ignored.has(literal)) continue;
        if (file.includes("xscrape") && literal.startsWith("xscrape: ") && literal !== "xscrape: Engine 未初始化") continue;
        checked += 1;
        const sample = literal.replace(/%d/g, "7").replace(/%[swvq]/g, "abc");
        if (/[　-〿㐀-鿿＀-￯]/.test(localizeBackend(sample)) && localizeTitle(sample) === sample) {
          missing.push(`${file}: ${literal} => ${localizeBackend(sample)}`);
        }
      }
    }
  }
  expect(checked).toBeGreaterThan(500);
  expect(missing).toEqual([]);
});
