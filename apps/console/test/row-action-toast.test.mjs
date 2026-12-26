import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "..");

test("useRowAction 导出 resolveRowSuccessNotice 纯逻辑并支持 extra.toast 自定义 tone 与文案", async () => {
  const helperPath = path.join(root, "src/lib/row-action-toast.ts");
  assert.equal(fs.existsSync(helperPath), true, "缺少 src/lib/row-action-toast.ts");
  const { resolveRowSuccessNotice } = await import("../src/lib/row-action-toast.ts");

  // 1. pending 响应优先走候选出口分支（默认行为不变）
  assert.deepEqual(
    resolveRowSuccessNotice({ pending: true }, "已保存", { toast: () => ({ title: "自定义", tone: "warn" }) }),
    {
      kind: "pending",
      title: "候选出口已保存，等待验证",
      tone: "ok",
      description: "验证通过后自动应用，可在出口验证任务中查看。",
    },
  );

  // 2. extra.toast 返回 warn / ok / description / 默认 tone=ok
  assert.deepEqual(
    resolveRowSuccessNotice({ warning: "sync_pending" }, undefined, {
      toast: () => ({ title: "用户已删除，VPS 同步排队中", tone: "warn" }),
    }),
    { kind: "toast", title: "用户已删除，VPS 同步排队中", tone: "warn", description: undefined },
  );
  assert.deepEqual(
    resolveRowSuccessNotice(null, "会被覆盖", {
      toast: () => ({ title: "用户已删除", description: "关联会话已清理" }),
    }),
    { kind: "toast", title: "用户已删除", tone: "ok", description: "关联会话已清理" },
  );

  // 3. extra.toast 返回 null / undefined / 空标题时不弹 toast
  assert.deepEqual(resolveRowSuccessNotice({}, "忽略", { toast: () => null }), { kind: "none" });
  assert.deepEqual(resolveRowSuccessNotice({}, "忽略", { toast: () => undefined }), { kind: "none" });
  assert.deepEqual(resolveRowSuccessNotice({}, "忽略", { toast: () => ({ title: "", tone: "warn" }) }), { kind: "none" });

  // 4. 未传 extra.toast 时默认行为保持不变（string / function / detail / 无 ok）
  assert.deepEqual(
    resolveRowSuccessNotice({ count: 2 }, "已删除", { detail: (r) => `共 ${r.count} 条` }),
    { kind: "toast", title: "已删除", tone: "ok", description: "共 2 条" },
  );
  assert.deepEqual(
    resolveRowSuccessNotice({ n: 3 }, (r) => `处理 ${r.n} 项`),
    { kind: "toast", title: "处理 3 项", tone: "ok", description: undefined },
  );
  assert.deepEqual(resolveRowSuccessNotice({ ok: true }), { kind: "none" });
  assert.deepEqual(resolveRowSuccessNotice({ ok: true }, ""), { kind: "none" });
});

test("users.tsx 删除用户通过 act 的 extra.toast 提示，不再在 fn 内直接调 toast", () => {
  const usersSource = fs.readFileSync(path.join(root, "src/pages/users.tsx"), "utf8");
  const delLine = usersSource.split(/\r?\n/).find((line) => line.includes('act("del:"'));
  assert.ok(delLine, "未找到删除用户的 act(\"del:\"...) 调用");
  assert.equal(delLine.includes("toast("), false, "删除用户不应在 act fn 内绕过 useRowAction 直接调用 toast()");
  assert.equal(delLine.includes("deleteUserToast"), true, "删除用户应传入 deleteUserToast 给 act 的 extra.toast");
});
