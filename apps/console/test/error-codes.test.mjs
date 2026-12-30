import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(testDir, "../../..");
const centerDir = path.join(repoRoot, "internal/center");
const apiPath = path.join(repoRoot, "apps/console/src/api.ts");

// 仅经 /api/v1/agent/（Gate Agent ↔ 中心协议）可达的错误码白名单。
// 这些错误码不会返回给控制台浏览器会话。
const AGENT_ONLY_CODES = new Set([
  // gate_agent.go / gate_pair.go / gate_heartbeat.go / gate_meter.go / gate_follow.go / gate_relay.go
  "action_failed",
  "auth_unavailable",
  "challenge_invalid",
  "chunk_too_large",
  "device_already_registered",
  "device_not_active",
  "heartbeat_unavailable",
  "invalid_device",
  "invalid_gate_state",
  "invalid_heartbeat",
  "invalid_meter",
  "invalid_offset",
  "invalid_upload_progress",
  "meter_failed",
  "meter_full_baseline_required",
  "pair_role_mismatch",
  "pair_token_invalid",
  "relay_storage_unavailable",
  "signature_invalid",
  "task_lease_lost",
  "uot_ack_failed",
  "upload_not_found",
  "upload_too_large",
  // file_distribution.go（Agent 拉取内核/netbucket/分发资源）
  "asset_preparing",
  "distribution_unavailable",
  "kernel_archive_not_found",
  "netbucket_invalid",
  "netbucket_not_found",
  // worker_channel.go（Agent 任务通道）
  "capabilities_required",
  "capabilities_update_failed",
  "cert_sync_unavailable",
  "config_unavailable",
  "execution_unavailable",
  "invalid_kernel_result",
  "invalid_network_result",
  "invalid_probe_result",
  "invalid_relay_result",
  "invalid_task_error",
  "invalid_task_progress",
  "invalid_task_result",
  "invalid_trace_result",
  "invalid_worker_payload",
  "task_decryption_failed",
  "task_encryption_failed",
  "task_operation_unknown",
  "task_schema_invalid",
  "task_update_failed",
  "unsupported_agent_protocol",
  "worker_resources_unavailable",
  "worker_unavailable",
  // edge_score.go（仅 POST /api/v1/agent/edge-observations 上报可达的码）
  "edge_obs_save_failed",
  "gate_id_mismatch",
  "invalid_edge_obs_batch",
  "scout_cannot_report_edge_obs",
  "unknown_edge_link_tag",
  // live.go / client_geo.go（仅 Agent 上报/拉取 GeoIP 资源可达）
  "scout_cannot_report_client_geo",
  "scout_geoip_disabled",
  "geoip_asset_not_found",
  "geoip_asset_not_ready",
  "geoip_unavailable",
  // 中心启动/未构建前端/安装前占位（控制台未加载或非 API JSON 场景）
  "frontend_not_built",
]);

// 后端动态拼接错误码前缀的完整展开表。
// 如新增前缀，请同步在这里展开或改用字面量错误码。
const EXPANDED_PREFIXES = {
  "client_auth.go:\"subscription_\"+state": [
    "subscription_not_started",
    "subscription_expired",
    "subscription_disabled",
  ],
  "proxy_groups.go:\"invalid_group_\"+field": [
    "invalid_group_name",
    "invalid_group_kind",
    "invalid_group_members",
    "invalid_group_selector",
    "invalid_group_tolerance_ms",
    "invalid_group_interval_seconds",
  ],
  "sub.go:\"subscription_\"+state": [
    "subscription_not_started",
    "subscription_expired",
  ],
  "subscriptions.go:\"invalid_\"+subscriptionRenderingField(err)": [
    "invalid_dns_mode",
    "invalid_custom_dns",
    "invalid_region_overrides",
  ],
  "subscription_filters.go:\"invalid_\"+name": [
    "invalid_filter_include",
    "invalid_filter_exclude",
  ],
};

