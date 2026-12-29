import { useEffect, useState } from "react";
import type { ProxyView } from "./core";

export function useIsWideLayout() {
  const [wide, setWide] = useState(() =>
    typeof window !== "undefined" ? window.matchMedia("(min-width: 1280px)").matches : true,
  );
  useEffect(() => {
    const mq = window.matchMedia("(min-width: 1280px)");
    const sync = () => setWide(mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);
  return wide;
}

export function proxyLead(view?: ProxyView, editingLabel?: string) {
  if (!view) return editingLabel ? `正在编辑：${editingLabel} · 客户端下次更新订阅时生效。` : "客户端下次更新订阅时生效。";
  const nodes = view.types.reduce((n, t) => n + t.nodes.length, 0);
  return (
    <span className="weir-sum">
      {editingLabel && <span>正在编辑：<b>{editingLabel}</b></span>}
      <span>订阅含 <b>{nodes}</b> 个自有节点</span>
      <span><b>{view.custom.active_count}</b> 条网站分流</span>
      <span>客户端下次更新订阅时生效</span>
    </span>
  );
}
