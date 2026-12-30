// 请求动作：统一忙碌状态、等待提示、成功 / 失败提示与刷新查询，替代各页手写的 run / act / save（busy + try/catch + toast）。
// useRowAction：列表行按钮。按 key 标记正在操作的行，成功 toast + 刷新，失败 toast。
// useFormAction：表单提交。失败时错误码能对应到字段的交给 <Form errors> 标在字段下方，其余作为表单错误显示在底部。
// 等待提示：请求超过 2 秒时，wait / waitFor(key) 返回正在等的事（交给 <WaitText>），写「正在<做什么> · 已等 N 秒，最多 M 秒」；
// 中心把操作转成后台任务时（见 api.ts），请求函数收到的 track 把任务交给等待行，改为显示任务推来的当前步骤。
import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useToast } from "@weir/ui";
import { ApiError, type ApiOptions } from "../api";
import type { Job } from "./jobs";
import { maskSensitiveText, usePrivacy } from "./privacy";
import { resolveRowSuccessNotice, type RowOk, type RowToastExtra } from "./row-action-toast";

const messageOf = (e: unknown) => (e instanceof Error ? e.message : String(e));

type Refresh = { invalidate?: QueryKey[]; refetch?: () => unknown };
// WaitSpec：label 是「正在<做什么>（<对象>）」，max 是最多等多久（秒，说不准时省略）
export type WaitSpec = { label: string; max?: number };
export type Pending = WaitSpec & { since: number; job?: Job };
// Track 交给 api() 的第四个参数：转成后台任务的操作经它更新等待行
export type Track = Required<Pick<ApiOptions, "onJob">>;
// detail：成功提示的补充说明；toast：按返回体自定义成功提示的文案与色调；fail：失败提示的标题（默认“操作未完成”）；wait：等待提示
type RowExtra = RowToastExtra & { fail?: string; wait?: WaitSpec };

async function refresh(client: ReturnType<typeof useQueryClient>, opts: Refresh) {
  await Promise.all([
    ...(opts.invalidate ?? []).map((queryKey) => client.invalidateQueries({ queryKey })),
    opts.refetch?.(),
  ]);
}

// useSlow：请求开始 2 秒后才返回它（短请求只有按钮忙碌，不出现等待行）；没有说明也没有转成任务的不显示。
function useSlow<P extends Pending>(p: P | null) {
  const [slow, setSlow] = useState(false);
  const since = p?.since;
  useEffect(() => {
    if (since === undefined) {
      setSlow(false);
      return;
    }
    const left = 2000 - (Date.now() - since);
    setSlow(left <= 0);
    if (left <= 0) return;
    const t = setTimeout(() => setSlow(true), left);
    return () => clearTimeout(t);
  }, [since]);
  return p && slow && (p.label || p.job) ? p : null;
}

// useNow 在 active 时每秒刷新一次，供多行等待提示判断「已超过 2 秒」。
function useNow(active: boolean) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [active]);
  return now;
}

function useMounted() {
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  return mounted;
}

// 每行各自记忙碌状态：一行在等后台任务时，其他行照常可以操作。
export function useRowAction<K extends string | number = string>(opts: Refresh = {}) {
  const toast = useToast();
  const client = useQueryClient();
  const { masked } = usePrivacy();
  const [busyKeys, setBusyKeys] = useState<ReadonlyMap<K, Pending>>(new Map());
  const update = (key: K, next: Pending | null) => setBusyKeys((prev) => {
    const map = new Map(prev);
    if (next) map.set(key, next);
    else map.delete(key);
    return map;
  });
  const mutation = useMutation({
    mutationFn: ({ key, fn, extra }: { key: K; fn: (track: Track) => Promise<unknown>; ok?: RowOk; extra?: RowExtra }) => {
      const start: Pending = { label: extra?.wait?.label ?? "", max: extra?.wait?.max, since: Date.now() };
      update(key, start);
      return fn({ onJob: (j) => setBusyKeys((prev) => (prev.has(key) ? new Map(prev).set(key, { ...prev.get(key)!, job: j }) : prev)) });
    },
    onSuccess: async (r, { ok, extra }) => {
      const notice = resolveRowSuccessNotice(r, ok, extra);
      if (notice.kind === "pending") {
        toast(notice.title, { tone: notice.tone, description: notice.description });
        await client.invalidateQueries({ queryKey: ["pending-exits"] });
      } else if (notice.kind === "toast") {
        toast(maskSensitiveText(notice.title, masked), {
          tone: notice.tone,
          description: notice.description ? maskSensitiveText(notice.description, masked) : undefined,
        });
      }
      await refresh(client, opts);
    },
    onError: (e, { extra }) => toast(maskSensitiveText(extra?.fail ?? "操作未完成", masked), { description: maskSensitiveText(messageOf(e), masked), tone: "bad" }),
    onSettled: (_r, _e, { key }) => update(key, null),
  });
  const activeKeys = useRef(new Set<K>());
  const now = useNow(busyKeys.size > 0);
  // 返回是否成功；失败已提示，调用方不必再 catch。同步 Set 锁防止 React 重渲染前同 key 重复提交。
  const run = (key: K, fn: (track: Track) => Promise<unknown>, ok?: RowOk, extra?: RowExtra) => {
    if (activeKeys.current.has(key)) return Promise.resolve(false);
    activeKeys.current.add(key);
    return mutation.mutateAsync({ key, fn, ok, extra }).then(
      () => true,
      () => false,
    ).finally(() => {
      activeKeys.current.delete(key);
    });
  };
  const first = busyKeys.keys().next();
  return {
    run,
    // 兼容只关心「有没有行在忙」的调用方：返回任意一个正在忙的 key
    busy: first.done ? null : first.value,
    isBusy: (key?: K) => (key === undefined ? busyKeys.size > 0 : busyKeys.has(key)),
    // 这一行正在等的事（超过 2 秒才有），交给 <WaitText>
    waitFor: (key: K) => {
      const p = busyKeys.get(key);
      return p && now - p.since >= 2000 && (p.label || p.job) ? p : null;
    },
  };
}

