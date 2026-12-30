// 系统设置 · 外观。选择先在本页预览，保存后写入这台浏览器并同步到账号；撤销回到上次保存的值。
import { useEffect, useRef, useState } from "react";
import { Button, ChoiceBoard, ChoiceCard, InsetGroup, SectionHeader, SwitchField, ThemeSwatch, useConfirm } from "@weir/ui";
import { useUnsavedChanges } from "../lib/dirty";
import { applyAppearance, markStutterPrompted, pushAccountAppearance, readAppearance, readMotion, saveAppearance, stutterPromptDue, writeAppearance, type Appearance } from "../appearance";

const themes = [
  ["light", "明亮", "灰阶底，彩色的玻璃与点阵"],
  ["dark", "暗色", "深色底，点阵会发光"],
  ["system", "跟随系统", "白天明亮，夜里暗色"],
] as const;

const motions = [
  ["full", "极致", "满血 3D 地球、持续动画与全部特效"],
  ["balanced", "均衡（推荐）", "3D 地球、静态特效，保留过渡与按压反馈"],
  ["lite", "省电", "3D 地球按需渲染，无玻璃、无阴影"],
] as const;

export function AppearanceWatch() {
  const confirm = useConfirm();
  useEffect(() => {
    if (!readAppearance().stutter || readMotion() === "lite" || !stutterPromptDue()) return;
    let hits = 0;
    const started = Date.now();
    let done = false;
    const ask = () => {
      if (done || hits < 5 || Date.now() - started > 60_000) return;
      done = true;
      markStutterPrompted();
      void confirm({ title: "检测到卡顿，切换到省电模式？", confirmText: "切换到省电" }).then((ok) => {
        if (!ok) return;
        const next = { ...readAppearance(), motion: "lite" as const };
        saveAppearance(next);
      });
    };
    const obs = new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) if (entry.duration > 100) hits += 1;
      ask();
    });
    try {
      obs.observe({ type: "long-animation-frame", buffered: true } as PerformanceObserverInit);
    } catch {
      try { obs.observe({ type: "longtask", buffered: true }); } catch { return; }
    }
    return () => obs.disconnect();
  }, [confirm]);
  return null;
}

function same(a: Appearance, b: Appearance) {
  return a.theme === b.theme && a.motion === b.motion && a.followReduce === b.followReduce && a.stutter === b.stutter && a.globe === b.globe;
}

export function AppearancePanel() {
  const [saved, setSaved] = useState(readAppearance);
  const [draft, setDraft] = useState(saved);
  const savedRef = useRef(saved);
  const draftRef = useRef(draft);
  const dirty = !same(draft, saved);
  const clear = useUnsavedChanges(dirty);
  const [busy, setBusy] = useState(false);
  const [syncError, setSyncError] = useState("");
  useEffect(() => {
    draftRef.current = draft;
    applyAppearance(draft);
  }, [draft]);
  useEffect(() => {
    return () => {
      if (!same(draftRef.current, savedRef.current)) {
        applyAppearance(savedRef.current);
      }
    };
  }, []);
  function revert() {
    draftRef.current = saved;
    setDraft(saved);
    applyAppearance(saved);
  }
  async function commit(next: Appearance) {
    setBusy(true);
    writeAppearance(next);
    const why = await pushAccountAppearance(next);
    setBusy(false);
    setSyncError(why);
    savedRef.current = next;
    draftRef.current = next;
    setSaved(next);
    setDraft(next);
    clear();
  }
  const note = dirty ? "有未保存的修改" : syncError ? `只保存在这台浏览器，账号同步失败：${syncError}` : "已保存到账号，换浏览器登录也会用这套外观";
  return (
    <InsetGroup title="外观与动效">
      <div className="stack">
        <SectionHeader flush level="h3" title="主题" description="选中即时预览，保存后写入本机并同步到账号" />
        <ChoiceBoard label="主题" className="max-sm:grid-cols-1">
          {themes.map(([key, label, caption]) => (
            <ChoiceCard
              key={key}
              selected={draft.theme === key}
              render={<button type="button" aria-pressed={draft.theme === key} />}
              onClick={() => setDraft({ ...draft, theme: key })}
            >
              <ThemeSwatch preview={key} />
              <strong>{label}</strong>
              <small>{caption}</small>
            </ChoiceCard>
          ))}
        </ChoiceBoard>
        <SectionHeader flush level="h3" title="动效档位" description="电脑卡的时候选「省电」，显卡占用会明显下降" />
        <ChoiceBoard label="动效" className="max-sm:grid-cols-1">
          {motions.map(([key, label, caption]) => (
            <ChoiceCard
              key={key}
              selected={draft.motion === key}
              render={<button type="button" aria-pressed={draft.motion === key} />}
              onClick={() => setDraft({ ...draft, motion: key })}
            >
              <strong>{label}</strong>
              <small>{caption}</small>
            </ChoiceCard>
          ))}
        </ChoiceBoard>
        <div className="settings-group border-t border-[var(--weir-line-soft)] pt-[var(--weir-gap-9)]">
          <SwitchField
            placement="end"
            label="跟随系统的「减少动态效果」"
            description="系统开启时自动进入省电档"
            checked={draft.followReduce}
            onCheckedChange={(followReduce) => setDraft({ ...draft, followReduce })}
          />
          <SwitchField
            placement="end"
            label="检测到卡顿时提示切换"
            description="同一浏览器 7 天内最多提示一次"
            checked={draft.stutter}
            onCheckedChange={(stutter) => setDraft({ ...draft, stutter })}
          />
          <SwitchField
            placement="end"
            label="背景点阵地球"
            description="右下角显示节点与链路；手机宽度不显示"
            checked={draft.globe}
            onCheckedChange={(globe) => setDraft({ ...draft, globe })}
          />
        </div>
        <div
          data-slot="appearance-save-bar"
          className="flex flex-wrap items-center justify-end gap-[var(--weir-space-2)] border-t border-[var(--weir-line-soft)] pt-[var(--weir-gap-13)]"
        >
          <span
            role="status"
            aria-live="polite"
            className="min-w-0 flex-1 text-right text-meta text-[var(--weir-ink-3)] max-sm:basis-full max-sm:text-left"
          >
            {note}
          </span>
          <div className="ml-auto flex shrink-0 items-center gap-[var(--weir-space-2)]">
            <Button
              type="button"
              variant="ghost"
              className="shrink-0 whitespace-nowrap"
              disabled={!dirty || busy}
              onClick={revert}
            >
              撤销
            </Button>
            <Button
              type="button"
              className="shrink-0 whitespace-nowrap"
              disabled={!dirty}
              busy={busy}
              busyText="正在保存"
              onClick={() => void commit(draft)}
            >
              保存
            </Button>
          </div>
        </div>
      </div>
    </InsetGroup>
  );
}
