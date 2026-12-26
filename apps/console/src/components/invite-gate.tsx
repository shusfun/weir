import { discardChangesConfirm, hasUnsavedChanges, useUnsavedChanges } from "../lib/dirty";
// 添加 VPS：支持普通 VPS（gate）与 Scout 探针（scout）两种角色。
// 普通 VPS 可选「SSH 自动部署」（填登录信息 → 核对主机指纹 → 中心登录执行安装，实时看日志，装完可新建节点）或「复制一次性命令」；
// Scout 探针仅执行无入站只读探测与主动测速，不承载代理节点或内核，通过「复制一次性命令」（附带 --role scout）配对，上线后无需选配置或建节点。
// 登录密码与私钥只用于这一次安装，不保存。
import { useEffect, useId, useState } from "react";
import { useQuery } from "../lib/query";
import {
  Button, CodeBlock, Collapsible, CopyButton, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, DotPulse, Field, FilePicker, Form, InlineMorph, Input, Notice, PasswordInput, Segmented, Step, Steps,
  SwitchField, SwitchGroup, Textarea, useConfirm,
} from "@weir/ui";
import { ShieldCheck } from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import { api, clause } from "../api";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { objectHref } from "../lib/objects";
import { JobByID, type Job } from "./job";
import { useTick, WaitText } from "./wait";
import { liveRefetch, pollingNote, useLive } from "../lib/live";
import { formatHost, maskSensitiveText, maskURLHost, usePrivacy } from "../lib/privacy";
import type { GateRole } from "../lib/models";

type Mode = "ssh" | "command";

// keyProblem：私钥内容一眼能看出不能用的情况（PuTTY 格式、不是 PEM / OpenSSH）；能不能解析由中心判断。
function keyProblem(key: string) {
  const k = key.trimStart();
  if (!k) return "";
  if (k.startsWith("PuTTY-User-Key-File")) return "这是 PuTTY 的 .ppk 私钥：请用 PuTTYgen 的「Conversions → Export OpenSSH key」导出后再选";
  if (!k.startsWith("-----BEGIN")) return "不是 PEM / OpenSSH 私钥（开头应为 -----BEGIN …）";
  return "";
}

export function InviteGate({ open, close, done }: { open: boolean; close: () => void; done: () => void }) {
  const confirm = useConfirm();
  const [role, setRole] = useState<GateRole>("gate");
  const [mode, setMode] = useState<Mode>("ssh");
  const [name, setName] = useState("");
  const effectiveMode: Mode = role === "scout" ? "command" : mode;
  useEffect(() => {
    if (!open) {
      setRole("gate");
      setMode("ssh");
      setName("");
    }
  }, [open]);
  const requestClose = async () => {
    if (!hasUnsavedChanges() || (await confirm(discardChangesConfirm("安装信息尚未保存，关闭后会丢失当前填写内容。")))) {
      close();
    }
  };
  return (
    <Dialog open={open} onOpenChange={(o) => !o && void requestClose()}>
      <DialogContent size="lg">
        <DialogTitle>添加 VPS</DialogTitle>
        <DialogDescription>装好后设备主动连接中心，不开放公网管理端口；登录信息只用于本次安装，不落库保存。</DialogDescription>
        <div className="stack" data-tour="vps-install">
          <Field
            label="设备角色"
            hint={
              role === "scout"
                ? "Scout 探针仅执行无入站只读探测（边缘候选发现与主动测速），不承载代理节点或内核，上线后无需选配置或建节点。"
                : "普通 VPS 可承载代理节点、隐藏中转、落地转发与 Laya 托管，上线后可继续配置节点。"
            }
          >
            <Segmented
              aria-label="设备角色"
              value={role}
              onValueChange={async (v) => {
                const next = v as GateRole;
                if (next === role) return;
                if (!hasUnsavedChanges() || (await confirm({ title: "切换设备角色并放弃当前填写？", confirmText: "切换" }))) {
                  setRole(next);
                  if (next === "scout") setMode("command");
                }
              }}
              options={[
                ["gate", "普通 VPS（Gate）"],
                ["scout", "探针（Scout）"],
              ]}
            />
          </Field>
          {role === "gate" ? (
            <Field
              label="安装方式"
              hint={
                mode === "ssh"
                  ? "仅适用于普通 VPS：中心通过 SSH 登录执行一次安装，装完可直接新建节点。"
                  : "生成一次性配对命令（1 小时有效），自己在目标 VPS 上以 root 执行。"
              }
            >
              <Segmented
                aria-label="安装方式"
                value={mode}
                onValueChange={async (v) => {
                  const next = v as Mode;
                  if (next === mode) return;
                  if (!hasUnsavedChanges() || (await confirm({ title: "切换安装方式并放弃当前填写？", confirmText: "切换" }))) {
                    setMode(next);
                  }
                }}
                options={[
                  ["ssh", "SSH 自动部署"],
                  ["command", "复制一次性命令"],
                ]}
              />
            </Field>
          ) : (
            <Notice tone="info">
              Scout 探针使用一次性安装命令配对（自动附带 <code>--role scout</code>），不支持 SSH 自动部署与 Laya 托管；上线后仅作无入站只读探测，无需选配置或新建节点。
            </Notice>
          )}
        </div>
        {open && effectiveMode === "ssh" && <SSHInstall name={name} setName={setName} close={() => void requestClose()} done={done} />}
        {open && effectiveMode === "command" && <CommandInstall key={role} role={role} name={name} setName={setName} close={() => void requestClose()} done={done} />}
      </DialogContent>
    </Dialog>
  );
}