function parseApiMessages(source) {
  const start = source.indexOf("const messages");
  assert.ok(start >= 0, "未找到 apps/console/src/api.ts 中的 messages 表");
  const end = source.indexOf("};", start);
  assert.ok(end > start, "messages 表缺少结束符号 };");
  const block = source.slice(start, end);
  const map = new Map();
  // 支持单行单键与单行多键（key: "中文", key2: "中文"）
  for (const m of block.matchAll(/(?:^|[\s,{])([a-z0-9_]+|"[^"]+")\s*:\s*"((?:[^"\\]|\\.)*)"/g)) {
    const key = m[1].replace(/^"|"$/g, "");
    map.set(key, m[2]);
  }
  return map;
}

function collectCenterErrorCodes() {
  const literalCall = /\b(?:failure|failDetail|failInternal|failFields|failExtra)\s*\([^,\n]+,\s*[^,\n]+,\s*"([^"]+)"(?:\s*\+\s*([A-Za-z0-9_.()]+))?/g;
  const edgeGuardCall = /\bnewEdgeGuardErr\s*\(\s*"([^"]+)"/g;
  const draftExecLiteral = /\bdraftExecError\s*\{[^}]*\bCode\s*:\s*"([^"]+)"/g;
  const draftFailureFallback = /\bdraftFailureCode\s*\([^,\n]+,\s*"([^"]+)"/g;
  const codes = new Map();
  const seenPrefixes = new Set();
  const addCode = (code, fileName) => {
    if (!codes.has(code)) codes.set(code, new Set());
    codes.get(code).add(fileName);
  };

  for (const name of fs.readdirSync(centerDir)) {
    if (!name.endsWith(".go") || name.endsWith("_test.go")) continue;
    const text = fs.readFileSync(path.join(centerDir, name), "utf8");
    for (const m of text.matchAll(literalCall)) {
      const lit = m[1];
      let suffix = m[2]?.trim();
      if (suffix) {
        // 仅去除函数调用末尾多匹配到的右括号（保留平衡括号如 foo(err)）
        const openCount = (suffix.match(/\(/g) ?? []).length;
        const closeCount = (suffix.match(/\)/g) ?? []).length;
        if (closeCount > openCount) suffix = suffix.slice(0, suffix.length - (closeCount - openCount));
        const key = `${name}:"${lit}"+${suffix}`;
        seenPrefixes.add(key);
        const expanded = EXPANDED_PREFIXES[key];
        assert.ok(expanded, `发现未登记的拼接错误码前缀：${key}，请先在 EXPANDED_PREFIXES 中展开其完整集合`);
        for (const c of expanded) {
          addCode(c, name);
        }
      } else {
        addCode(lit, name);
      }
    }
    for (const m of text.matchAll(edgeGuardCall)) {
      addCode(m[1], name);
    }
    for (const m of text.matchAll(draftExecLiteral)) {
      addCode(m[1], name);
    }
    for (const m of text.matchAll(draftFailureFallback)) {
      addCode(m[1], name);
    }
  }
  for (const key of Object.keys(EXPANDED_PREFIXES)) {
    assert.ok(seenPrefixes.has(key), `EXPANDED_PREFIXES 中存在已不存在的拼接前缀：${key}，请清理`);
  }
  return codes;
}

test("internal/center 非 Agent 错误码必须在 api.ts messages 中有中文翻译", () => {
  const messages = parseApiMessages(fs.readFileSync(apiPath, "utf8"));
  const codes = collectCenterErrorCodes();

  const missing = [];
  const notChinese = [];
  for (const [code, files] of [...codes.entries()].sort()) {
    if (AGENT_ONLY_CODES.has(code)) continue;
    const text = messages.get(code);
    if (!text) {
      missing.push(`${code} (${[...files].sort().join(", ")})`);
    } else if (!/[\u4e00-\u9fff]/.test(text)) {
      notChinese.push(`${code} -> "${text}"`);
    }
  }

  assert.equal(
    missing.length,
    0,
    `发现 ${missing.length} 个非 Agent 错误码缺少 api.ts 中文翻译：\n${missing.join("\n")}`,
  );
  assert.equal(
    notChinese.length,
    0,
    `发现 ${notChinese.length} 个错误码翻译不包含中文：\n${notChinese.join("\n")}`,
  );

  // 特别断言关键错误码
  for (const must of [
    "subscription_unavailable",
    "source_refresh_failed",
    "subscription_no_authorized_nodes",
    "invalid_object_type",
    "invalid_keys",
    "passkey_configuration_invalid",
    "unauthorized",
  ]) {
    const val = messages.get(must);
    assert.ok(val && /[\u4e00-\u9fff]/.test(val), `必补错误码缺少中文翻译：${must}`);
  }
});
