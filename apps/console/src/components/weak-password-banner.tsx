// 弱密码提醒横幅：面向所有已登录账号展示，只提醒不硬拦，允许暂存会话级忽略。
import { useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Button, Notice } from "@weir/ui";
import { passwordWeakMessage } from "../password";

const dismissKeyFor = (userId: number | undefined, reason: string) =>
  `weir-weak-pw-dismiss:${userId ?? 0}:${reason || "generic"}`;

function readDismissed(key: string): boolean {
  try {
    return sessionStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

export function WeakPasswordBanner({
  admin = false,
  userId,
  passwordWeak,
  passwordWeakReason,
}: {
  admin?: boolean;
  userId?: number;
  passwordWeak?: boolean;
  passwordWeakReason?: string;
}) {
  const location = useLocation();
  const navigate = useNavigate();
  const [dismissedKey, setDismissedKey] = useState("");

  if (!passwordWeak) return null;

  const isSecurityPage =
    location.pathname === "/security" ||
    (location.pathname === "/system" && new URLSearchParams(location.search).get("setting") === "account");
  if (isSecurityPage) return null;

  const key = dismissKeyFor(userId, passwordWeakReason ?? "");
  if (dismissedKey === key || readDismissed(key)) return null;

  const dismiss = () => {
    try {
      sessionStorage.setItem(key, "1");
    } catch {
      // 隐私模式下仅在当前组件状态内隐藏
    }
    setDismissedKey(key);
  };

  const securityHref = admin ? "/system?tab=me&setting=account" : "/security";

  return (
    <div className="origin-banner" data-tour="weak-password-banner">
      <Notice tone="warn" role="status">
        <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-3">
          <span className="min-w-0 sm:flex-1">{passwordWeakMessage(passwordWeakReason)}</span>
          <span className="flex shrink-0 flex-wrap gap-2">
            <Button size="sm" variant="outline" className="whitespace-nowrap" onClick={() => navigate(securityHref)}>
              去修改密码
            </Button>
            <Button size="sm" variant="ghost" className="whitespace-nowrap" onClick={dismiss}>
              暂不提醒
            </Button>
          </span>
        </div>
      </Notice>
    </div>
  );
}
