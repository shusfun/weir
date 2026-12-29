import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const consoleDir = path.resolve(testDir, "..");
const repoRoot = path.resolve(consoleDir, "..", "..");

const SCAN_ROOTS = [
  { dir: path.join(consoleDir, "src"), labelPrefix: "apps/console/src" },
  { dir: path.join(repoRoot, "packages", "ui", "src"), labelPrefix: "packages/ui/src" },
];

const MAX_LINE_LEN = 160;

// 存量超限文件允许表：{ 仓库相对路径: 基线行数 }。
// 只许变短、不许变长；降到上限以下或文件删除时必须从本表移除。
const LINE_COUNT_ALLOWLIST = {
  "apps/console/src/components/ai-optimization.tsx": 1221,
  "apps/console/src/components/alert-rules.tsx": 434,
  "apps/console/src/components/batch-probe-dialog.tsx": 414,
  "apps/console/src/components/cloudflare-center-access.tsx": 589,
  "apps/console/src/components/cloudflare-settings.tsx": 1143,
  "apps/console/src/components/concurrency-probe-dialog.tsx": 762,
  "apps/console/src/components/draft-confirm.tsx": 781,
  "apps/console/src/components/dsh.tsx": 1039,
  "apps/console/src/components/edge-feeds-panel.tsx": 840,
  "apps/console/src/components/expiry-fields.tsx": 831,
  "apps/console/src/components/gate-delete.tsx": 585,
  "apps/console/src/components/gate-detail.tsx": 899,
  "apps/console/src/components/gate-node-table.tsx": 577,
  "apps/console/src/components/gate-optimize.tsx": 695,
  "apps/console/src/components/gate-server-routes.tsx": 672,
  "apps/console/src/components/gate-traffic.tsx": 605,
  "apps/console/src/components/geo-globe/engine.ts": 1858,
  "apps/console/src/components/geo-globe/globe-view.tsx": 597,
  "apps/console/src/components/geo-globe/layers.ts": 433,
  "apps/console/src/components/geo-globe/projection.ts": 496,
  "apps/console/src/components/geo-map-canvas.tsx": 946,
  "apps/console/src/components/guestbook.tsx": 384,
  "apps/console/src/components/invite-gate.tsx": 422,
  "apps/console/src/components/link-panel.tsx": 1273,
  "apps/console/src/components/node-detail-page.tsx": 1676,
  "apps/console/src/components/node-edit.tsx": 454,
  "apps/console/src/components/node-test.tsx": 505,
  "apps/console/src/components/node-wizard.tsx": 1448,
  "apps/console/src/components/object-context.tsx": 512,
  "apps/console/src/components/relation-detail-dialog.tsx": 394,
  "apps/console/src/components/relation-graph.tsx": 696,
  "apps/console/src/components/relation-model.ts": 1072,
  "apps/console/src/components/scenario-advisor.tsx": 556,
  "apps/console/src/components/scenario-apply-dialog.tsx": 423,
  "apps/console/src/components/self-update.tsx": 682,
  "apps/console/src/components/sub-impact.tsx": 421,
  "apps/console/src/components/subscription-profiles.tsx": 552,
  "apps/console/src/components/subscription-sources.tsx": 703,
  "apps/console/src/components/system-settings.tsx": 638,
  "apps/console/src/components/user-detail-view.tsx": 455,
  "apps/console/src/components/user-geo-hero.tsx": 563,
  "apps/console/src/features/observability/observe-helpers.ts": 435,
  "apps/console/src/lib/concurrency-probe.ts": 542,
  "apps/console/src/lib/core.ts": 1342,
  "apps/console/src/lib/gate-insights.ts": 679,
  "apps/console/src/lib/guide-catalog.ts": 526,
  "apps/console/src/lib/linkmap-demo.ts": 1190,
  "apps/console/src/lib/linkmap.ts": 530,
  "packages/ui/src/board.tsx": 522,
  "packages/ui/src/date-time-picker.tsx": 913,
};

