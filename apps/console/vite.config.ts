import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import type { Plugin, ProxyOptions } from "vite";

const VIRTUAL_DEV_ACCOUNTS = "virtual:dev-accounts";
const RESOLVED_DEV_ACCOUNTS = `\0${VIRTUAL_DEV_ACCOUNTS}`;
const DEV_ACCOUNTS_PATH = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../../private/dev-accounts.json",
);

function devAccountsPlugin(): Plugin {
  let isServe = false;
  return {
    name: "weir-dev-accounts",
    configResolved(config) {
      isServe = config.command === "serve";
    },
    resolveId(id) {
      if (id === VIRTUAL_DEV_ACCOUNTS) return RESOLVED_DEV_ACCOUNTS;
      return undefined;
    },
    load(id) {
      if (id !== RESOLVED_DEV_ACCOUNTS) return undefined;
      if (!isServe) return "export default [];";
      let raw: string;
      try {
        raw = readFileSync(DEV_ACCOUNTS_PATH, "utf8");
      } catch (err) {
        if ((err as NodeJS.ErrnoException)?.code === "ENOENT") {
          return "export default [];";
        }
        throw err;
      }
      const parsed = JSON.parse(raw) as Record<string, unknown>;
      const list = Object.values(parsed ?? {});
      return `export default ${JSON.stringify(list)};`;
    },
  };
}

const centerProxy: ProxyOptions = {
  target: "http://127.0.0.1:22341",
  configure(proxy) {
    proxy.on("error", (_error, _req, res) => {
      if ("writeHead" in res && !res.headersSent) {
        res.writeHead(502, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: { code: "upstream_unavailable" } }));
      }
    });
  },
};
export default defineConfig({
  plugins: [react(), tailwindcss(), devAccountsPlugin()],
  resolve: {
    alias: {
      cn: new URL(
        "../../packages/ui/src/cn.ts",
        import.meta.url,
      ).pathname.replace(/^\/(\w:)/, "$1"),
    },
  },
  server: {
    host: "127.0.0.1",
    port: 22340,
    strictPort: true,
    proxy: {
      "/api": centerProxy,
      // 安装完成后安装页按 /healthz 判断中心是否已切到正常服务
      "/healthz": centerProxy,
      // 带尾斜杠：避免把前端路由 /subscriptions/* 也代理到中心；浏览器直接打开页面走 SPA，客户端请求与带 target 参数的请求代理到中心
      "/sub/": {
        ...centerProxy,
        bypass(req) {
          const accept = String(req.headers.accept ?? "");
          const url = new URL(req.url ?? "/", "http://127.0.0.1");
          if (accept.includes("text/html") && !url.searchParams.has("target")) {
            return "/index.html";
          }
          return undefined;
        },
      },
    },
  },
  build: {
    outDir: "../weir/static",
    emptyOutDir: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes("/node_modules/three/") || id.includes("\\node_modules\\three\\")) {
            return "three";
          }
          return undefined;
        },
      },
    },
  },
});
