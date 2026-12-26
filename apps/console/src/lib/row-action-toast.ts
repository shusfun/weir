// useRowAction 成功提示决策纯逻辑：默认保持候选出口 pending 与 tone:"ok"；传入 extra.toast 时允许按返回体自定义标题、色调与说明。
export type RowToastTone = "ok" | "info" | "warn" | "bad";
export type RowToast = { title: string; tone?: RowToastTone; description?: string };
export type RowOk = string | ((r: unknown) => string);
export type RowToastExtra = {
  detail?: (r: unknown) => string | undefined;
  toast?: (r: unknown) => RowToast | null | undefined;
};
export type ResolvedRowSuccess =
  | { kind: "none" }
  | { kind: "pending"; title: string; tone: "ok"; description: string }
  | { kind: "toast"; title: string; tone: RowToastTone; description?: string };

export function resolveRowSuccessNotice(
  result: unknown,
  ok?: RowOk,
  extra?: RowToastExtra,
): ResolvedRowSuccess {
  if (result && typeof result === "object" && "pending" in result) {
    return {
      kind: "pending",
      title: "候选出口已保存，等待验证",
      tone: "ok",
      description: "验证通过后自动应用，可在出口验证任务中查看。",
    };
  }
  if (extra?.toast) {
    const custom = extra.toast(result);
    if (!custom || !custom.title) return { kind: "none" };
    return {
      kind: "toast",
      title: custom.title,
      tone: custom.tone ?? "ok",
      description: custom.description,
    };
  }
  const title = typeof ok === "function" ? ok(result) : ok;
  if (!title) return { kind: "none" };
  return {
    kind: "toast",
    title,
    tone: "ok",
    description: extra?.detail?.(result),
  };
}
