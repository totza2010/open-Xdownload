// ==UserScript==
// @name         open-Xdownload Companion
// @namespace    open-xdownload
// @version      1.4.0
// @description  Archive X posts, preview or schedule accounts, and sync cookies to open-Xdownload
// @updateURL    __OXD_SCRIPT_URL__
// @downloadURL  __OXD_SCRIPT_URL__
// @match        https://x.com/*
// @match        https://twitter.com/*
// @grant        GM_xmlhttpRequest
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_registerMenuCommand
// @grant        GM_cookie
// @connect      127.0.0.1
// @connect      localhost
// @connect      *
// ==/UserScript==

(function () {
  "use strict";

  const DEFAULT_BASE = __OXD_BASE__;
  // "en", "zh", or "auto" to follow the browser. The menu command overrides it.
  const BUILT_LANGUAGE = __OXD_LANG__;
  const WATCH_MINUTES = 15;
  const INTERVAL_MINUTES = 360;

  const TEXT = {
    en: {
      needToken: "Create an API token in open-Xdownload settings first",
      unreachable: "Cannot reach open-Xdownload. Check that it is running and the server URL is right.",
      badToken: "The API token is not valid. Set it again from the script menu.",
      busy: "This target already has a running task or schedule conflict",
      httpError: "open-Xdownload answered with an error",
      archive: "Archive",
      archiveHint: "Send to open-Xdownload (hold Shift to archive the whole thread)",
      archiveFailed: "Archive failed: ",
      tweetQueued: "Tweet archive task queued",
      threadQueued: "Thread archive task queued",
      submitted: "Submitted to open-Xdownload",
      account: "open-Xdownload: preview or schedule @",
      scheduledMark: "on a schedule",
      loading: "Loading schedules…",
      notScheduled: "Not in any schedule",
      scheduledIn: "Scheduled: ",
      previewMedia: "Preview media",
      previewPosts: "Preview posts",
      fetchNow: "Fetch now",
      scheduleNew: "Schedule: when there are new posts",
      scheduleInterval: "Schedule: every 6 hours",
      addTo: "Add to: ",
      removeFrom: "Remove from: ",
      added: "Scheduled: @",
      removed: "Removed from the schedule: @",
      fetchQueued: "Fetch task queued: @",
      failed: "Failed: ",
      cookieUnsupported: "This userscript manager does not support GM_cookie (Tampermonkey Beta or another manager with GM_cookie is required). Copy auth_token and ct0 from the developer tools.",
      cookieRead: "Failed to read cookies",
      cookieMissing: "auth_token or ct0 not found; make sure you are signed in to X",
      cookieFailed: "Failed to sync cookie: ",
      cookieDone: "X cookie synced to the open-Xdownload account pool",
      menuConfig: "Configure server and API token",
      menuPage: "Archive this page to open-Xdownload",
      menuThread: "Archive this thread",
      menuCookie: "Sync the current X cookie to the account pool",
      menuLanguage: "Language: English / 中文",
      menuDiagnose: "Diagnose this page",
      diagnoseHint: "Copy this report (it holds page structure only, no text or account data):",
      broken: "open-Xdownload script error: ",
      archivePost: "Archive this post",
      archiveThread: "Archive this thread",
      promptBase: "open-Xdownload server URL:",
      promptToken: "open-Xdownload API token (oxd_...):",
    },
    zh: {
      needToken: "请先在 open-Xdownload 系统配置中创建 API Token",
      unreachable: "无法连接 open-Xdownload，请确认服务已启动且地址正确",
      badToken: "API Token 无效，请通过脚本菜单重新设置",
      busy: "该目标已有任务在运行，或计划存在冲突",
      httpError: "open-Xdownload 返回错误",
      archive: "归档",
      archiveHint: "发送到 open-Xdownload（按住 Shift 归档完整长串）",
      archiveFailed: "归档失败: ",
      tweetQueued: "推文归档任务已入队",
      threadQueued: "长串归档任务已入队",
      submitted: "已提交到 open-Xdownload",
      account: "open-Xdownload：预览或定时抓取 @",
      scheduledMark: "已定时",
      loading: "正在读取计划…",
      notScheduled: "尚未加入任何计划",
      scheduledIn: "已加入: ",
      previewMedia: "预览媒体",
      previewPosts: "预览推文",
      fetchNow: "立即抓取",
      scheduleNew: "定时：有新推文时",
      scheduleInterval: "定时：每 6 小时",
      addTo: "加入: ",
      removeFrom: "移出: ",
      added: "已加入定时: @",
      removed: "已移出计划: @",
      fetchQueued: "抓取任务已入队: @",
      failed: "失败: ",
      cookieUnsupported: "当前脚本管理器不支持 GM_cookie（需 Tampermonkey Beta 或支持 GM_cookie 的管理器）。请从开发者工具复制 auth_token 和 ct0。",
      cookieRead: "读取 Cookie 失败",
      cookieMissing: "未找到 auth_token 或 ct0，请确认已登录 X",
      cookieFailed: "同步 Cookie 失败: ",
      cookieDone: "X Cookie 已同步到 open-Xdownload 账号池",
      menuConfig: "配置服务器与 API Token",
      menuPage: "归档当前页面到 open-Xdownload",
      menuThread: "归档当前长串 (Thread)",
      menuCookie: "同步当前 X Cookie 到账号池",
      menuLanguage: "语言: English / 中文",
      menuDiagnose: "诊断当前页面",
      diagnoseHint: "请复制此报告（仅含页面结构，不含正文与账号数据）:",
      broken: "open-Xdownload 脚本错误: ",
      archivePost: "归档此推文",
      archiveThread: "归档此长串",
      promptBase: "open-Xdownload 服务器地址:",
      promptToken: "open-Xdownload API Token (oxd_...):",
    },
  };

  function language() {
    const chosen = GM_getValue("oxd_lang", "") || BUILT_LANGUAGE;
    if (chosen === "en" || chosen === "zh") return chosen;
    return /^zh\b/i.test(navigator.language || "") ? "zh" : "en";
  }
  const t = (key) => TEXT[language()][key];

  const problems = [];

  function guard(name, action) {
    try {
      return action();
    } catch (error) {
      const message = name + ": " + (error && error.message ? error.message : error);
      if (!problems.includes(message)) {
        problems.push(message);
        console.error("[open-Xdownload]", name, error);
        if (problems.length === 1) {
          try {
            toast(t("broken") + message);
          } catch {
            // Already reported on the console.
          }
        }
      }
      return undefined;
    }
  }

  // ---- server ------------------------------------------------------------

  const getBase = () => (GM_getValue("oxd_base_url", DEFAULT_BASE) || DEFAULT_BASE).replace(/\/+$/, "");
  const getToken = () => GM_getValue("oxd_api_token", "");

  function configure() {
    const base = window.prompt(t("promptBase"), getBase());
    if (base !== null) GM_setValue("oxd_base_url", base.trim());
    const token = window.prompt(t("promptToken"), getToken());
    if (token !== null) GM_setValue("oxd_api_token", token.trim());
    schedules = null;
  }

  function errorText(status, body) {
    if (status === 401) return t("badToken");
    let message = "";
    try {
      message = JSON.parse(body).error || "";
    } catch {
      // The status alone has to do.
    }
    // The server words its errors in Chinese.
    if (message && (language() === "zh" || !/[㐀-鿿]/.test(message))) return message;
    return status === 409 ? t("busy") : t("httpError") + " (HTTP " + status + ")";
  }

  function call(method, path, payload) {
    if (!getToken()) configure();
    const token = getToken();
    if (!token) return Promise.reject(new Error(t("needToken")));
    return new Promise((resolve, reject) => {
      GM_xmlhttpRequest({
        method,
        url: getBase() + path,
        headers: { "Content-Type": "application/json", Authorization: "Bearer " + token },
        data: payload ? JSON.stringify(payload) : undefined,
        timeout: 30000,
        onload(response) {
          if (response.status < 200 || response.status >= 300) {
            reject(new Error(errorText(response.status, response.responseText)));
            return;
          }
          try {
            resolve(response.responseText ? JSON.parse(response.responseText) : null);
          } catch {
            reject(new Error(t("unreachable")));
          }
        },
        onerror: () => reject(new Error(t("unreachable"))),
        ontimeout: () => reject(new Error(t("unreachable"))),
      });
    });
  }

  // ---- schedules ---------------------------------------------------------

  let schedules = null;

  function loadSchedules() {
    return call("GET", "/api/archive-schedules").then((items) => {
      schedules = Array.isArray(items) ? items : [];
      markScheduled();
      return schedules;
    });
  }

  // Mirrors how the server compares accounts: handle, @handle and profile links are equal.
  function normalize(input) {
    return String(input || "")
      .trim()
      .replace(/^.*?(?:x|twitter)\.com\//i, "")
      .replace(/[/?#].*$/, "")
      .replace(/^@/, "")
      .toLowerCase();
  }

  function plansFor(handle) {
    const name = normalize(handle);
    return (schedules || []).filter((plan) => (plan.items || []).some((item) => item.kind === "user" && normalize(item.input) === name));
  }

  function createPlan(handle, watch) {
    const item = { kind: "user", input: handle, title: "", archiveMode: "both" };
    if (watch) item.watch = {};
    return call("POST", "/api/archive-schedules", {
      name: "@" + handle,
      enabled: true,
      intervalMinutes: watch ? WATCH_MINUTES : INTERVAL_MINUTES,
      items: [item],
    });
  }

  const addToPlan = (plan, handle) =>
    call("POST", "/api/archive-schedules/" + plan.id + "/users", {
      screenName: handle,
      userId: "",
      item: { kind: "user", input: handle, title: "", archiveMode: "both" },
    });

  // A plan cannot be left without targets, so its last account takes the plan with it.
  const removeFromPlan = (plan, handle) =>
    plan.items.length === 1
      ? call("DELETE", "/api/archive-schedules/" + plan.id)
      : call("DELETE", "/api/archive-schedules/" + plan.id + "/users?screenName=" + encodeURIComponent(handle));

  // ---- small UI pieces ---------------------------------------------------

  function element(tag, style, text) {
    const node = document.createElement(tag);
    Object.assign(node.style, style || {});
    if (text) node.textContent = text;
    return node;
  }

  function toast(message) {
    const node = element("div", {
      position: "fixed", right: "20px", bottom: "20px", zIndex: "2147483647", maxWidth: "min(420px, 80vw)",
      background: "#111827", color: "#fff", padding: "10px 14px", borderRadius: "8px",
      fontSize: "13px", lineHeight: "1.5", fontFamily: "system-ui, sans-serif", boxShadow: "0 6px 20px rgba(0,0,0,0.3)",
    }, message);
    node.setAttribute("role", "status");
    node.className = "oxd-toast";
    document.body.appendChild(node);
    setTimeout(() => node.remove(), 4000);
  }

  const ICONS = {
    add: "M12 3v12m0 0 5-5m-5 5-5-5M4 21h16",
    clock: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 7v5l3 2",
    archive: "M3 4h18v5H3zM5 9v11h14V9M10 13h4",
  };

  function icon(shape) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    for (const [name, value] of Object.entries({ viewBox: "0 0 24 24", width: "1em", height: "1em", fill: "none", stroke: "currentColor", "stroke-width": "2", "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true" })) {
      svg.setAttribute(name, value);
    }
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", shape);
    svg.appendChild(path);
    return svg;
  }

  function hoverTint(button, color) {
    const set = (on) => {
      button.style.color = on ? "#1d9bf0" : color();
      button.style.backgroundColor = on ? "rgba(29,155,240,0.12)" : "transparent";
    };
    button.addEventListener("mouseenter", () => set(true));
    button.addEventListener("mouseleave", () => set(false));
    button.addEventListener("focus", () => set(true));
    button.addEventListener("blur", () => set(false));
  }

  // Clicks must not reach X, which would open the post or the profile behind the button.
  function swallow(event) {
    event.preventDefault();
    event.stopPropagation();
  }

  // ---- account menu ------------------------------------------------------

  let closeMenu = () => {};

  function openMenu(anchor, handle, post) {
    closeMenu();
    const menu = element("div", {
      position: "fixed", zIndex: "2147483646", width: "270px", maxHeight: "70vh", overflowY: "auto", padding: "6px",
      background: "#15202b", color: "#f7f9f9", border: "1px solid #38444d", borderRadius: "12px",
      fontSize: "14px", fontFamily: "system-ui, sans-serif", boxShadow: "0 8px 28px rgba(0,0,0,0.45)",
    });
    menu.className = "oxd-menu";
    menu.setAttribute("role", "menu");
    menu.setAttribute("aria-label", "open-Xdownload @" + handle);
    for (const type of ["click", "mousedown", "pointerdown", "keydown"]) {
      menu.addEventListener(type, (event) => event.stopPropagation());
    }

    const run = (action, done) => {
      closeMenu();
      action()
        .then(() => toast(done + handle))
        .catch((error) => toast(t("failed") + error.message))
        .then(() => (schedules === null ? undefined : loadSchedules().catch(() => {})));
    };
    const item = (label, onClick) => {
      const button = element("button", {
        display: "block", width: "100%", padding: "8px 10px", border: "0", borderRadius: "8px", background: "transparent",
        color: "inherit", font: "inherit", textAlign: "left", cursor: "pointer", overflowWrap: "anywhere",
      }, label);
      button.type = "button";
      button.setAttribute("role", "menuitem");
      button.addEventListener("mouseenter", () => { button.style.background = "#22303c"; });
      button.addEventListener("mouseleave", () => { button.style.background = "transparent"; });
      button.addEventListener("click", (event) => { swallow(event); onClick(); });
      menu.appendChild(button);
      return button;
    };
    const preview = (kind) => {
      closeMenu();
      window.open(getBase() + "/preview?kind=" + kind + "&input=" + encodeURIComponent(handle), "_blank", "noopener");
    };

    menu.appendChild(element("div", { padding: "6px 10px 2px", fontWeight: "700" }, "@" + handle));
    const status = element("div", { padding: "0 10px 6px", color: "#8b98a5", fontSize: "12px", overflowWrap: "anywhere" }, t("loading"));
    menu.appendChild(status);
    const first = item(t("previewMedia"), () => preview("user_media"));
    if (post) {
      item(t("archivePost"), () => { closeMenu(); submit("tweet_link", post, t("tweetQueued")); });
      item(t("archiveThread"), () => { closeMenu(); submit("thread", post, t("threadQueued")); });
    }
    item(t("previewPosts"), () => preview("user_tweets"));
    item(t("fetchNow"), () => run(() => call("POST", "/api/jobs", { kind: "user", input: handle, archiveMode: "both" }), t("fetchQueued")));
    menu.appendChild(element("div", { height: "1px", margin: "6px 4px", background: "#38444d" }));

    const showPlans = () => {
      const current = plansFor(handle);
      status.textContent = current.length ? t("scheduledIn") + current.map((plan) => plan.name).join(", ") : t("notScheduled");
      if (current.length === 0) {
        item(t("scheduleNew"), () => run(() => createPlan(handle, true), t("added")));
        item(t("scheduleInterval"), () => run(() => createPlan(handle, false), t("added")));
      }
      for (const plan of schedules) {
        if (current.includes(plan)) item(t("removeFrom") + plan.name, () => run(() => removeFromPlan(plan, handle), t("removed")));
        else item(t("addTo") + plan.name, () => run(() => addToPlan(plan, handle), t("added")));
      }
      place();
    };
    const place = () => {
      const box = anchor.getBoundingClientRect();
      const height = menu.offsetHeight;
      menu.style.left = Math.max(8, Math.min(box.left, window.innerWidth - menu.offsetWidth - 8)) + "px";
      menu.style.top = (box.bottom + height + 8 > window.innerHeight ? Math.max(8, box.top - height - 6) : box.bottom + 6) + "px";
    };

    const onKey = (event) => {
      if (event.key === "Escape") {
        swallow(event);
        closeMenu();
        anchor.focus();
      }
    };
    const onOutside = (event) => {
      if (!menu.contains(event.target) && !anchor.contains(event.target)) closeMenu();
    };
    const onScroll = (event) => {
      if (!menu.contains(event.target)) closeMenu();
    };
    closeMenu = () => {
      menu.remove();
      document.removeEventListener("keydown", onKey, true);
      document.removeEventListener("pointerdown", onOutside, true);
      window.removeEventListener("scroll", onScroll, true);
      closeMenu = () => {};
    };
    document.body.appendChild(menu);
    document.addEventListener("keydown", onKey, true);
    document.addEventListener("pointerdown", onOutside, true);
    window.addEventListener("scroll", onScroll, true);
    place();
    first.focus({ preventScroll: true });
    loadSchedules().then(
      () => { if (menu.isConnected) showPlans(); },
      (error) => { status.textContent = error.message; },
    );
  }

  function paintAccountButton(button) {
    const handle = button.dataset.handle;
    const scheduled = plansFor(handle).length > 0;
    if (button.dataset.scheduled === String(scheduled)) return;
    button.dataset.scheduled = String(scheduled);
    button.replaceChildren(icon(scheduled ? ICONS.clock : ICONS.add));
    button.title = t("account") + handle + (scheduled ? " (" + t("scheduledMark") + ")" : "");
    button.setAttribute("aria-label", button.title);
    button.style.color = scheduled ? "#1d9bf0" : "inherit";
  }

  const markScheduled = () => document.querySelectorAll("button.oxd-account").forEach(paintAccountButton);

  function accountButton(handle) {
    const button = element("button", {
      display: "inline-flex", alignItems: "center", justifyContent: "center", width: "1.35em", height: "1.35em", lineHeight: "1",
      margin: "-0.2em 0 -0.2em 0.3em", padding: "0", border: "0", borderRadius: "999px", background: "transparent", cursor: "pointer",
      verticalAlign: "-0.28em", transition: "background-color 0.15s, color 0.15s",
    });
    hoverTint(button, () => (button.dataset.scheduled === "true" ? "#1d9bf0" : "inherit"));
    button.type = "button";
    button.className = "oxd-account";
    button.dataset.handle = handle;
    button.setAttribute("aria-haspopup", "menu");
    button.addEventListener("click", (event) => { swallow(event); openMenu(button, handle); });
    for (const type of ["mousedown", "pointerdown", "mouseup", "pointerup"]) button.addEventListener(type, (event) => event.stopPropagation());
    paintAccountButton(button);
    return button;
  }

  // ---- injection ---------------------------------------------------------
  //
  // X serves two web apps. The older one marks parts with data-testid, the newer one
  // ("x-web") does not, so everything below relies on structure both share: posts are
  // <article>, their action bar is a role="group", and an account is shown as a <span>
  // holding exactly "@handle" (mentions inside a text are bare links instead).

  const HANDLE = /^@([A-Za-z0-9_]{1,15})$/;
  const STATUS = /^\/[A-Za-z0-9_]+\/status\/\d+/;
  const BIDI_MARKS = /[\u200b-\u200f\u202a-\u202e\u2066-\u2069]/g;

  function decorateAccount(span) {
    if (span.tagName === "A" || span.closest(".oxd-float")) return;
    const match = HANDLE.exec(handleText(span));
    if (!match || span.closest(".oxd-menu, [contenteditable], [role=listbox], [role=menu]")) return;
    const link = span.closest("a");
    // The account switcher is one big button; a control inside it would not work.
    if (!link && span.closest("button")) return;
    const existing = span.querySelector(":scope > button.oxd-account");
    if (existing) {
      if (existing.dataset.handle === match[1]) return;
      existing.remove(); // X reuses nodes for other accounts
    }
    // Inside the text itself: next to it, the button would end up on a line of its own
    // wherever X stacks these parts.
    span.appendChild(accountButton(match[1]));
  }

  const handleText = (node) => node.textContent.replace(BIDI_MARKS, "").trim();
  const isLeaf = (node) => node.childElementCount === 0 || (node.childElementCount === 1 && node.firstElementChild.classList.contains("oxd-account"));

  // The link of the post itself, not of a post quoted inside it.
  function statusPath(article) {
    const links = [...article.querySelectorAll('a[href*="/status/"]')]
      .filter((link) => link.closest("article") === article)
      .map((link) => new URL(link.getAttribute("href"), location.origin).pathname);
    const path = links.find((href) => /^\/[A-Za-z0-9_]+\/status\/\d+\/?$/.test(href)) || links.find((href) => STATUS.test(href)) || location.pathname;
    return STATUS.exec(path);
  }

  function decorateTweet(article) {
    if (article.querySelector("button.oxd-archive") || !statusPath(article)) return;
    const groups = [...article.querySelectorAll('[role="group"]')];
    const group = groups.find((node) => node.querySelector('[data-engagement-action], [data-testid="reply"], [data-testid="like"]')) || groups.pop();
    if (!group) return;
    const button = element("button", {
      display: "inline-flex", alignItems: "center", justifyContent: "center", alignSelf: "center", flexShrink: "0", width: "34px", height: "34px",
      margin: "-7px 0 -7px 2px", padding: "0", border: "0", borderRadius: "999px", background: "transparent", color: "rgb(113,118,123)",
      fontSize: "18px", cursor: "pointer", transition: "background-color 0.15s, color 0.15s",
    });
    button.appendChild(icon(ICONS.archive));
    button.setAttribute("aria-label", t("archive"));
    hoverTint(button, () => "rgb(113,118,123)");
    button.type = "button";
    button.className = "oxd-archive";
    button.title = t("archive") + ": " + t("archiveHint");
    for (const type of ["mousedown", "pointerdown", "mouseup", "pointerup"]) button.addEventListener(type, (event) => event.stopPropagation());
    button.addEventListener("click", (event) => {
      swallow(event);
      const path = statusPath(article);
      if (!path) return;
      const thread = event.shiftKey;
      submit(thread ? "thread" : "tweet_link", location.origin + path[0], t(thread ? "threadQueued" : "tweetQueued"));
    });
    group.appendChild(button);
  }

  function submit(kind, input, done) {
    call("POST", "/api/jobs", { kind, input, archiveMode: "both" })
      .then(() => toast(done))
      .catch((error) => toast(t("archiveFailed") + error.message));
  }

  function decorate() {
    guard("posts", () => document.querySelectorAll("article").forEach((article) => guard("post", () => decorateTweet(article))));
    guard("accounts", () => {
      for (const node of document.querySelectorAll("span, div, bdi")) {
        if (isLeaf(node) && node.textContent.length < 24 && node.textContent.includes("@")) guard("account", () => decorateAccount(node));
      }
    });
    guard("float", decorateFloat);
  }

  // The floating button relies on the address only, so it stays available whatever X does
  // to its markup.
  const NOT_ACCOUNTS = new Set(["home", "explore", "search", "notifications", "messages", "settings", "compose", "hashtag", "i", "login", "logout", "signup", "jobs", "tos", "privacy", "about", "account", "intent", "share", "download", "bookmarks", "lists", "communities", "premium", "verified-choose", "who_to_follow", "connect_people", "help"]);

  function pageTarget() {
    const match = /^\/([A-Za-z0-9_]{1,15})(?:\/|$)/.exec(location.pathname);
    if (!match || NOT_ACCOUNTS.has(match[1].toLowerCase())) return null;
    const post = STATUS.exec(location.pathname);
    return { handle: match[1], post: post ? location.origin + post[0] : "" };
  }

  let floatKey = "";
  let missingSince = 0;

  function decorateFloat() {
    const target = pageTarget();
    let button = document.querySelector("button.oxd-float");
    const key = target ? target.handle + " " + target.post : "";
    const reachable = !target || [...document.querySelectorAll("button.oxd-account")].some((node) => node.dataset.handle.toLowerCase() === target.handle.toLowerCase());
    if (key !== floatKey) {
      floatKey = key;
      missingSince = Date.now();
    }
    if (reachable) missingSince = Date.now();
    // Give the page time to show the account itself before stepping in.
    if (!target || reachable || Date.now() - missingSince < 4000 || !document.body) {
      if (button) button.remove();
      return;
    }
    if (button && button.dataset.key === key) return;
    if (button) button.remove();
    button = element("button", {
      position: "fixed", left: "16px", bottom: "88px", zIndex: "2147483645", display: "flex", alignItems: "center", justifyContent: "center",
      width: "44px", height: "44px", padding: "0", border: "0", borderRadius: "999px", background: "#1d9bf0", color: "#fff",
      fontSize: "20px", cursor: "pointer", boxShadow: "0 2px 10px rgba(0,0,0,0.3)",
    });
    button.type = "button";
    button.className = "oxd-float";
    button.dataset.key = key;
    button.title = t("account") + target.handle;
    button.setAttribute("aria-label", button.title);
    button.setAttribute("aria-haspopup", "menu");
    button.appendChild(icon(ICONS.add));
    button.addEventListener("click", (event) => {
      swallow(event);
      guard("menu", () => openMenu(button, target.handle, target.post));
    });
    document.body.appendChild(button);
  }

  // What the page looks like, without any of its text: enough to adapt to a new layout.
  function diagnose() {
    const shape = (node, depth) => {
      const path = [];
      for (let current = node; current && path.length < depth; current = current.parentElement) {
        const marks = ["role", "data-testid", "data-engagement-action", "data-slot"].filter((name) => current.hasAttribute(name)).map((name) => "[" + name + "=" + current.getAttribute(name) + "]");
        path.push(current.tagName.toLowerCase() + marks.join(""));
      }
      return path.join(" < ");
    };
    const handles = [...document.querySelectorAll("span, div, bdi, a")].filter((node) => isLeaf(node) && HANDLE.test(handleText(node)));
    const article = document.querySelector("article");
    const report = JSON.stringify({
      version: "1.4.0",
      language: language(),
      token: Boolean(getToken()),
      page: pageTarget() ? (pageTarget().post ? "post" : "account") : "other",
      articles: document.querySelectorAll("article").length,
      archive: document.querySelectorAll(".oxd-archive").length,
      account: document.querySelectorAll(".oxd-account").length,
      testids: [...new Set([...document.querySelectorAll("[data-testid]")].map((node) => node.getAttribute("data-testid")))].slice(0, 25),
      handles: handles.slice(0, 4).map((node) => shape(node, 6)),
      groups: article ? [...article.querySelectorAll('[role="group"]')].map((node) => shape(node.lastElementChild || node, 3)) : [],
      statusLinks: document.querySelectorAll('a[href*="/status/"]').length,
      problems,
    });
    window.prompt(t("diagnoseHint"), report);
  }

  let queued = false;
  function schedule() {
    if (queued) return;
    queued = true;
    // A timer rather than an animation frame: frames stop in background tabs.
    setTimeout(() => {
      queued = false;
      guard("decorate", decorate);
    }, 150);
  }

  // ---- menu commands -----------------------------------------------------

  function submitCurrentPage(kindOverride) {
    const url = location.href;
    const kind = kindOverride || (/\/status\/\d+/.test(url) ? "tweet_link" : /\/i\/lists\/\d+/.test(url) ? "list" : "user");
    submit(kind, kind === "user" ? normalize(url) : url, t("submitted"));
  }

  function syncCookies() {
    if (typeof GM_cookie === "undefined" || !GM_cookie.list) {
      window.alert(t("cookieUnsupported"));
      return;
    }
    GM_cookie.list({ domain: ".x.com" }, (cookies, error) => {
      if (error || !cookies) {
        toast(t("cookieRead"));
        return;
      }
      const auth = cookies.find((cookie) => cookie.name === "auth_token");
      const ct0 = cookies.find((cookie) => cookie.name === "ct0");
      if (!auth || !ct0) {
        toast(t("cookieMissing"));
        return;
      }
      call("POST", "/api/x-accounts", { cookie: "auth_token=" + auth.value + "; ct0=" + ct0.value })
        .then(() => toast(t("cookieDone")))
        .catch((failure) => toast(t("cookieFailed") + failure.message));
    });
  }

  // The commands come first: they have to be there even if the page gets in the way.
  guard("menu", () => {
    GM_registerMenuCommand(t("menuConfig"), configure);
    GM_registerMenuCommand(t("menuPage"), () => submitCurrentPage());
    GM_registerMenuCommand(t("menuThread"), () => submitCurrentPage("thread"));
    GM_registerMenuCommand(t("menuCookie"), syncCookies);
    GM_registerMenuCommand(t("menuLanguage"), () => {
      GM_setValue("oxd_lang", language() === "en" ? "zh" : "en");
      location.reload();
    });
    GM_registerMenuCommand(t("menuDiagnose"), diagnose);
  });

  // Watch the document itself: X may replace the whole <html> while it starts up.
  guard("observer", () => new MutationObserver(schedule).observe(document, { childList: true, subtree: true, characterData: true }));
  setInterval(schedule, 3000);
  guard("decorate", decorate);
  guard("schedules", () => {
    if (getToken()) loadSchedules().catch(() => {});
  });
})();