// 存量超 160 字符行允许表：{ 仓库相对路径: 存量超长行数 }。
// 只许变少、不许变多；降到 0 或文件删除时必须从本表移除。
const LONG_LINE_COUNT_ALLOWLIST = {
  "apps/console/src/api.ts": 2,
  "apps/console/src/app.tsx": 3,
  "apps/console/src/components/account-policy.tsx": 17,
  "apps/console/src/components/ai-optimization.tsx": 3,
  "apps/console/src/components/ai-profile.tsx": 14,
  "apps/console/src/components/alert-rules.tsx": 1,
  "apps/console/src/components/appearance-panel.tsx": 8,
  "apps/console/src/components/batch-probe-dialog.tsx": 2,
  "apps/console/src/components/brand-mark.tsx": 2,
  "apps/console/src/components/browser-test.tsx": 8,
  "apps/console/src/components/center-origin.tsx": 1,
  "apps/console/src/components/cert-manager.tsx": 3,
  "apps/console/src/components/chain-exit.tsx": 23,
  "apps/console/src/components/client-catalog.tsx": 3,
  "apps/console/src/components/client-distribution.tsx": 1,
  "apps/console/src/components/client-download.tsx": 8,
  "apps/console/src/components/client-icon.tsx": 1,
  "apps/console/src/components/cloudflare-settings.tsx": 4,
  "apps/console/src/components/concurrency-probe-dialog.tsx": 6,
  "apps/console/src/components/custom-rule-parts.tsx": 3,
  "apps/console/src/components/custom-rules-state.ts": 2,
  "apps/console/src/components/custom-rules.tsx": 32,
  "apps/console/src/components/defense.tsx": 30,
  "apps/console/src/components/diagnostic-export.tsx": 7,
  "apps/console/src/components/diff.tsx": 1,
  "apps/console/src/components/domain-candidates.tsx": 19,
  "apps/console/src/components/draft-confirm.tsx": 1,
  "apps/console/src/components/drivers.tsx": 20,
  "apps/console/src/components/dsh-context.tsx": 1,
  "apps/console/src/components/dsh.tsx": 29,
  "apps/console/src/components/edge-feeds-panel.tsx": 1,
  "apps/console/src/components/exit-probe.tsx": 5,
  "apps/console/src/components/exit-selector.tsx": 3,
  "apps/console/src/components/expiry-fields.tsx": 1,
  "apps/console/src/components/gate-archives.tsx": 1,
  "apps/console/src/components/gate-delete.tsx": 2,
  "apps/console/src/components/gate-detail.tsx": 26,
  "apps/console/src/components/gate-health.tsx": 4,
  "apps/console/src/components/gate-management.tsx": 4,
  "apps/console/src/components/gate-optimize.tsx": 6,
  "apps/console/src/components/gate-rate-history.tsx": 3,
  "apps/console/src/components/gate-server-routes.tsx": 3,
  "apps/console/src/components/gate-version.tsx": 1,
  "apps/console/src/components/geo-globe/globe-view.tsx": 1,
  "apps/console/src/components/geo-map-canvas.tsx": 1,
  "apps/console/src/components/geo-map-detail-dialog.tsx": 2,
  "apps/console/src/components/github-sources.tsx": 12,
  "apps/console/src/components/global-announcement.tsx": 3,
  "apps/console/src/components/guide.tsx": 21,
  "apps/console/src/components/history-charts.tsx": 5,
  "apps/console/src/components/host-operation.tsx": 1,
  "apps/console/src/components/human-verification.tsx": 4,
  "apps/console/src/components/invite-gate.tsx": 12,
  "apps/console/src/components/job-tray.tsx": 1,
  "apps/console/src/components/job.tsx": 1,
  "apps/console/src/components/kernel-diagnostics.tsx": 2,
  "apps/console/src/components/link-panel.tsx": 27,
  "apps/console/src/components/logo-settings.tsx": 1,
  "apps/console/src/components/mainline-bar.tsx": 3,
  "apps/console/src/components/my-exits.tsx": 9,
  "apps/console/src/components/node-catalog.tsx": 9,
  "apps/console/src/components/node-certs.tsx": 12,
  "apps/console/src/components/node-detail-page.tsx": 4,
  "apps/console/src/components/node-detail.tsx": 2,
  "apps/console/src/components/node-edit.tsx": 2,
  "apps/console/src/components/node-summary.tsx": 2,
  "apps/console/src/components/node-test.tsx": 7,
  "apps/console/src/components/node-wizard.tsx": 11,
  "apps/console/src/components/notices.tsx": 3,
  "apps/console/src/components/object-context.tsx": 3,
  "apps/console/src/components/operator-editor.tsx": 6,
  "apps/console/src/components/operator-fields.tsx": 6,
  "apps/console/src/components/probe-location.tsx": 1,
  "apps/console/src/components/proxy-cards.tsx": 1,
  "apps/console/src/components/proxy-group-dialog.tsx": 12,
  "apps/console/src/components/proxy-groups.tsx": 32,
  "apps/console/src/components/proxy-preview.tsx": 2,
  "apps/console/src/components/relation-detail-dialog.tsx": 8,
  "apps/console/src/components/relation-graph.tsx": 3,
  "apps/console/src/components/relation-model.ts": 1,
  "apps/console/src/components/relation-table.tsx": 1,
  "apps/console/src/components/resource-usage.tsx": 3,
  "apps/console/src/components/scenario-advisor.tsx": 1,
  "apps/console/src/components/scenario-apply-dialog.tsx": 1,
  "apps/console/src/components/self-update.tsx": 18,
  "apps/console/src/components/source-gate.tsx": 2,
  "apps/console/src/components/source-picker.tsx": 8,
  "apps/console/src/components/sub-check.tsx": 1,
  "apps/console/src/components/subscription-guide.tsx": 7,
  "apps/console/src/components/subscription-nodes.tsx": 8,
  "apps/console/src/components/subscription-profiles.tsx": 42,
  "apps/console/src/components/subscription-settings.tsx": 10,
  "apps/console/src/components/subscription-sources.tsx": 26,
  "apps/console/src/components/system-settings.tsx": 38,
  "apps/console/src/components/turnstile-settings.tsx": 6,
  "apps/console/src/components/update-watcher.tsx": 3,
  "apps/console/src/components/usage-ranking.tsx": 2,
  "apps/console/src/components/user-detail-view.tsx": 14,
  "apps/console/src/components/user-form.tsx": 13,
  "apps/console/src/components/user-sessions.tsx": 7,
  "apps/console/src/components/workspace.tsx": 7,
  "apps/console/src/features/accounts/code-form.tsx": 9,
  "apps/console/src/features/accounts/code-list.tsx": 11,
  "apps/console/src/features/accounts/grant.tsx": 2,
  "apps/console/src/features/accounts/page.tsx": 13,
  "apps/console/src/features/accounts/plan-form.tsx": 11,
  "apps/console/src/features/accounts/plan-list.tsx": 3,
  "apps/console/src/features/accounts/redeem.tsx": 1,
  "apps/console/src/features/accounts/redemption-history.tsx": 1,
  "apps/console/src/features/accounts/types.ts": 1,
  "apps/console/src/features/ai/laya-discovery.tsx": 7,
  "apps/console/src/features/ai/laya-gate-hosting.tsx": 10,
  "apps/console/src/features/ai/laya-hosting.tsx": 16,
  "apps/console/src/features/observability/health-overview-demo.ts": 2,
  "apps/console/src/features/observability/health-overview.tsx": 16,
  "apps/console/src/features/observability/ops-overview.tsx": 15,
  "apps/console/src/features/observability/security/protection-actions.tsx": 2,
  "apps/console/src/features/observability/system/system-health.tsx": 11,
  "apps/console/src/features/observability/system/worker-policy.tsx": 7,
  "apps/console/src/features/observability/system/worker-statistics.tsx": 2,
  "apps/console/src/features/protection/policy.tsx": 2,
  "apps/console/src/features/subscriptions/probes/profile-probe.tsx": 9,
  "apps/console/src/lib/action.ts": 1,
  "apps/console/src/lib/audit-view.ts": 1,
  "apps/console/src/lib/browser-test.ts": 8,
  "apps/console/src/lib/core.ts": 7,
  "apps/console/src/lib/dirty.ts": 2,
  "apps/console/src/lib/events.ts": 1,
  "apps/console/src/lib/exit-parse.ts": 6,
  "apps/console/src/lib/exits.ts": 1,
  "apps/console/src/lib/guide-events.ts": 1,
  "apps/console/src/lib/import-clients.ts": 2,
  "apps/console/src/lib/linkmap-demo.ts": 55,
  "apps/console/src/lib/models.ts": 1,
  "apps/console/src/lib/node-choices.ts": 1,
  "apps/console/src/lib/query.ts": 3,
  "apps/console/src/lib/subscriptions.ts": 2,
  "apps/console/src/lib/turnstile.ts": 3,
  "apps/console/src/main.tsx": 2,
  "apps/console/src/pages/audit.tsx": 21,
  "apps/console/src/pages/dev-ui.tsx": 18,
  "apps/console/src/pages/edge-pools.tsx": 4,
  "apps/console/src/pages/exits.tsx": 23,
  "apps/console/src/pages/gates.tsx": 8,
  "apps/console/src/pages/kernels.tsx": 26,
  "apps/console/src/pages/linkmap.tsx": 1,
  "apps/console/src/pages/links.tsx": 10,
  "apps/console/src/pages/login.tsx": 6,
  "apps/console/src/pages/my-codes.tsx": 9,
  "apps/console/src/pages/my-nodes.tsx": 4,
  "apps/console/src/pages/observe.tsx": 67,
  "apps/console/src/pages/overview.tsx": 3,
  "apps/console/src/pages/public-pages.tsx": 21,
  "apps/console/src/pages/security.tsx": 5,
  "apps/console/src/pages/setup.tsx": 1,
  "apps/console/src/pages/sub-page.tsx": 7,
  "apps/console/src/pages/system-rows.tsx": 26,
  "apps/console/src/pages/system.tsx": 1,
  "apps/console/src/pages/users.tsx": 16,
  "apps/console/src/proto/data.ts": 27,
  "apps/console/src/proto/nodes.tsx": 22,
  "apps/console/src/proto/overview.tsx": 5,
  "apps/console/src/proto/parts.tsx": 18,
  "apps/console/src/proto/proxies.tsx": 7,
  "apps/console/src/proto/rules.tsx": 10,
  "apps/console/src/proto/sources.tsx": 6,
  "apps/console/src/proto/subs.tsx": 7,
  "apps/console/src/proto/system.tsx": 5,
  "apps/console/src/proto/users.tsx": 20,
  "apps/console/src/shell/navigation.ts": 5,
  "packages/ui/src/badge.tsx": 1,
  "packages/ui/src/board.tsx": 3,
  "packages/ui/src/bouncy-group.tsx": 2,
  "packages/ui/src/breakdown-bar.tsx": 1,
  "packages/ui/src/button.tsx": 2,
  "packages/ui/src/card.tsx": 3,
  "packages/ui/src/chart.tsx": 1,
  "packages/ui/src/checkbox.tsx": 1,
  "packages/ui/src/chip.tsx": 2,
  "packages/ui/src/choice-field.tsx": 2,
  "packages/ui/src/collapsible.tsx": 2,
  "packages/ui/src/confirm.tsx": 2,
  "packages/ui/src/date-time-picker.tsx": 1,
  "packages/ui/src/dialog.tsx": 7,
  "packages/ui/src/display.tsx": 7,
  "packages/ui/src/dot-ring.tsx": 2,
  "packages/ui/src/field.tsx": 2,
  "packages/ui/src/file-picker.tsx": 3,
  "packages/ui/src/flight-routes.tsx": 3,
  "packages/ui/src/folder-grid.tsx": 10,
  "packages/ui/src/glass-folder.tsx": 1,
  "packages/ui/src/globe-background.tsx": 2,
  "packages/ui/src/input-group.tsx": 3,
  "packages/ui/src/input.tsx": 1,
  "packages/ui/src/job.tsx": 4,
  "packages/ui/src/label.tsx": 1,
  "packages/ui/src/land-dots.ts": 1,
  "packages/ui/src/metric-strip.tsx": 1,
  "packages/ui/src/otp-input.tsx": 1,
  "packages/ui/src/overlay-layout.tsx": 1,
  "packages/ui/src/overlay.tsx": 4,
  "packages/ui/src/page.tsx": 4,
  "packages/ui/src/progress.tsx": 1,
  "packages/ui/src/radio-group.tsx": 2,
  "packages/ui/src/scroll-area.tsx": 1,
  "packages/ui/src/segmented.tsx": 3,
  "packages/ui/src/select.tsx": 3,
  "packages/ui/src/skeleton.tsx": 1,
  "packages/ui/src/sortable-list.tsx": 2,
  "packages/ui/src/split-button.tsx": 2,
  "packages/ui/src/squircle.tsx": 1,
  "packages/ui/src/table.tsx": 2,
  "packages/ui/src/tabs.tsx": 3,
  "packages/ui/src/text-link.tsx": 2,
  "packages/ui/src/toast.tsx": 3,
  "packages/ui/src/tooltip.tsx": 1,
  "packages/ui/src/traffic-usage.tsx": 2,
};

