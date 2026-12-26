// 已发布公告的展示：受限富文本按白名单渲染（链接只保留 HTTPS），登录用户跨设备持久化已读状态，公开页回退本浏览器存储。
import { createElement, useEffect, useState, type ReactNode } from "react";
import { Bell, X } from "lucide-react";
import { Notice, Button, Card, CardContent, SectionHeader } from "@weir/ui";
import { api, clause } from "../api";
export interface NoticeNode {
  tag?: string;
  text?: string;
  href?: string;
  children?: NoticeNode[];
}
export interface PublishedNotice {
  notice: string;
  notice_title?: string;
  notice_type?: string;
  notice_dismissible?: boolean;
  notice_revision?: string;
  notice_nodes?: NoticeNode[];
}
export interface AnnouncementReadResult {
  ok?: boolean;
  revision: string;
  dismissed: boolean;
  read_revisions: string[];
}
const tags = new Set(["b", "i", "em", "strong", "a", "p", "br", "ul", "li", "code", "pre"]);
function renderNodes(nodes: NoticeNode[], depth = 0): ReactNode {
  if (depth > 12 || nodes.length > 256) return null;
  return nodes.map((node, i) => {
    if (!node.tag) return node.text ?? "";
    if (!tags.has(node.tag)) return null;
    let href: string | undefined;
    if (node.tag === "a" && node.href) {
      try {
        const u = new URL(node.href);
        if (u.protocol === "https:" && !u.username && !u.password) href = u.href;
      } catch {}
    }
    return createElement(
      node.tag,
      { key: i, ...(href ? { href, target: "_blank", rel: "noopener noreferrer" } : {}) },
      node.tag === "br" ? undefined : renderNodes(node.children ?? [], depth + 1),
    );
  });
}

function readLocalDismissed(key: string): { hidden: boolean; error: string } {
  try {
    return { hidden: localStorage.getItem(key) === "dismissed", error: "" };
  } catch {
    return { hidden: false, error: "浏览器无法读取公告偏好；公告仍会显示。" };
  }
}

export function PublishedAnnouncement({
  notice,
  scope,
  preview = false,
  persistRead = false,
  serverDismissed = false,
  onReadSuccess,
}: {
  notice: PublishedNotice;
  scope: string;
  preview?: boolean;
  persistRead?: boolean;
  serverDismissed?: boolean;
  onReadSuccess?: (res: AnnouncementReadResult) => void;
}) {
  const key = "weir:notice:" + scope + ":" + (notice.notice_revision ?? "draft");
  const [hidden, setHidden] = useState<boolean>(() => {
    if (preview) return false;
    if (persistRead) return serverDismissed;
    return notice.notice_dismissible === true && readLocalDismissed(key).hidden;
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(() => {
    if (preview || persistRead || notice.notice_dismissible !== true) return "";
    return readLocalDismissed(key).error;
  });

  useEffect(() => {
    if (preview) {
      setHidden(false);
      setError("");
      return;
    }
    if (persistRead) {
      setHidden(serverDismissed);
      setError("");
      return;
    }
    if (notice.notice_dismissible === true) {
      const local = readLocalDismissed(key);
      setHidden(local.hidden);
      setError(local.error);
    } else {
      setHidden(false);
      setError("");
    }
  }, [key, notice.notice_dismissible, persistRead, preview, serverDismissed]);

  if (!notice.notice || hidden || (persistRead && serverDismissed)) return null;

  async function dismiss() {
    if (preview || busy) return;
    setError("");
    if (persistRead && notice.notice_revision) {
      setBusy(true);
      setHidden(true);
      try {
        const res = (await api("/announcements/read", "POST", {
          revision: notice.notice_revision,
        })) as AnnouncementReadResult;
        onReadSuccess?.(res);
      } catch (err) {
        setHidden(false);
        setError("无法保存已读状态，请重试：" + clause(err));
      } finally {
        setBusy(false);
      }
      return;
    }
    setHidden(true);
    try {
      localStorage.setItem(key, "dismissed");
    } catch {
      setError("浏览器未保存偏好，公告保持显示。请允许站点存储后重试。");
      setHidden(false);
    }
  }

  return (
    <Card size="lg" className="published-announcement" data-notice-type={notice.notice_type || "info"}>
      <CardContent>
        <SectionHeader
          align="start"
          className="mb-[var(--weir-space-2)]"
          title={
            <span className="published-section-title">
              <Bell size={18} aria-hidden />
              {notice.notice_title || "公告"}
            </span>
          }
          actions={
            notice.notice_dismissible && (
              <Button variant="ghost" size="icon-sm" aria-label="关闭公告" disabled={preview || busy} onClick={() => void dismiss()}>
                <X size={16} aria-hidden />
              </Button>
            )
          }
        />
        {notice.notice_nodes ? (
          <div className="published-notice-content notice-rich-content">{renderNodes(notice.notice_nodes)}</div>
        ) : (
          <p className="published-notice-content">{notice.notice}</p>
        )}
        {error && <Notice tone="bad">{error}</Notice>}
      </CardContent>
    </Card>
  );
}