function NameField({ name, setName, role = "gate" }: { name: string; setName: (v: string) => void; role?: GateRole }) {
  return (
    <Field
      label="名称"
      name="name"
      required
      hint={role === "scout" ? "例如：电信探针-上海。可随时修改。" : "例如：香港-1。可随时修改。"}
      customError={name && !name.trim() ? "请输入名称" : ""}
    >
      <Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
    </Field>
  );
}

// SSHInstall：填写 → 核对指纹 → 安装中 / 结果。三步在同一个位置切换，按钮不移动。
export function SSHInstall({ name, setName, close, done, gateId = 0, initialHost = "" }: { name: string; setName: (v: string) => void; close: () => void; done: () => void; gateId?: number; initialHost?: string }) {
  const navigate = useNavigate();
  const { masked } = usePrivacy();
  const [host, setHost] = useState(initialHost);
  const [initialName] = useState(name);
  const [prepareLaya, setPrepareLaya] = useState(gateId > 0);
  const [port, setPort] = useState("22");
  const [user, setUser] = useState("root");
  const [auth, setAuth] = useState<"password" | "key">("password");
  const [password, setPassword] = useState("");
  const [key, setKey] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [fileError, setFileError] = useState("");
  const [probe, setProbe] = useState<{ fingerprint: string; key_type: string } | null>(null);
  const [job, setJob] = useState<Job | null>(null);
  const [result, setResult] = useState<Job | null>(null);
  // 表单在子组件里，弹窗找不到它：提交键用 form 属性指向表单（页脚渲染在表单外）
  const formId = useId();
  const target = () => ({ host: host.trim(), port: Number(port) || 22, user: user.trim(), ...(auth === "password" ? { password } : { private_key: key, passphrase }) });
  const check = useFormAction(() => api("/admin/gates/ssh/probe", "POST", { host: host.trim(), port: Number(port) || 22, user: user.trim() }) as Promise<{ fingerprint: string; key_type: string }>, {
    fields: { invalid_ssh_host: "host", ssh_not_public: "host", ssh_unresolved: "host", invalid_ssh_port: "port", invalid_ssh_user: "user" },
    onSuccess: setProbe,
    wait: () => ({ label: `正在从中心连接 ${host.trim()}:${Number(port) || 22} 并读取主机指纹`, max: 15 }),
  });
  const install = useFormAction(() => api("/admin/gates/ssh/install", "POST", { ...target(), name: name.trim(), fingerprint: probe?.fingerprint, gate_id: gateId, prepare_laya: prepareLaya }) as Promise<{ job: Job }>, {
    fields: { invalid_ssh_key: "key", ssh_key_passphrase_required: "passphrase", ssh_auth_required: auth === "password" ? "password" : "key", invalid_name: "name" },
    onSuccess: (r) => setJob(r.job),
  });
  useConsoleContext({
    dialog: { title: "添加 VPS", step: job ? "正在安装" : probe ? "核对主机指纹" : "填写 SSH 登录信息" },
    form: [
      ...(gateId ? [] : [field("role", "角色", "gate")]),
      field("name", "名称", name), field("host", "地址", host), field("port", "SSH 端口", port), field("user", "用户名", user), field("auth", "登录方式", auth === "password" ? "密码" : "私钥"),
      field("password", "登录密码", password, true), field("private_key", "私钥", key, true),
    ],
  });
  useUnsavedChanges(!job && Boolean(name !== initialName || host !== initialHost || port !== "22" || user !== "root" || prepareLaya !== (gateId > 0) || password || key || passphrase));
  const restart = () => { setJob(null); setResult(null); setProbe(null); install.reset(); check.reset(); };
  const step = result?.status === "done" ? 4 : job ? 3 : probe ? 2 : 1;
  const steps = (
    <Steps orientation="horizontal" aria-label="添加 VPS">
      <Step index={0} label="连接方式" status={step > 1 ? "complete" : "current"} />
      <Step index={1} label="SSH 登录" status={step > 2 ? "complete" : step === 2 ? "current" : "upcoming"} />
      <Step index={2} label="安装与上线" status={step > 3 ? "complete" : step === 3 ? "current" : "upcoming"} />
      <Step index={3} label="选择用途" status={step === 4 ? "current" : "upcoming"} caption="创建首个节点或稍后配置" />
    </Steps>
  );
  if (job) {
    const gid = result?.status === "done" ? Number(result.result?.gate_id) : 0;
    return (
      <div className="stack">
        {steps}
        <JobByID id={job.id} initial={job} openLogs onFinish={(j) => { setResult(j); if (j.status === "done") done(); }} />
        {result?.status === "done" && <Notice tone="ok">执行端已就绪。{gid ? <Link className="underline" to={objectHref({ type: "gate", id: gid })} onClick={close}>打开这台 VPS</Link> : null}，接下来可以在这台 VPS 上创建首个节点。</Notice>}
        {result && result.status !== "done" && <Notice tone="warn">操作未完成：{result.error}。可以改登录信息后重试，或换「复制安装命令」自己执行。</Notice>}
        <DialogFooter>
          {result && result.status !== "done" && <Button variant="outline" onClick={restart}>重新填写</Button>}
          {result?.status === "done" && gid > 0 ? (
            <>
              <Button variant="outline" onClick={close}>稍后配置</Button>
              <Button onClick={() => { close(); navigate(`/gates?new=${gid}`); }}>去新建节点</Button>
            </>
          ) : (
            <Button variant={result ? "default" : "outline"} onClick={close}>{result ? "完成" : "在后台继续"}</Button>
          )}
        </DialogFooter>
      </div>
    );
  }
  if (probe) {
    return (
      <Form id={formId} busy={install.busy} errors={install.errors} onSubmit={() => void install.submit()}>
        {steps}
        <Notice role="status">
          <ShieldCheck className="inline size-4" /> 第一次连接 <strong>{formatHost(host, masked)}:{port}</strong>，主机公钥（{probe.key_type}）的指纹是：
          <CodeBlock className="mt-2 block break-all">{probe.fingerprint}</CodeBlock>
          <small className="mt-1 block">在 VPS 控制台或已登录的终端里运行 <code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> 可以核对。指纹对得上再安装；安装时指纹变了会立即中止。</small>
        </Notice>
        <DialogFooter error={install.error}>
          <Button type="button" variant="ghost" disabled={install.busy} onClick={() => setProbe(null)}>上一步</Button>
          <Button type="submit" form={formId} busy={install.busy} busyText="正在启动…">指纹无误，开始安装</Button>
        </DialogFooter>
      </Form>
    );
  }
  return (
    <Form id={formId} busy={check.busy} errors={check.errors} onSubmit={() => void check.submit()}>
      {steps}
      {gateId ? (
        <Notice>只准备「{name}」的 Laya 部署权限；先核对设备身份，不重新配对。</Notice>
      ) : (
        <>
          <NameField name={name} setName={setName} />
          <Collapsible title="高级选项">
            <SwitchGroup>
              <SwitchField placement="end" label="同时准备 Laya 部署环境" description="上线后可直接作推理节点，不要求先建代理节点" checked={prepareLaya} onCheckedChange={setPrepareLaya} />
            </SwitchGroup>
          </Collapsible>
        </>
      )}
      <div className="grid min-w-0 gap-x-[var(--weir-space-3)] gap-y-[var(--weir-gap-9)] sm:grid-cols-[minmax(0,1fr)_101px_141px]">
        <Field label="VPS 地址" name="host" required hint="公网 IP 或域名">
          <Input required value={host} placeholder="203.0.113.10" onChange={(e) => setHost(e.target.value)} autoComplete="off" />
        </Field>
        <Field label="端口" name="port" required>
          <Input inputMode="numeric" value={port} onChange={(e) => setPort(e.target.value.replace(/\D/g, ""))} />
        </Field>
        <Field label="用户名" name="user" required hint="非 root 走 sudo">
          <Input required value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" />
        </Field>
      </div>
      <Field label="认证方式">
        <Segmented size="sm" aria-label="登录方式" value={auth} onValueChange={setAuth} options={[["password", "SSH 密码"], ["key", "SSH 私钥"]]} />
      </Field>
      {auth === "password" ? (
        <Field label="登录密码" name="password" required>
          <PasswordInput value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" />
        </Field>
      ) : (
        <>
          {/* 选文件时的问题马上显示（error 是外部错误，不等失焦）；不能用的文件不填进私钥框 */}
          <Field label="导入私钥文件" name="keyfile" error={fileError} hint="仅在浏览器本地读取内容填入下方输入框，不单独上传文件">
            <FilePicker accept=".pem,.key,.txt" anyType maxBytes={16 * 1024} onError={setFileError}
              onFile={async (f) => {
                const text = await f.text();
                const problem = keyProblem(text);
                setFileError(problem ? `${f.name}：${problem}` : "");
                if (!problem) setKey(text);
              }}>
              选择私钥文件，或拖到这里
            </FilePicker>
          </Field>
          <Field label="私钥全文" name="key" required customError={keyProblem(key)} hint="支持 OpenSSH、RSA、EC、PKCS#8；不支持 PuTTY .ppk">
            <Textarea rows={4} className="font-mono text-meta" value={key} onChange={(e) => setKey(e.target.value)} spellCheck={false} />
          </Field>
          <Field label="私钥口令（可选）" name="passphrase" hint="私钥未加密可留空">
            <PasswordInput value={passphrase} onChange={(e) => setPassphrase(e.target.value)} autoComplete="off" />
          </Field>
        </>
      )}
      <DialogFooter error={check.error} status={check.wait && <WaitText wait={check.wait} />}>
        <Button type="button" variant="ghost" disabled={check.busy} onClick={close}>取消</Button>
        <Button type="submit" form={formId} busy={check.busy} busyText="正在连接…">连接并核对指纹</Button>
      </DialogFooter>
    </Form>
  );
}