function limitFor(relPath) {
  const norm = relPath.replace(/\\/g, "/");
  if (norm.startsWith("packages/ui/src/")) return 500;
  if (norm.startsWith("apps/console/src/lib/")) return 500;
  if (norm.startsWith("apps/console/src/components/")) return 380;
  if (norm.startsWith("apps/console/src/features/")) return 380;
  return null;
}

function walkSourceFiles(dir, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkSourceFiles(full, out);
    } else if (/\.(?:ts|tsx)$/.test(entry.name) && !entry.name.endsWith(".d.ts")) {
      out.push(full);
    }
  }
  return out;
}

function isCommentLine(trimmed) {
  return (
    trimmed.startsWith("//") ||
    trimmed.startsWith("/*") ||
    trimmed.startsWith("*") ||
    trimmed.startsWith("*/") ||
    trimmed.startsWith("{/*")
  );
}

function containsLongUrlString(line) {
  return /["'`]https?:\/\/[^"'`\s]{60,}["'`]/.test(line);
}

function splitLines(text) {
  const normalized = text.replace(/\r\n/g, "\n");
  if (normalized.endsWith("\n")) return normalized.slice(0, -1).split("\n");
  return normalized.length === 0 ? [] : normalized.split("\n");
}

function scanAll() {
  const files = [];
  for (const { dir, labelPrefix } of SCAN_ROOTS) {
    if (!fs.existsSync(dir)) continue;
    for (const abs of walkSourceFiles(dir)) {
      const rel = `${labelPrefix}/${path.relative(dir, abs).replace(/\\/g, "/")}`;
      files.push({ rel, abs });
    }
  }
  files.sort((a, b) => a.rel.localeCompare(b.rel));
  return files;
}

test("源码文件行数棘轮：lib 与 packages/ui ≤ 500，components 与 features ≤ 380，允许表只许变短", () => {
  const files = scanAll();
  const seen = new Set();
  const overLimit = [];
  const grew = [];
  const readyToRemove = [];

  for (const { rel, abs } of files) {
    seen.add(rel);
    const limit = limitFor(rel);
    if (limit === null) continue;
    const lines = splitLines(fs.readFileSync(abs, "utf8")).length;
    if (Object.prototype.hasOwnProperty.call(LINE_COUNT_ALLOWLIST, rel)) {
      const allowed = LINE_COUNT_ALLOWLIST[rel];
      if (lines > allowed) {
        grew.push(`${rel}: ${lines} 行 > 允许表基线 ${allowed} 行`);
      } else if (lines <= limit) {
        readyToRemove.push(`${rel}: ${lines} 行 <= 上限 ${limit} 行，请从允许表删除`);
      }
    } else if (lines > limit) {
      overLimit.push(`${rel}: ${lines} 行 > 上限 ${limit} 行`);
    }
  }

  for (const rel of Object.keys(LINE_COUNT_ALLOWLIST)) {
    if (!seen.has(rel)) {
      readyToRemove.push(`${rel}: 文件已不存在，请从允许表删除`);
    }
  }

  assert.deepEqual(
    { overLimit, grew, readyToRemove },
    { overLimit: [], grew: [], readyToRemove: [] },
    [
      overLimit.length ? `新增超限文件：\n${overLimit.join("\n")}` : "",
      grew.length ? `允许表文件变长：\n${grew.join("\n")}` : "",
      readyToRemove.length ? `请从允许表删除：\n${readyToRemove.join("\n")}` : "",
    ].filter(Boolean).join("\n\n"),
  );
});

test("单行长度棘轮：≤ 160 字符（注释与字符串内长 URL 除外），存量允许表只许变少", () => {
  const files = scanAll();
  const seen = new Set();
  const freshViolations = [];
  const grew = [];
  const readyToRemove = [];

  for (const { rel, abs } of files) {
    seen.add(rel);
    const lines = splitLines(fs.readFileSync(abs, "utf8"));
    const longLines = [];
    for (let i = 0; i < lines.length; i += 1) {
      const line = lines[i];
      if (line.length <= MAX_LINE_LEN) continue;
      if (isCommentLine(line.trim())) continue;
      if (containsLongUrlString(line)) continue;
      longLines.push(`${rel}:${i + 1} (${line.length} 字符)`);
    }
    if (Object.prototype.hasOwnProperty.call(LONG_LINE_COUNT_ALLOWLIST, rel)) {
      const allowed = LONG_LINE_COUNT_ALLOWLIST[rel];
      if (longLines.length > allowed) {
        grew.push(`${rel}: ${longLines.length} 处 > 允许表基线 ${allowed} 处`);
      } else if (longLines.length === 0) {
        readyToRemove.push(`${rel}: 已无超长行，请从允许表删除`);
      }
    } else if (longLines.length > 0) {
      freshViolations.push(...longLines);
    }
  }

  for (const rel of Object.keys(LONG_LINE_COUNT_ALLOWLIST)) {
    if (!seen.has(rel)) {
      readyToRemove.push(`${rel}: 文件已不存在，请从允许表删除`);
    }
  }

  assert.deepEqual(
    { freshViolations, grew, readyToRemove },
    { freshViolations: [], grew: [], readyToRemove: [] },
    [
      freshViolations.length ? `新增超 ${MAX_LINE_LEN} 字符代码行：\n${freshViolations.join("\n")}` : "",
      grew.length ? `允许表超长行数量增加：\n${grew.join("\n")}` : "",
      readyToRemove.length ? `请从允许表删除：\n${readyToRemove.join("\n")}` : "",
    ].filter(Boolean).join("\n\n"),
  );
});
