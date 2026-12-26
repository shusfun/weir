// 登录会话：本人或管理员查看有效会话并撤销；撤销当前会话后需要重新登录。
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useLiveRefetch, useQuery } from "../lib/query";
import { ActionGroup, Badge, Button, Card, CardContent, Field, Notice, PageState, Pager, SearchInput, SectionHeader, Segmented, SkeletonList, useConfirm } from "@weir/ui";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import { date } from "../lib/models";
import { State } from "./feedback";
interface Session {
  id: string;
  created_at: string;
  ip: string;
  current: boolean;
  mfa: boolean;
  expires_in: number;
}
function formatSessionExpiry(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "即将过期";
  if (seconds >= 86400) {
    const days = Math.floor(seconds / 86400);
    const hours = Math.floor((seconds % 86400) / 3600);
    return hours > 0 ? `约 ${days} 天 ${hours} 小时后过期` : `约 ${days} 天后过期`;
  }
  if (seconds >= 3600) {
    const hours = Math.floor(seconds / 3600);
    const minutes = Math.floor((seconds % 3600) / 60);
    return minutes > 0 ? `约 ${hours} 小时 ${minutes} 分钟后过期` : `约 ${hours} 小时后过期`;
  }
  return `约 ${Math.max(1, Math.ceil(seconds / 60))} 分钟后过期`;
}
interface Directory {
  items: Session[];
  page: number;
  pages: number;
  total: number;
  all_total: number;
  page_size: number;
}
export function UserSessions({ userId, onCurrentRevoked }: { userId?: number; onCurrentRevoked: () => void }) {
  const cache = useQueryClient();
  const confirm = useConfirm();
  const self = userId === undefined;
  const [page, setPage] = useState(1);
  const [search, setSearch] = useState("");
  const [scope, setScope] = useState("all");
  const [notice, setNotice] = useState("");
  const base = self ? "/sessions" : `/admin/users/${userId}/sessions`;
  const key = self ? ["self-sessions"] : ["user-sessions", userId];
  const sessionsInterval = useLiveRefetch(30_000, 120_000);
  const query = useQuery({
    queryKey: [...key, page, search, scope],
    queryFn: () => api(base + "?" + new URLSearchParams({ page: String(page), page_size: "10", q: search, scope })) as Promise<Directory>,
    refetchInterval: sessionsInterval,
  });
  const { run, isBusy } = useRowAction<string>();
  async function revoke(target: Session | "others") {
    const others = target === "others";
    const current = !others && target.current;
    const ok = await confirm({
      title: others ? "撤销其他登录会话？" : "撤销登录会话？",
      description: others
        ? "撤销本次读取时你账户的所有其他会话，保留当前登录。之后新建的登录不在本次范围；其他用户、节点与授权不受影响。"
        : current
          ? "这是当前会话。撤销后需要重新登录。"
          : "此会话将立即失效，其他登录与节点授权不受影响。",
      confirmText: "撤销",
      tone: "danger",
    });
    if (!ok) return;
    setNotice("");
    await run(others ? "others" : target.id, async () => {
      const result = await api(others ? "/sessions/revoke-others" : base + "/" + target.id, others ? "POST" : "DELETE", others ? { confirm: true } : undefined);
      setNotice(others ? `已撤销 ${result.revoked} 个其他会话；当前登录保持有效。` : "已撤销此会话，原登录将立即失效。");
      if (current) {
        cache.clear();
        onCurrentRevoked();
        return;
      }
      setPage(1);
      await cache.invalidateQueries({ queryKey: key });
    }, undefined, { fail: "撤销未确认，请刷新核对后重试" });
  }
  const d = query.data;
  return (
    <Card>
      <CardContent>
        <SectionHeader
          title={self ? "正在登录的设备" : "登录会话"}
          description={self ? "核对来源与登录时间，及时撤销不认识的会话。" : "仅展示此用户的有效会话，撤销不改变节点授权。"}
          actions={
            <ActionGroup wrap={false}>
              <Button variant="outline" size="sm" className="whitespace-nowrap" disabled={query.isFetching || isBusy()} onClick={() => void query.refetch()}>
                刷新会话
              </Button>
              {self && (
                <Button variant="destructive" size="sm" className="whitespace-nowrap" disabled={isBusy() || query.isPending || !!query.error} onClick={() => void revoke("others")}>
                  退出其他设备
                </Button>
              )}
            </ActionGroup>
          }
        />
        {notice && <Notice role="status">{notice}</Notice>}
        <div className="session-filters">
          <Field label="搜索登录来源">
            <SearchInput
              className="w-full"
              placeholder="按 IP 搜索"
              maxLength={100}
              value={search}
              onChange={(e) => {
                setSearch(e.target.value);
                setPage(1);
              }}
              onClear={() => {
                setSearch("");
                setPage(1);
              }}
            />
          </Field>
          {self && (
            <Segmented
              aria-label="会话范围"
              value={scope}
              onValueChange={(v) => {
                setScope(v);
                setPage(1);
              }}
              options={[
                ["all", "全部会话"],
                ["current", "当前会话"],
                ["other", "其他会话"],
              ]}
            />
          )}
        </div>
        {query.isPending || query.error ? (
          <State loading={query.isPending} error={query.error} onRetry={() => void query.refetch()} skeleton={<SkeletonList rows={3} lines={2} />} />
        ) : (
          <>
            <p className="m-0 text-meta tabular-nums text-[var(--weir-ink-2)]">共 {d?.all_total ?? 0} 个有效会话 · 当前匹配 {d?.total ?? 0} 个；每页 10 个。当前登录优先，其余按登录时间排序。</p>
            {!d?.items.length ? (
              <PageState
                size="sm"
                kind="empty"
                title={search || scope !== "all" ? "没有匹配的登录会话。" : "暂无有效登录会话。"}
                action={search || scope !== "all" ? <Button size="sm" variant="outline" className="whitespace-nowrap" onClick={() => { setSearch(""); setScope("all"); setPage(1); }}>清除筛选</Button> : undefined}
              />
            ) : (
              <div className="session-list">
                {d.items.map((session) => (
                  <div className="list-row security-session" key={session.id}>
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <strong className="inline-flex flex-wrap items-center gap-2 font-[family-name:var(--weir-mono)] tabular-nums">
                        <span>{session.ip || "来源未知"}</span>
                        {session.current && (
                          <Badge variant="soft" tone="info">
                            当前会话
                          </Badge>
                        )}
                      </strong>
                      <small className="text-fine text-[var(--weir-ink-3)] tabular-nums">登录于 {date(session.created_at)} · {session.mfa ? "已完成二次验证" : "普通登录"}</small>
                      <small className="text-fine text-[var(--weir-ink-3)] tabular-nums">{formatSessionExpiry(session.expires_in)}</small>
                    </div>
                    <Button variant="destructive" size="sm" className="whitespace-nowrap" disabled={isBusy()} busy={isBusy(session.id)} busyText="正在撤销…" onClick={() => void revoke(session)}>
                      {`撤销${session.current ? "当前" : "此"}会话`}
                    </Button>
                  </div>
                ))}
              </div>
            )}
            {(d?.total ?? 0) > 0 && (
              <Pager variant="inline" name="会话" page={d?.page ?? page} pageSize={d?.page_size ?? 10} total={d?.total} busy={query.isFetching} onPage={setPage} />
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
