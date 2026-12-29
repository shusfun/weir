import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import {
  Badge,
  Button,
  CopyField,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  PageState,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  useToast,
} from "@weir/ui";
import { api } from "../../api";
import { useLinks } from "../../components/link-panel";
import { State } from "../../components/feedback";
import { useConsoleContext } from "../../lib/console-context";
import type { PairCodeReply } from "./types";
import { formatPairCountdown } from "./view-model";

export function PairDialog({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const toast = useToast();
  const links = useLinks("/me", open);
  const [linkId, setLinkId] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reply, setReply] = useState<PairCodeReply | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());

  useConsoleContext(open ? { dialog: { title: "配对新设备" } } : null);

  useEffect(() => {
    if (!open) {
      setError(null);
      setReply(null);
      setBusy(false);
      return;
    }
    const items = links.data ?? [];
    if (!linkId && items.length > 0) {
      setLinkId(String(items[0].id));
    }
  }, [open, links.data, linkId]);

  useEffect(() => {
    if (!open || !reply?.expires_at) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, reply?.expires_at]);

  const countdown = reply ? formatPairCountdown(reply.expires_at, nowMs) : null;
  const linkItems = links.data ?? [];

  const generate = async () => {
    const id = Number(linkId);
    if (!Number.isInteger(id) || id <= 0) {
      setError("请选择一条订阅链接。");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const next = (await api("/me/client-devices/pair-codes", "POST", { link_id: id })) as PairCodeReply;
      setReply(next);
      setNowMs(Date.now());
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent size="sm">
        <DialogTitle>配对新设备</DialogTitle>
        <DialogDescription>
          选择这台设备要绑定的订阅链接，生成一次性配对码并在客户端里完成配对。
        </DialogDescription>
        {links.error ? (
          <State error={links.error} onRetry={() => void links.refetch()} />
        ) : links.isPending ? (
          <PageState size="sm" kind="loading" title="正在读取你的订阅链接…" />
        ) : linkItems.length === 0 ? (
          <PageState
            size="sm"
            kind="empty"
            title="还没有可用的订阅链接"
            detail="先创建一条订阅链接，再回来生成配对码。"
            action={
              <Button size="sm" variant="outline" className="whitespace-nowrap" render={<Link to="/links" onClick={onClose} />}>
                去订阅链接
              </Button>
            }
          />
        ) : (
          <Form busy={busy} onSubmit={() => void generate()}>
            <Field label="订阅链接" required>
              <Select
                value={linkId}
                onValueChange={(value) => {
                  setLinkId(value == null ? "" : String(value));
                  setError(null);
                }}
              >
                <SelectTrigger aria-label="选择订阅链接">
                  <SelectValue placeholder="请选择订阅链接" />
                </SelectTrigger>
                <SelectContent>
                  {linkItems.map((l) => (
                    <SelectItem key={l.id} value={String(l.id)}>
                      {l.name || `链接 #${l.id}`}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {reply && (
              <div className="grid gap-2 rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-fine font-semibold text-[var(--weir-ink-2)]">配对码</span>
                  <Badge variant="soft" tone={countdown?.expired ? "bad" : "info"} className="tabular-nums">
                    {countdown?.label ?? "未知"}
                  </Badge>
                </div>
                <CopyField
                  value={reply.code}
                  label="配对码"
                  onCopied={() => toast("已复制配对码", { tone: "ok" })}
                  onError={() => toast("复制失败，请手动选中复制", { tone: "warn" })}
                />
                <small className={countdown?.expired ? "text-meta text-[var(--weir-bad-ink)]" : "text-meta text-[var(--weir-ink-3)]"}>
                  {countdown?.expired
                    ? "该配对码已过期，请点击「重新生成」。"
                    : "10 分钟内有效，只能用一次。"}
                </small>
              </div>
            )}
            <DialogFooter error={error}>
              <Button type="button" variant="ghost" className="whitespace-nowrap" onClick={onClose}>
                关闭
              </Button>
              <Button
                type="submit"
                className="whitespace-nowrap"
                disabled={!linkId}
                busy={busy}
                busyText="生成中…"
              >
                {reply ? "重新生成" : "生成配对码"}
              </Button>
            </DialogFooter>
          </Form>
        )}
      </DialogContent>
    </Dialog>
  );
}
