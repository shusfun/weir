// DEV-only 演示数据：仅供开发环境验证 ObjectContext 多种状态（正常链路 / 控制在线但未实测 / 离线与故障）。
// 生产构建不会打包本文件的调用入口。
import type { HealthBucket, ObjectContextData, ObjectHealthResponse } from "./objects-core";

export type ObjectContextDemoScenario = "normal" | "untested" | "degraded" | "error";

export function buildObjectContextDemo(scenario: ObjectContextDemoScenario): {
  context: ObjectContextData | null;
  health: ObjectHealthResponse | null;
  error?: string;
} {
  const now = Date.now();
  const iso = (minAgo: number) => new Date(now - minAgo * 60_000).toISOString();
  const bucketsFrom = new Date(now - 23 * 3600_000).toISOString();

  if (scenario === "error") {
    return {
      context: null,
      health: null,
      error: "服务暂时不可用：object_context_unavailable",
    };
  }

  if (scenario === "untested") {
    const buckets: HealthBucket[] = Array.from({ length: 24 }, (_, i) => (i < 22 ? "unknown" : "ok"));
    return {
      context: {
        object: { type: "gate", id: 2, name: "东京-备用" },
        state: {
          status: "warning",
          label: "待实测",
          reason: "控制通道在线，但尚未完成节点实测",
          next: ["test"],
          observed_at: iso(1),
        },
        upstream: [],
        downstream: [
          { ref: { type: "node", id: 201, name: "us-vless" }, relation: "serves", label: "VLESS · 443" },
          { ref: { type: "exit", id: 15, name: "美东 HTTP" }, relation: "default" },
        ],
        live: {
          conns: null,
          rate_up: null,
          rate_down: null,
          as_of: null,
        },
        reach: {
          control: "online",
          control_at: iso(0.5),
          probe: "untested",
          probe_at: null,
          probe_reason: "尚未执行过外部连接探测",
        },
        issues: [],
      },
      health: {
        buckets_from: bucketsFrom,
        bucket_seconds: 3600,
        items: [{ key: "2", buckets }],
      },
    };
  }

  if (scenario === "degraded") {
    const buckets: HealthBucket[] = [
      "ok", "ok", "ok", "ok", "ok", "ok",
      "degraded", "degraded", "ok", "ok", "ok", "ok",
      "ok", "down", "down", "degraded", "ok", "unknown",
      "unknown", "ok", "degraded", "down", "down", "degraded",
    ];
    return {
      context: {
        object: { type: "link", id: 1, owner: 1, name: "主力手机订阅" },
        state: {
          status: "failed",
          label: "实测异常",
          reason: "入口 VPS 东京 01 实测失败，请核对端口与出口",
          next: ["open_gate"],
          observed_at: iso(2),
        },
        upstream: [
          { ref: { type: "user", id: 1, name: "alice" }, relation: "grant", label: "所属用户" },
        ],
        downstream: [
          { ref: { type: "node", id: 101, name: "tokyo-vless" }, relation: "grant" },
          { ref: { type: "exit", id: 12, name: "日本住宅" }, relation: "route" },
        ],
        live: {
          conns: 4,
          rate_up: 128 * 1024,
          rate_down: 1_840 * 1024,
          as_of: iso(1),
        },
        reach: {
          control: "online",
          control_at: iso(0.3),
          probe: "failed",
          probe_at: iso(4),
          probe_reason: "TCP 握手超时（3000ms）",
        },
        issues: [
          {
            at: iso(4),
            kind: "node.probe_failed",
            summary: "节点 tokyo-vless 实测超时，控制通道仍在线",
            trace_id: "4bf92f3577b34da6a3ce929d0e0e4736",
            ref: { type: "node", id: 101, name: "tokyo-vless" },
          },
          {
            at: iso(62),
            kind: "exit.apply_failed",
            summary: "出口 日本住宅 下发回执异常",
            trace_id: "7a1c0e889b2d41e09c13f02a5b6d8e11",
            ref: { type: "exit", id: 12, name: "日本住宅" },
          },
        ],
        route_chain: [
          {
            client: "上海 · iPhone",
            gate: { type: "gate", id: 1, name: "东京 01" },
            node: { type: "node", id: 101, name: "tokyo-vless" },
            exit: { type: "exit", id: 12, name: "日本住宅" },
            rate: 1_840 * 1024,
          },
          {
            client: "深圳 · MacBook",
            gate: { type: "gate", id: 2, name: "洛杉矶 02" },
            node: { type: "node", id: 201, name: "la-hy2" },
            exit: null,
            rate: 240 * 1024,
          },
        ],
      },
      health: {
        buckets_from: bucketsFrom,
        bucket_seconds: 3600,
        items: [{ key: "1", buckets }],
      },
    };
  }

  const buckets: HealthBucket[] = [
    "ok", "ok", "ok", "ok", "ok", "ok",
    "ok", "ok", "ok", "degraded", "ok", "ok",
    "ok", "ok", "ok", "ok", "ok", "ok",
    "ok", "ok", "ok", "ok", "ok", "ok",
  ];
  return {
    context: {
      object: { type: "link", id: 1, owner: 1, name: "主力手机订阅" },
      state: {
        status: "ok",
        label: "运行正常",
        reason: "控制通道在线，最近一次实测通过",
        next: [],
        observed_at: iso(1),
      },
      upstream: [
        { ref: { type: "user", id: 1, name: "alice" }, relation: "grant", label: "所属用户" },
      ],
      downstream: [
        { ref: { type: "node", id: 101, name: "tokyo-vless" }, relation: "grant" },
        { ref: { type: "node", id: 102, name: "la-hy2" }, relation: "grant" },
        { ref: { type: "exit", id: 11, name: "东京直出" }, relation: "default" },
      ],
      live: {
        conns: 18,
        rate_up: 512 * 1024,
        rate_down: 9_620 * 1024,
        as_of: iso(0.2),
      },
      reach: {
        control: "online",
        control_at: iso(0.2),
        probe: "ok",
        probe_at: iso(3),
      },
      issues: [
        {
          at: iso(185),
          kind: "config.reload",
          summary: "配置热更新完成，未重启内核",
          trace_id: "90a8c2e1f4d34b6ca91234567890abcd",
        },
      ],
      route_chain: [
        {
          client: "上海 · iPhone",
          gate: { type: "gate", id: 1, name: "东京 01" },
          node: { type: "node", id: 101, name: "tokyo-vless" },
          exit: { type: "exit", id: 11, name: "东京直出" },
          rate: 9_620 * 1024,
        },
        {
          client: "北京 · MacBook",
          gate: { type: "gate", id: 2, name: "洛杉矶 02" },
          node: { type: "node", id: 102, name: "la-hy2" },
          exit: { type: "exit", id: 15, name: "美东 HTTP" },
          rate: 2_150 * 1024,
        },
        {
          client: "深圳 · iPad",
          gate: { type: "gate", id: 1, name: "东京 01" },
          node: { type: "node", id: 101, name: "tokyo-vless" },
          exit: { type: "exit", id: 11, name: "东京直出" },
          rate: null,
        },
      ],
    },
    health: {
      buckets_from: bucketsFrom,
      bucket_seconds: 3600,
      items: [{ key: "1", buckets }],
    },
  };
}
