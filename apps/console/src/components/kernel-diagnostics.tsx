import { CodeBlock } from "@weir/ui";

interface KernelVersion {
  version: string;
  arches: Record<string, boolean>;
  center_binaries?: Record<string, boolean>;
  default: boolean;
  pinned_by: string[] | null;
  running_on: string[] | null;
  pinned_refs?: { id: number; name: string }[];
  running_refs?: { id: number; name: string }[];
  driver?: string;
  driver_error?: string;
}

export interface KernelInfo {
  default: string;
  arches: string[];
  versions: KernelVersion[];
  center_running?: string | null;
}

// KernelDiagnostics 显示 VPS 上某个内核的运行状态、日志分类计数与最近日志（IP 已遮盖）。
export function KernelDiagnostics({ result }: { result: { running?: boolean; version?: string; counts?: Record<string, number>; tail?: string[]; truncated?: boolean } }) {
  return (
    <div className="stack">
      <small>{result.running ? "运行中" : "未运行"}{result.version ? ` · ${result.version}` : ""}{result.counts ? " · " + Object.entries(result.counts).map(([k, v]) => `${k} ${v}`).join("，") : ""}</small>
      <CodeBlock className="block max-h-64 overflow-auto whitespace-pre text-meta">{(result.tail ?? []).join("\n") || "（没有日志）"}</CodeBlock>
      {result.truncated && <small className="text-[var(--weir-ink-3)]">只显示最近 50 行。</small>}
    </div>
  );
}
