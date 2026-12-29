import { useFormGuard } from "../lib/dirty";
import { NodeSummary, nodeTitle } from "./node-summary";
// 一个窗口建 / 改用户：账号、额度、周期、按月重置、节点范围、是否允许自建链式代理。
import { useMemo, useState } from "react";
import { Button, CheckboxField, DateTimePicker, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormGrid, FormSection, Input, Notice, PasswordInput, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SwitchField, SwitchGroup, fromLocalInput, localInput } from "@weir/ui";
import { api, clause } from "../api";
import { accountPasswordError, assessAccountPassword, passwordWeakMessage } from "../password";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { fromUnits, isOrdinaryUserAuthorizableNode, toUnits, units, type NodeItem, type Unit, type UserItem } from "../lib/core";
import { useQuery } from "../lib/query";
import { useDryRunConfirm } from "./sub-impact";

// nodesState：节点列表还在读取或读取失败时写明原因，不能显示成「还没有节点」
export type NodesState = { loading: boolean; error?: unknown };
export function UserForm({ value, nodes, nodesState, close, saved }: { value: UserItem | "new" | null; nodes: NodeItem[]; nodesState: NodesState; close: () => void; saved: (u: UserItem) => void }) {
  if (!value) return null;
  return <UserFormDialog key={value === "new" ? "new" : value.id} value={value} nodes={nodes} nodesState={nodesState} close={close} saved={saved} />;
}

