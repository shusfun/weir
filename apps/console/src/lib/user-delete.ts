// 删除用户响应提示：正常 204 提示已删除；已提交但同步排队中（200 warning=sync_pending）使用 warn 色调提示。
export function deleteUserToast(res: unknown): { title: string; tone: "ok" | "warn" } {
  if (res && typeof res === "object" && (res as { warning?: unknown }).warning === "sync_pending") {
    return { title: "用户已删除，VPS 同步排队中", tone: "warn" };
  }
  return { title: "用户已删除", tone: "ok" };
}
