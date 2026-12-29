import { test } from "node:test";
import assert from "node:assert/strict";
import {
  activeOverrideSnapshot,
  formatOverrideBannerText,
  MAX_VISIBLE_SNAPSHOTS,
  subscriptionSnapshotEndpoints,
  visibleSnapshots,
} from "../src/lib/sub-snapshots.ts";

test("subscriptionSnapshotEndpoints 分别构造普通用户与管理员路由", () => {
  const user = subscriptionSnapshotEndpoints(false);
  assert.equal(user.list, "/me/subscription/snapshots");
  assert.equal(user.restore(42), "/me/subscription/snapshots/42/restore");
  assert.equal(user.cancelOverride, "/me/subscription/override");

  const admin = subscriptionSnapshotEndpoints(true, 7);
  assert.equal(admin.list, "/admin/users/7/subscription/snapshots");
  assert.equal(admin.restore(9), "/admin/users/7/subscription/snapshots/9/restore");
  assert.equal(admin.cancelOverride, "/admin/users/7/subscription/override");
});

test("visibleSnapshots 最多返回 5 份且安全处理空输入", () => {
  assert.deepEqual(visibleSnapshots(null), []);
  assert.deepEqual(visibleSnapshots(undefined), []);
  assert.deepEqual(visibleSnapshots([]), []);

  const many = Array.from({ length: 8 }, (_, i) => ({
    id: i + 1,
    created_at: `2026-12-28T0${i}:00:00Z`,
    override: i === 2,
  }));
  const shown = visibleSnapshots(many);
  assert.equal(shown.length, MAX_VISIBLE_SNAPSHOTS);
  assert.deepEqual(shown.map((s) => s.id), [1, 2, 3, 4, 5]);
});

test("activeOverrideSnapshot 与 formatOverrideBannerText 正确生成回退状态条文案", () => {
  const items = [
    { id: 1, created_at: "2026-12-28T10:00:00Z", override: false },
    { id: 2, created_at: "2026-12-27T08:30:00Z", override: true, override_at: "2026-12-28T11:00:00Z" },
  ];
  const active = activeOverrideSnapshot(items);
  assert.equal(active?.id, 2);
  assert.equal(
    formatOverrideBannerText(active, (iso) => `FMT(${iso})`),
    "正在使用 FMT(2026-12-27T08:30:00Z) 的订阅设置，管理员下次保存改动或你取消后恢复正常",
  );
  assert.equal(
    formatOverrideBannerText(active, () => "   "),
    "正在使用 未知 的订阅设置，管理员下次保存改动或你取消后恢复正常",
  );
  assert.equal(activeOverrideSnapshot([{ id: 1, created_at: "2026-12-28T10:00:00Z", override: false }]), null);
  assert.equal(formatOverrideBannerText(null, (iso) => iso), "");
});