function UserFormDialog({ value, nodes, nodesState, close, saved }: { value: UserItem | "new"; nodes: NodeItem[]; nodesState: NodesState; close: () => void; saved: (u: UserItem) => void }) {
  const clientNodes = nodes.filter(isOrdinaryUserAuthorizableNode);
  const allowedIds = new Set(clientNodes.map((n) => n.id));
  const isNew = value === "new";
  const u = isNew ? undefined : value;
  const [initQuota, initUnit] = toUnits(u?.quota ?? 0);
  const [email, setEmail] = useState(u?.email ?? "");
  const [name, setName] = useState(u?.name ?? "");
  const [password, setPassword] = useState("");
  const [quota, setQuota] = useState(initQuota);
  const [unlimited, setUnlimited] = useState(u?.unlimited ?? false);
  const [unit, setUnit] = useState<Unit>(initUnit);
  const [expiry, setExpiry] = useState<string | null>(() => fromLocalInput(localInput(u?.expires_at)));
  const [monthly, setMonthly] = useState(u?.monthly_reset ?? false);
  const [all, setAll] = useState(u?.all_nodes ?? true);
  const [picked, setPicked] = useState<number[]>(u?.node_ids ?? []);
  const effectivePicked = nodesState.loading || nodesState.error ? picked : picked.filter((id) => allowedIds.has(id));
  const [chain, setChain] = useState(u?.allow_chain ?? true);
  const [enabled, setEnabled] = useState(u?.enabled ?? true);
  const [issuerPlans, setIssuerPlans] = useState((u?.code_issuer_plan_ids ?? []).map(String));
  const [issuerLimit, setIssuerLimit] = useState(String(u?.code_issuer_daily_limit ?? 0));
  const plans = useQuery({ queryKey: ["account-plans"], queryFn: () => api("/admin/account-plans") as Promise<{ items: { id: number; name: string; enabled: boolean }[] }> });
  const guard = useFormGuard({ email, name, password, quota, unlimited, unit, expiry, monthly, all, picked, chain, enabled, issuerPlans, issuerLimit }, close);
  const dryRun = useDryRunConfirm();
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [previewAbortError, setPreviewAbortError] = useState("");
  const userFieldErrors: Record<string, string> = { invalid_email: "email", email_taken: "email", weak_password: "password", invalid_password: "password", invalid_quota: "quota", invalid_expires_at: "expiry" };
  const buildPlan = () => ({
    name: name.trim(), quota: fromUnits(quota, unit), unlimited, expires_at: expiry, monthly_reset: monthly,
    all_nodes: all || u?.role === "admin", node_ids: all || u?.role === "admin" ? [] : effectivePicked, allow_chain: chain, enabled,
    code_issuer_plan_ids: issuerPlans.map(Number).filter(Number.isFinite), code_issuer_daily_limit: Math.max(0, Number(issuerLimit) || 0),
  });
  const save = useFormAction(
    () => {
      const plan = buildPlan();
      return (isNew
        ? api("/admin/users", "POST", { ...plan, email: email.trim(), password })
        : api("/admin/users/" + u!.id, "PATCH", { ...plan, password: password || undefined })) as Promise<UserItem>;
    },
    {
      fields: userFieldErrors,
      onSuccess: (u) => { guard.commit(); saved(u); },
    },
  );
  const formBusy = save.busy || dryRun.busy;
  const formErrors = useMemo(() => ({ ...save.errors, ...serverErrors }), [save.errors, serverErrors]);
  const submitUser = () => {
    if (isNew) {
      void save.submit();
      return;
    }
    setServerErrors({});
    setPreviewAbortError("");
    const plan = buildPlan();
    const patchPath = "/admin/users/" + u!.id;
    const patchBody = { ...plan, password: password || undefined };
    void dryRun.runPreview({
      path: patchPath,
      method: "PATCH",
      body: patchBody,
      title: `保存「${name.trim() || u!.name || u!.email}」的修改？`,
      description: "请核对对订阅与 VPS 凭据的影响后再确认保存。",
      confirmText: "确认保存",
      admin: true,
      fieldErrorCodes: Object.keys(userFieldErrors),
      onFieldError: (error) => {
        const fieldName = userFieldErrors[error.code];
        if (fieldName) setServerErrors({ [fieldName]: error.message });
      },
      onPreviewAbort: (error) => {
        setPreviewAbortError(error instanceof Error ? error.message : String(error));
      },
      commit: () => api(patchPath, "PATCH", patchBody) as Promise<UserItem>,
      onSuccess: (updated) => { guard.commit(); saved(updated); },
    });
  };
  // 页面感知：填到哪里（密码只标已填 / 未填），dsh 可以接着这张表拼出草稿
  useConsoleContext({
    dialog: { title: isNew ? "创建用户" : "编辑用户" },
    object: u ? { type: "user", name: u.name || u.email, id: u.id } : undefined,
    form: [
      field("email", "邮箱", email), field("name", "备注名", name), field("password", "密码", password, true),
      field("quota", "额度", unlimited ? "不限" : `${quota} ${unit}`), field("unlimited", "不限额度", unlimited ? "是" : "否"), field("expires_at", "到期", localInput(expiry) || "长期"), field("monthly_reset", "按月重置", monthly ? "是" : "否"),
      field("all_nodes", "全部节点", all ? "是" : "否"), field("node_ids", "选中的节点", clientNodes.filter((n) => effectivePicked.includes(n.id)).map(nodeTitle).join("、")),
      field("allow_chain", "允许自建链式代理", chain ? "是" : "否"), field("enabled", "启用", enabled ? "是" : "否"),
    ],
  });
  return <>
    <Dialog open onOpenChange={(o) => !o && !formBusy && void guard.close()}>
      <DialogContent size="md">
        <DialogTitle>{isNew ? "创建用户" : "编辑用户"}</DialogTitle>
        <DialogDescription>{isNew ? "保存后自动生成一条包含所选节点的订阅链接。" : "修改后相关 VPS 会在数秒内应用新的套餐。"}</DialogDescription>
        <Form busy={formBusy} errors={formErrors} onSubmit={submitUser}>
          <FormSection title="账号信息">
            <FormGrid>
              <Field label="邮箱" name="email">
                <Input type="email" required disabled={!isNew} placeholder="user@example.com" value={email} onChange={(e) => setEmail(e.target.value)} />
              </Field>
              <Field label="备注名">
                <Input maxLength={100} placeholder="例如：朋友 MacBook" value={name} onChange={(e) => setName(e.target.value)} />
              </Field>
            </FormGrid>
            <Field
              label={isNew ? "初始密码（可选）" : "重设密码（可选）"}
              name="password"
              hint={isNew ? "留空自动生成并只显示一次" : "至少 6 个字符；修改后该用户需重新登录"}
              customError={password ? accountPasswordError(password) : ""}
            >
              <PasswordInput autoComplete="new-password" minLength={6} maxLength={72} value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
            {(() => {
              if (!password || accountPasswordError(password)) return null;
              const assessed = assessAccountPassword(password, email);
              return assessed.weak ? (
                <Notice tone="warn" role="status">
                  {passwordWeakMessage(assessed.reason)}
                </Notice>
              ) : null;
            })()}
          </FormSection>

          {!isNew && u?.role === "user" && (
            <FormSection title="兑换码发放">
              <Field label="每日上限" hint="设为 0 表示关闭；按北京时间统计">
                <Input type="number" className="tabular-nums" min="0" max="100000" value={issuerLimit} onChange={(e) => setIssuerLimit(e.target.value)} />
              </Field>
              <Field label="可发放套餐">
                <div className="grid gap-2">
                  {plans.isPending ? (
                    <small className="text-[var(--weir-ink-3)]">正在读取套餐预设…</small>
                  ) : plans.error ? (
                    <div className="flex flex-wrap items-center gap-2 text-fine text-[var(--weir-bad-ink)]">
                      <span>读取套餐预设失败：{clause(plans.error)}</span>
                      <Button type="button" size="xs" variant="outline" className="whitespace-nowrap" onClick={() => void plans.refetch()}>重试</Button>
                    </div>
                  ) : (() => {
                    const enabledPlans = (plans.data?.items ?? []).filter((p) => p.enabled);
                    if (enabledPlans.length === 0) return <small className="text-[var(--weir-ink-3)]">还没有启用的套餐预设。</small>;
                    return enabledPlans.map((p) => <CheckboxField key={p.id} label={p.name} checked={issuerPlans.includes(String(p.id))} onCheckedChange={(checked) => setIssuerPlans((old: string[]) => checked ? [...old, String(p.id)] : old.filter((id: string) => id !== String(p.id)))} />);
                  })()}
                </div>
              </Field>
            </FormSection>
          )}

          <FormSection title="额度与周期">
            <SwitchGroup data-tour="user-plan">
              <SwitchField placement="end" label="不限流量额度" description="关闭后按下方额度执行；0 表示没有可用流量" checked={unlimited} onCheckedChange={setUnlimited} />
              <SwitchField placement="end" label="每月自动重置用量" description="按本周期起始日每月归零" checked={monthly} onCheckedChange={setMonthly} />
            </SwitchGroup>
            <FormGrid>
              <Field label="流量额度" htmlFor="u-quota" name="quota" hint={unlimited ? "已开启不限额度" : "0 表示没有可用流量"}>
                <div className="quota-input">
                  <Input id="u-quota" type="number" className="tabular-nums" min="0" step="any" required disabled={unlimited} value={quota} onChange={(e) => setQuota(e.target.value)} />
                  <Select value={unit} onValueChange={(v) => setUnit(v as Unit)}>
                    <SelectTrigger aria-label="容量单位"><SelectValue>{unit}</SelectValue></SelectTrigger>
                    <SelectContent>{Object.keys(units).map((k) => <SelectItem key={k} value={k}>{k}</SelectItem>)}</SelectContent>
                  </Select>
                </div>
              </Field>
              <Field label="到期时间" name="expiry" hint="留空为长期有效">
                <DateTimePicker value={expiry} onValueChange={setExpiry} placeholder="留空长期有效" clearLabel="清空用户到期时间" />
              </Field>
            </FormGrid>
          </FormSection>

          <FormSection title="节点与权限">
            {u?.role === "admin" && <small className="text-[var(--weir-ink-3)]">管理员账户固定包含全部节点，新建节点自动进入订阅。</small>}
            <SwitchGroup>
              {u?.role !== "admin" && (
                <SwitchField placement="end" label="授权全部节点" description="后续新建节点自动加入；关闭后按列表勾选" checked={all} onCheckedChange={setAll} />
              )}
              <SwitchField placement="end" label="允许自建链式线路" description="允许该用户在「我的落地代理」中挂载自己的落地代理" checked={chain} onCheckedChange={setChain} />
              {!isNew && <SwitchField placement="end" label="账户启用" description="停用后所有订阅链接与连接立即暂停" checked={enabled} onCheckedChange={setEnabled} />}
            </SwitchGroup>
            {!all && u?.role !== "admin" && (
              <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
                <div className="mb-2 flex items-center justify-between gap-2">
                  <span className="text-fine font-semibold text-[var(--weir-ink-2)]">可用节点（已选 {effectivePicked.length}{nodesState.loading ? "" : ` / ${clientNodes.length}`}）</span>
                  {clientNodes.length > 0 && (
                    <Button
                      type="button"
                      variant="link"
                      size="xs"
                      className="h-auto p-0 whitespace-nowrap"
                      onClick={() => setPicked(effectivePicked.length === clientNodes.length ? [] : clientNodes.map((n) => n.id))}
                    >
                      {effectivePicked.length === clientNodes.length ? "清空" : "全选"}
                    </Button>
                  )}
                </div>
                <div className="grid max-h-44 gap-2 overflow-y-auto">
                  {nodesState.error ? <small className="text-[var(--weir-bad-ink)]">读取节点失败：{clause(nodesState.error)}</small> : nodesState.loading ? <small className="text-[var(--weir-ink-3)]">正在读取节点…</small> : clientNodes.length === 0 ? <small className="text-[var(--weir-ink-3)]">还没有可分配的客户端节点。</small> : clientNodes.map((n) => (
                    <CheckboxField
                      key={n.id}
                      label={<NodeSummary node={n} />}
                      checked={effectivePicked.includes(n.id)}
                      onCheckedChange={(v) => setPicked(v ? [...effectivePicked.filter((x) => x !== n.id), n.id] : effectivePicked.filter((x) => x !== n.id))}
                    />
                  ))}
                </div>
              </div>
            )}
          </FormSection>

          <DialogFooter error={previewAbortError || save.error}>
            <Button type="button" variant="ghost" disabled={formBusy} onClick={() => { if (!formBusy) void guard.close(); }}>取消</Button>
            <Button data-tour="user-submit" type="submit" disabled={formBusy} busy={formBusy} busyText={dryRun.previewing ? "正在预演…" : "正在保存…"}>{isNew ? "创建用户" : "保存"}</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
    {dryRun.dialog}
  </>;
}
