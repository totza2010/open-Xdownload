import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import "./index.css";
import "@douyinfe/semi-ui/lib/es/_base/base.css";
import "./lib/i18n";
import { initTheme } from "./lib/theme";
import React from "react";
import { createRoot } from "react-dom/client";
import { ApiError } from "./lib/api";
import { TooltipProvider } from "./components/semi/provider";
import { Toaster } from "./components/semi/toast";
import { hydrateAppQueries, takeAppBootstrap } from "./lib/bootstrap";
import { readRouteState } from "./lib/useRouteState";
import { isQuickShareLaunch } from "./share/launch";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      refetchOnWindowFocus: false,
      // 超时（AbortError）和 401 不重试：前者重试只会再等一个完整超时窗口，
      // 后者已触发 session invalidation，重试不会改变结果。
      retry: (failureCount, error) => {
        if (failureCount >= 1) return false;
        if (error instanceof DOMException && (error.name === "AbortError" || error.name === "TimeoutError")) return false;
        if (error instanceof ApiError && error.status === 401) return false;
        return true;
      },
    },
  },
});
initTheme();

const root = createRoot(document.getElementById("root")!);

// A post shared from the X app gets a small page that queues it and gets out of the way;
// the full app is only loaded for everything else.
if (isQuickShareLaunch()) {
  void import("./share/QuickShare").then(({ QuickShare }) => root.render(<QuickShare />));
} else {
  void startApp();
}

async function startApp() {
  const { default: App } = await import("./App");
  const bootstrap = takeAppBootstrap();
  if (bootstrap) {
    const route = readRouteState();
    hydrateAppQueries(queryClient, bootstrap, route.jobPage, route.jobPageSize);
  }
  root.render(
    <React.StrictMode>
      <QueryClientProvider client={queryClient}>
        {/* Tooltip 的延迟与分组行为需要一个全局 Provider；
            Toaster 只挂一次，命令式 toast.* 由它统一渲染。 */}
        <TooltipProvider>
          <App />
          <Toaster />
        </TooltipProvider>
      </QueryClientProvider>
    </React.StrictMode>,
  );
}

// Installable app: the service worker only caches the app shell and hashed assets.
if (import.meta.env.PROD && "serviceWorker" in navigator) {
  window.addEventListener("load", () => {
    void navigator.serviceWorker.register("/sw.js").catch(() => undefined);
  });
}
