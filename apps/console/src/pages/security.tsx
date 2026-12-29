import { UserSessions } from "../components/user-sessions";
import { useId, useMemo, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../lib/query";
import { QRCodeSVG } from "qrcode.react";
import {
  Badge,
  CodeBlock,
  CopyButton,
  Field as UIField,
  InlineMorph,
  Input,
  InsightBanner,
  Notice,
  OtpInput,
  PageHeader,
  PageState,
  SectionHeader,
  SkeletonList,
  Button,
  Card,
  CardContent,
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
  DialogFooter,
  Form,
  useToast,
} from "@weir/ui";
import { api, clause, fieldErrors, formError, reauthFields, type FormError } from "../api";
import { accountPasswordError, assessAccountPassword, passwordWeakMessage } from "../password";
import { passkey } from "../lib/passkey";
import { date, type Account, type Items } from "../lib/models";
import { TextField } from "../components/form-field";
import { State } from "../components/feedback";
import { field, useConsoleContext } from "../lib/console-context";
import { MaskedQR, usePrivacy } from "../lib/privacy";
import { useIsAdmin } from "../lib/role";

type Passkey = { id: number; created_at: string };
type Action = "totp" | "passkey" | "password" | "disable" | "delete-key";
type Field = "password" | "code" | "next";
// 登录方式卡片：标题 + 需要关注的状态 + 说明 + 操作。状态只在这里说一次，页头不再重复。
function SecurityMethod({
  status = null,
  title,
  description,
  children,
}: {
  status?: ReactNode;
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <Card className="flex h-full flex-col gap-[var(--weir-gap-13)] px-[var(--weir-gap-21)] py-[var(--weir-gap-21)]" aria-label={title}>
      <div className="flex items-center justify-between gap-3">
        <b className="text-subheadline">{title}</b>
        {status}
      </div>
      <p className="m-0 text-meta text-[var(--weir-ink-2)]">{description}</p>
      <div className="mt-auto flex flex-wrap items-center gap-2 pt-1">{children}</div>
    </Card>
  );
}

export function SecurityPage({ loginRequired, embedded = false }: { loginRequired: () => void; embedded?: boolean }) {
  const id = useId(),
    cache = useQueryClient();
  const { masked } = usePrivacy();
  const isAdmin = useIsAdmin();
  const toast = useToast();
  const account = useQuery({ queryKey: ["self-account"], queryFn: () => api("/me") as Promise<Account> });
  const policy = useQuery({
    queryKey: ["public-policy"],
    queryFn: () => api("/public") as Promise<{ totp_enabled: boolean; passkey_enabled: boolean }>,
  });

  const keys = useQuery({
    queryKey: ["self-passkeys"],
    queryFn: () => api("/security/passkeys") as Promise<Items<Passkey>>,
  });
  const [action, setAction] = useState<Action | null>(null),
    [password, setPassword] = useState(""),
    [code, setCode] = useState(""),
    [useRecovery, setUseRecovery] = useState(false),
    [next, setNext] = useState(""),
    [repeat, setRepeat] = useState("");
  const [busy, setBusy] = useState(false),
    [error, setError] = useState<FormError<Field> | null>(null),
    [notice, setNotice] = useState(""),
    [keyId, setKeyId] = useState<number>(),
    [relogin, setRelogin] = useState("");
  const [enrollment, setEnrollment] = useState<{ secret?: string; url?: string; recovery?: string[] }>({});
  const errors = useMemo(() => fieldErrors(error), [error]);
  const nextWeak = useMemo(
    () => (action === "password" && next && !accountPasswordError(next) ? assessAccountPassword(next, account.data?.email ?? "") : null),
    [action, next, account.data?.email],
  );
  const titles: Record<Action, string> = {
    totp: "开启二次验证",
    passkey: "添加通行密钥",
    password: "修改登录密码",
    disable: "停用二次验证",
    "delete-key": "删除通行密钥",
  };
  function clearInputs() {
    setPassword("");
    setCode("");
    setUseRecovery(false);
    setNext("");
    setRepeat("");
  }
  function open(v: Action) {
    clearInputs();
    setError(null);
    setNotice("");
    setEnrollment({});
    setAction(v);
  }
  function close() {
    if (busy || enrollment.recovery) return;
    setAction(null);
    clearInputs();
    setEnrollment({});
    setError(null);
  }
  // 完成后关闭弹窗；需要重新登录的操作给出原因
  function finish(reloginReason?: string) {
    setAction(null);
    clearInputs();
    if (reloginReason) setRelogin(reloginReason);
  }
  async function submit() {
    setBusy(true);
    setError(null);
    try {
      if (action === "totp") {
        if (enrollment.url) {
          const result = await api("/security/totp/confirm", "POST", { code });
          setEnrollment({ recovery: result.recovery_codes });
          clearInputs();
        } else {
          setEnrollment(await api("/security/totp/setup", "POST", { password, code }));
          setCode("");
        }
      } else if (action === "passkey") {
        await passkey("register", undefined, password, code);
        await cache.invalidateQueries({ queryKey: ["self-passkeys"] });
        finish();
        setNotice("通行密钥已添加");
      } else if (action === "password") {
        await api("/security/password", "POST", { password, code, new_password: next });
        finish("密码已更新，所有旧会话已撤销。");
      } else if (action === "disable") {
        await api("/security/totp/disable", "POST", { password, code });
        finish("二次验证已停用，原恢复码和旧会话已失效。");
      } else if (action === "delete-key") {
        await api("/security/passkeys/" + keyId, "DELETE", { password, code });
        finish("通行密钥已删除，所有旧会话已撤销。");
      }
    } catch (e) {
      setError(formError(e, { ...reauthFields, weak_password: "next", password_policy: "next", invalid_password: "next" }));
    } finally {
      setBusy(false);
    }
  }
  useConsoleContext(
    embedded
      ? action
        ? { dialog: { title: titles[action] }, form: [field("password", "当前密码", password, true), field("code", "验证码", code, true), field("next", "新密码", next, true)] }
        : null
      : { page: "账户安全", dialog: action ? { title: titles[action] } : undefined, form: action ? [field("password", "当前密码", password, true), field("code", "验证码", code, true), field("next", "新密码", next, true)] : undefined },
  );
  const showTotpBanner = !embedded && !isAdmin && Boolean(account.data && !account.data.totp_enrolled);
  const totpBannerProgress = policy.error
    ? "暂时无法确认管理员是否开放二次验证，请稍后重试"
    : policy.data && !policy.data.totp_enabled
      ? "管理员尚未开放此方式"
      : "密码泄露了，别人也登不进来";
  const securitySummary = account.data ? (
    <span className="weir-sum">
      <span>通行密钥 {keys.error ? <span className="text-[var(--weir-ink-3)]">未知</span> : keys.isPending ? "读取中" : <b className="tabular-nums">{keys.data?.items?.length ?? 0} 个</b>}</span>
      <span className={account.data.totp_enrolled ? undefined : "text-[var(--weir-warn-ink)]"}>{account.data.totp_enrolled ? "二次验证已开启" : "二次验证未开启"}</span>
      {account.data.password_weak && <span className="text-[var(--weir-warn-ink)]">密码强度偏弱</span>}
    </span>
  ) : "管理登录方式与已登录设备。";
  return (
    <div className="stack">
      {!embedded && <PageHeader size="data" title="账户安全" description={securitySummary} />}
      {notice && <Notice role="status">{notice}</Notice>}
      {account.isPending ? (
        <State loading />
      ) : account.error ? (
        <State error={account.error} onRetry={() => account.refetch()} />
      ) : (
        <>
        {showTotpBanner && (
          <InsightBanner
            laya={false}
            icon="!"
            title="开启二次验证"
            progress={totpBannerProgress}
            className="max-w-[781px]"
            action={
              <Button
                size="sm"
                className="whitespace-nowrap"
                disabled={!policy.data?.totp_enabled}
                onClick={() => open("totp")}
              >
                开启
              </Button>
            }
          />
        )}
        <div className="security-method-grid">
          <SecurityMethod
            status={account.data?.password_weak ? <Badge variant="soft" tone="warn">强度偏弱</Badge> : null}
            title="登录密码"
            description={
              account.data?.password_weak
                ? `${passwordWeakMessage(account.data.password_weak_reason)} 修改后其他设备需要重新登录`
                : "建议和通行密钥一起使用；修改后其他设备需要重新登录"
            }
          >
            <Button size="sm" variant={account.data?.password_weak ? (showTotpBanner ? "outline" : "default") : "ghost"} className="whitespace-nowrap" onClick={() => open("password")}>
              修改密码
            </Button>
          </SecurityMethod>
          <SecurityMethod
            status={account.data?.totp_enrolled ? <Badge variant="soft" tone="ok">已开启</Badge> : <Badge variant="soft" tone="warn">未开启</Badge>}
            title="二次验证"
            description={account.data?.totp_enrolled ? "验证器 App 的 6 位动态码" : "开启后密码泄露了，别人也登不进来"}
          >
            <Button
              size="sm"
              className="whitespace-nowrap"
              variant={account.data?.totp_enrolled || showTotpBanner ? "ghost" : account.data?.password_weak ? "outline" : "default"}
              disabled={!account.data?.totp_enrolled && !policy.data?.totp_enabled}
              onClick={() => open(account.data?.totp_enrolled ? "disable" : "totp")}
            >
              {account.data?.totp_enrolled ? "停用" : "开启"}
            </Button>
            {policy.data && !policy.data.totp_enabled && !account.data?.totp_enrolled && (
              <small className="text-meta text-[var(--weir-ink-3)]">管理员尚未开放此方式</small>
            )}
            {policy.error && !account.data?.totp_enrolled && (
              <small className="text-meta text-[var(--weir-ink-3)]">暂无法确认是否开放</small>
            )}
          </SecurityMethod>
          <SecurityMethod
            status={keys.error ? <Badge variant="soft" tone="bad" title={clause(keys.error)}>读取失败</Badge> : (keys.data?.items?.length ?? 0) > 0 ? <Badge variant="soft" tone="ok" className="tabular-nums">{keys.data!.items.length} 个</Badge> : null}
            title="通行密钥"
            description="用设备的指纹、面容或安全密钥登录"
          >
            <Button size="sm" variant="ghost" className="whitespace-nowrap" disabled={!policy.data?.passkey_enabled} onClick={() => open("passkey")}>
              {(keys.data?.items?.length ?? 0) > 0 ? "再添加一个" : "添加通行密钥"}
            </Button>
            {policy.data && !policy.data.passkey_enabled && <small className="text-meta text-[var(--weir-ink-3)]">管理员尚未开放此方式</small>}
            {policy.error && <small className="text-meta text-[var(--weir-ink-3)]">暂无法确认是否开放</small>}
          </SecurityMethod>
        </div>
        </>
      )}
      {policy.error && <State error={policy.error} onRetry={() => policy.refetch()} />}
      <Card>
        <CardContent>
          <SectionHeader title="已添加的通行密钥" description="删除需要验证身份，并撤销全部会话。" />
          {keys.isPending ? (
            <State loading skeleton={<SkeletonList rows={2} lines={2} />} />
          ) : keys.error ? (
            <State error={keys.error} onRetry={() => keys.refetch()} />
          ) : !keys.data?.items?.length ? (
            <PageState size="sm" kind="empty" title="还没有通行密钥，可添加此设备或安全密钥。" />
          ) : (
            keys.data.items.map((key, i) => (
              <div className="list-row" key={key.id}>
                <div className="flex min-w-0 flex-col gap-0.5">
                  <strong className="tabular-nums">通行密钥 {i + 1}</strong>
                  <small className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)] tabular-nums">绑定于 {date(key.created_at)}</small>
                </div>
                <Button
                  variant="destructive"
                  size="sm"
                  className="whitespace-nowrap"
                  aria-label={`删除通行密钥 ${i + 1}`}
                  onClick={() => {
                    setKeyId(key.id);
                    open("delete-key");
                  }}
                >
                  删除
                </Button>
              </div>
            ))
          )}
        </CardContent>
      </Card>
      <UserSessions onCurrentRevoked={() => setRelogin("当前会话已撤销，请重新登录。")} />
      <Dialog open={!!action} onOpenChange={(v) => !v && close()}>
        <DialogContent size="md">
          <DialogTitle>{action ? titles[action] : "账户安全"}</DialogTitle>
          <DialogDescription>
            {enrollment.recovery
              ? "请离线保存恢复码。关闭本页后无法再次查看。"
              : "操作仅影响你的账户。敏感变更需验证当前密码与已绑定的二次验证。"}
          </DialogDescription>
          {enrollment.recovery ? (
            <div className="stack">
              <div className="recovery-codes">
                {enrollment.recovery.map((value) => (
                  <CodeBlock key={value} className="text-center text-meta">
                    {value}
                  </CodeBlock>
                ))}
              </div>
              <p className="m-0 text-meta text-[var(--weir-ink-2)]">每个恢复码只能使用一次；不要发送给其他人。</p>
              <DialogFooter>
                <CopyButton
                  variant="outline"
                  className="whitespace-nowrap"
                  value={enrollment.recovery.join("\n")}
                  onCopied={() => toast("已复制全部恢复码", { tone: "ok" })}
                  onError={() => toast("复制失败，请手动选择保存", { tone: "warn" })}
                >
                  复制全部恢复码
                </CopyButton>
                <Button
                  className="whitespace-nowrap"
                  onClick={() => {
                    setEnrollment({});
                    setAction(null);
                    loginRequired();
                  }}
                >
                  已保存恢复码，重新登录
                </Button>
              </DialogFooter>
            </div>
          ) : (
            <Form busy={busy} errors={errors} onSubmit={() => void submit()}>
              {enrollment.url ? (
                <>
                  <div className="totp-setup">
                    <MaskedQR masked={masked}>
                      <QRCodeSVG value={enrollment.url} size={180} />
                    </MaskedQR>
                    <div className="flex flex-col gap-2">
                      <strong>扫描二维码</strong>
                      <p className="m-0 text-meta text-[var(--weir-ink-2)]">在身份验证器中添加账户，或手动输入密钥。</p>
                      <div className="flex items-center gap-2">
                        <CodeBlock className="min-w-0 flex-1">{enrollment.secret}</CodeBlock>
                        {enrollment.secret && (
                          <CopyButton size="icon-sm" variant="outline" value={enrollment.secret} aria-label="复制密钥" />
                        )}
                      </div>
                    </div>
                  </div>
                  <UIField label="身份验证器动态码" name="code" htmlFor={id + "confirm-code"}>
                    <OtpInput
                      id={id + "confirm-code"}
                      length={6}
                      mode="numeric"
                      groupSize={3}
                      autoFocus
                      invalid={Boolean(errors?.code)}
                      focusFirstOnInvalid
                      value={code}
                      onValueChange={setCode}
                    />
                  </UIField>
                </>
              ) : (
                <>
                  <TextField
                    name={id + "password"}
                    field="password"
                    label="当前密码"
                    type="password"
                    required
                    value={password}
                    onChange={setPassword}
                    autoComplete="current-password"
                  />
                  {account.data?.totp_enrolled && (
                    <UIField
                      label={useRecovery ? "恢复码" : "二次验证码"}
                      name="code"
                      htmlFor={id + "code"}
                      hint={
                        <Button
                          type="button"
                          variant="link"
                          size="xs"
                          className="h-auto p-0 whitespace-nowrap"
                          onClick={() => {
                            setUseRecovery((v) => !v);
                            setCode("");
                          }}
                        >
                          {useRecovery ? "改用 6 位验证器动态码" : "丢失验证器？改用恢复码"}
                        </Button>
                      }
                    >
                      {useRecovery ? (
                        <Input
                          id={id + "code"}
                          autoComplete="one-time-code"
                          required
                          placeholder="输入 16 位一次性恢复码"
                          value={code}
                          onChange={(e) => setCode(e.target.value.trim())}
                        />
                      ) : (
                        <OtpInput
                          id={id + "code"}
                          length={6}
                          mode="numeric"
                          groupSize={3}
                          invalid={Boolean(errors?.code)}
                          focusFirstOnInvalid
                          value={code}
                          onValueChange={setCode}
                        />
                      )}
                    </UIField>
                  )}
                  {action === "password" && (
                    <>
                      <TextField
                        name={id + "new"}
                        field="next"
                        label="新密码"
                        hint="至少 6 个字符。"
                        type="password"
                        required
                        customError={next ? accountPasswordError(next) : ""}
                        value={next}
                        onChange={setNext}
                      />
                      {nextWeak?.weak && (
                        <Notice tone="warn" role="status">
                          {passwordWeakMessage(nextWeak.reason)}
                        </Notice>
                      )}
                      <TextField
                        name={id + "repeat"}
                        label="再次输入新密码"
                        type="password"
                        required
                        customError={repeat && repeat !== next ? "两次输入的新密码不一致" : ""}
                        value={repeat}
                        onChange={setRepeat}
                      />
                    </>
                  )}
                </>
              )}
              {error && !error.field && <Notice tone="bad">{error.message}</Notice>}
              <DialogFooter>
                <Button type="button" variant="ghost" className="whitespace-nowrap" disabled={busy} onClick={close}>
                  取消
                </Button>
                <Button
                  type="submit"
                  className="whitespace-nowrap"
                  variant={action === "delete-key" || action === "disable" ? "destructive" : "default"}
                  disabled={busy}
                  busy={busy}
                >
                  {enrollment.url
                      ? "确认开启"
                      : action === "totp"
                        ? "生成绑定二维码"
                        : action === "passkey"
                          ? "继续添加通行密钥"
                          : action === "password"
                            ? "确认修改密码"
                            : action === "disable"
                              ? "确认停用二次验证"
                              : "确认删除通行密钥"}
                </Button>
              </DialogFooter>
            </Form>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={!!relogin}>
        <DialogContent>
          <DialogTitle>请重新登录</DialogTitle>
          <DialogDescription>{relogin}</DialogDescription>
          <DialogFooter>
            <Button
              className="whitespace-nowrap"
              onClick={() => {
                cache.clear();
                loginRequired();
              }}
            >
              返回登录
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