function CommandInstall({
  role,
  name,
  setName,
  close,
  done,
}: {
  role: GateRole;
  name: string;
  setName: (v: string) => void;
  close: () => void;
  done: () => void;
}) {
  const { masked } = usePrivacy();
  const [command, setCommand] = useState("");
  const [pairing, setPairing] = useState("");
  const [issuedRole, setIssuedRole] = useState<GateRole>(role);
  const [copyError, setCopyError] = useState("");
  const formId = useId();
  const invite = useFormAction(
    () =>
      api("/admin/gates/invite", "POST", { name: name.trim(), role }) as Promise<{
        command: string;
        pairing: string;
        role?: GateRole;
      }>,
    {
      fields: { invalid_name: "name" },
      onSuccess: (res) => {
        setCommand(res.command);
        setPairing(res.pairing);
        setIssuedRole(res.role === "scout" ? "scout" : role);
        done();
      },
    },
  );
  useConsoleContext({
    dialog: { title: "添加 VPS", step: command ? "已生成安装命令" : "填写名称" },
    form: [field("name", "名称", name), field("role", "角色", role)],
  });
  useUnsavedChanges(!command && Boolean(name.trim()));
  if (command)
    return (
      <div className="stack">
        <CodeBlock className="block whitespace-pre-wrap break-all">{maskSensitiveText(command, masked)}</CodeBlock>
        <small className="text-[var(--weir-ink-3)]">
          {issuedRole === "scout"
            ? "在目标设备上以 root 执行（角色：Scout 探针，仅执行无入站只读探测，无需选配置或建节点）；凭证 1 小时内有效且一次性使用。"
            : "在目标 VPS 上以 root 执行（角色：普通 VPS，上线后可新建节点）；凭证 1 小时内有效且一次性使用。"}
        </small>
        {pairing && <PairingProgress digest={pairing} command={command} role={issuedRole} close={close} done={done} />}
        <DialogFooter error={copyError}>
          <Button variant="ghost" onClick={close}>关闭</Button>
          <Button variant="outline" onClick={() => { setCommand(""); setPairing(""); invite.reset(); }}>重新生成</Button>
          <CopyButton value={command} onError={() => setCopyError("复制失败，请手动选择命令复制。")}>复制命令</CopyButton>
        </DialogFooter>
      </div>
    );
  return (
    <Form id={formId} busy={invite.busy} errors={invite.errors} onSubmit={() => void invite.submit()}>
      <NameField name={name} setName={setName} role={role} />
      <DialogFooter error={invite.error}>
        <Button type="button" variant="ghost" disabled={invite.busy} onClick={close}>取消</Button>
        <Button type="submit" form={formId} busy={invite.busy} busyText="正在生成…">生成安装命令</Button>
      </DialogFooter>
    </Form>
  );
}

