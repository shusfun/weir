// 控制台当前用户角色上下文：由 Workspace 注入，ObjectLink 等共享组件读取它判断角色感知路由。
// 默认 false（最小权限）：未包裹 Provider 时不暴露管理员专属链接。
import { createContext, useContext, type ReactNode } from "react";

export const RoleContext = createContext<boolean>(false);

export function RoleProvider({ admin, children }: { admin: boolean; children: ReactNode }) {
  return <RoleContext.Provider value={admin}>{children}</RoleContext.Provider>;
}

export function useIsAdmin(): boolean {
  return useContext(RoleContext);
}