// 弹窗底栏已常驻显示保存状态（SaveStatusBar）时，避免表单保存成功后重复弹 Toast。
const InlineSaveStatusContext = createContext(false);
export const InlineSaveStatusProvider = InlineSaveStatusContext.Provider;

export function shouldShowFormOkToast(
  ok: string | undefined,
  gone: boolean,
  hasInlineSaveStatus: boolean,
): boolean {
  return Boolean(ok) && (gone || !hasInlineSaveStatus);
}

export function useFormAction<T = unknown, F extends string = string>(
  fn: (track: Track) => Promise<T>,
  opts: Refresh & {
    ok?: string;
    // 服务端错误码 → 字段 name
    fields?: Partial<Record<string, F>>;
    onSuccess?: (r: T) => unknown;
    // 失败后的清理（如清空已用过的验证码）；错误本身由返回的 errors / error 显示
    onError?: (e: unknown) => void;
    // 后台任务每次变化都调用（含 2 秒等待行出现之前），用来逐条显示进行中的结果
    onJob?: (j: Job) => void;
    // 等待提示；按提交时的输入生成时传函数
    wait?: WaitSpec | (() => WaitSpec);
    // 中心把操作转成后台任务时立即调用（通常用来关掉弹窗）：之后的结果改用提示告诉人，不再占着窗口
    onDetach?: () => void;
  } = {},
) {
  const toast = useToast();
  const hasInlineSaveStatus = useContext(InlineSaveStatusContext);
  const client = useQueryClient();
  const mounted = useMounted();
  const { masked } = usePrivacy();
  const [pending, setPending] = useState<Pending | null>(null);
  const last = useRef<Pending | null>(null);
  // left：人在请求进行中关掉了窗口（操作在中心后台继续）。结果改用提示告诉他，不再写回已经关掉的窗口
  const left = useRef(false);
  const onJob = useRef(opts.onJob);
  onJob.current = opts.onJob;
  const onDetach = useRef(opts.onDetach);
  onDetach.current = opts.onDetach;
  const away = () => !mounted.current || left.current;
  const track = (p: Pending | null) => {
    last.current = p;
    setPending(p);
  };
  const mutation = useMutation({
    // 成功文案放进 meta，供设置弹窗底部的保存状态读取
    meta: { ok: opts.ok },
    mutationFn: () => {
      const spec = typeof opts.wait === "function" ? opts.wait() : opts.wait;
      left.current = false;
      track({ label: spec?.label ?? "", max: spec?.max, since: Date.now() });
      return fn({
        onJob: (j) => {
          if (last.current) track({ ...last.current, job: j });
          onJob.current?.(j);
          if (onDetach.current && !left.current) {
            left.current = true;
            toast(maskSensitiveText(`${j.title ?? "操作"}：已转到后台`, masked), { description: "可以继续做别的，完成后会提示结果。" });
            onDetach.current();
          }
        },
      });
    },
    onSuccess: async (r) => {
      // 窗口已经关掉（操作在后台做完）：没有地方显示结果，用提示告诉人
      const gone = away();
      if (r && typeof r === "object" && "pending" in r) {
        toast("候选出口已保存，等待验证", { description: "验证通过后自动应用，可在出口验证任务中查看。", tone: "ok" });
        await client.invalidateQueries({ queryKey: ["pending-exits"] });
      }
      else if (shouldShowFormOkToast(opts.ok, gone, hasInlineSaveStatus)) toast(maskSensitiveText(opts.ok!, masked), { tone: "ok" });
      else if (gone) toast(maskSensitiveText((last.current?.job?.title ?? "操作") + "：已完成", masked), { tone: "ok" });
      await refresh(client, opts);
      if (!gone) await opts.onSuccess?.(r);
    },
    onError: (e) => {
      if (away()) toast(maskSensitiveText((last.current?.job?.title ?? "操作") + "：没有完成", masked), { description: maskSensitiveText(messageOf(e), masked), tone: "bad" });
      else opts.onError?.(e);
    },
    onSettled: () => track(null),
  });
  const wait = useSlow(pending);
  const e = mutation.error;
  const field = e instanceof ApiError ? opts.fields?.[e.code] : undefined;
  const errors = useMemo(() => (e && field ? { [field]: maskSensitiveText(messageOf(e), masked) } : undefined), [e, field, masked]);
  const inFlight = useRef(false);
  return {
    submit: () => {
      if (inFlight.current) return Promise.resolve(false);
      inFlight.current = true;
      return mutation.mutateAsync().then(
        () => true,
        () => false,
      ).finally(() => {
        inFlight.current = false;
      });
    },
    busy: mutation.isPending,
    // 交给 <Form errors>
    errors,
    // 不属于任何字段的错误：显示在表单底部
    error: e && !field ? maskSensitiveText(messageOf(e), masked) : "",
    raw: e,
    reset: mutation.reset,
    // 正在等的事（超过 2 秒才有），交给 <WaitText>
    wait,
    // 已经转成后台任务：可以关掉窗口，操作在中心继续
    detachable: !!pending?.job,
    // 请求进行中关掉窗口时调用：结果改用提示显示
    leave: () => {
      if (mutation.isPending) left.current = true;
    },
  };
}