type Pairing = { state: "waiting" | "paired" | "online" | "expired" | "removed"; gate_id?: number; name?: string };

// PairingProgress：复制安装命令之后的进度，固定占一行：等待执行 → 已配对，等第一次心跳 → 已上线。
// 按凭证的摘要查询（凭证本身不出现在网址里）；事件流连着时配对与第一次心跳由中心提醒，断开时每 3 秒查一次。
// 等了 2 分钟还没有配对，提示在设备上确认它能用 HTTPS 连到中心：连不上中心时这里不会有任何变化。
function PairingProgress({
  digest,
  command,
  role,
  close,
  done,
}: {
  digest: string;
  command: string;
  role: GateRole;
  close: () => void;
  done: () => void;
}) {
  const navigate = useNavigate();
  const live = useLive();
  const { masked } = usePrivacy();
  const [since] = useState(() => Date.now());
  const q = useQuery({
    queryKey: ["pairing", digest],
    queryFn: () => api("/admin/gates/pairing/" + digest) as Promise<Pairing>,
    refetchInterval: (query) => (["online", "expired", "removed"].includes(query.state.data?.state ?? "") ? false : liveRefetch(3000, 60_000)),
  });
  const st = q.data?.state;
  useTick(st !== "online" && st !== "expired" && st !== "removed");
  const secs = Math.round((Date.now() - since) / 1000);
  const origin = command.match(/https:\/\/[^/\s'"]+/)?.[0] ?? "";
  const note = live ? "" : " · " + pollingNote.replace("每秒", "每 3 秒");
  if (q.error) return <Notice tone="bad" role="alert">读取配对进度失败：{clause(q.error)}。<Button size="xs" variant="ghost" onClick={() => void q.refetch()}>重新读取</Button></Notice>;
  if (st === "online")
    return (
      <Notice tone="ok" role="status">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span>
            「{q.data?.name}」（{role === "scout" ? "Scout 探针" : "普通 VPS"}）已上线
            {role === "scout" ? "，仅执行无入站只读探测，无需配置节点。" : "。"}
            <Link className="underline" to={objectHref({ type: "gate", id: q.data!.gate_id! })} onClick={() => { done(); close(); }}>
              {role === "scout" ? "打开探针详情" : "打开这台 VPS"}
            </Link>
            。
          </span>
          {role !== "scout" && (
            <Button size="xs" onClick={() => { done(); close(); navigate(`/gates?new=${q.data!.gate_id!}`); }}>去新建节点</Button>
          )}
        </div>
      </Notice>
    );
  if (st === "expired") return <Notice tone="warn" role="status">这条命令已过期或已经用掉，没有配出设备。点「重新生成」换一条。</Notice>;
  if (st === "removed") return <Notice tone="warn" role="status">配出的设备已被删除。</Notice>;
  const labelPrefix = st === "paired" ? `已配对「${q.data?.name}」，等它第一次心跳` : "等待在目标设备上执行命令";
  return (
    <Notice role="status">
      <div className="flex flex-wrap items-center gap-2">
        <DotPulse tone="accent" label={labelPrefix} />
        <span className="tabular-nums text-meta text-[var(--weir-ink-2)]">
          已等 <InlineMorph value={secs} /> 秒{note}
        </span>
      </div>
      {st !== "paired" && secs >= 120 && origin && (
        <small className="mt-1 block">还没有配对：在设备上运行 <code>curl -sS {maskURLHost(origin, masked)}/healthz</code>，确认它能用 HTTPS 连到中心（防火墙、DNS、证书）；连不上中心时这里不会有任何变化。</small>
      )}
      {st === "paired" && secs >= 150 && <small className="mt-1 block">已配对但还没有心跳：在设备上运行 <code>systemctl status weir-gate</code> 查看 Gate 服务。</small>}
    </Notice>
  );
}
