import { StrictMode, useCallback, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
// 设计稿字体（SIL OFL），随程序本地打包，不走外部 CDN
import "@fontsource-variable/inter";
import "@fontsource-variable/jetbrains-mono";
import { createBrowserRouter, RouterProvider } from "react-router-dom";
import { QueryClientProvider } from "@tanstack/react-query";
import { ConfirmProvider, PageScrollArea, ToastProvider } from "@weir/ui";
import { QueryStatus } from "./components/query-status";
import { UnsavedGuard } from "./components/setting-dialog";
import Application from "./app";
import { queryClient } from "./lib/query";
import { watchSystemTheme } from "./theme";
import { bootAppearance } from "./appearance";
import { Favicon } from "./components/brand-mark";
import { maskSensitiveText, usePrivacy } from "./lib/privacy";
function PrivacyToastProvider({ children }: { children: ReactNode }) {
  const { masked } = usePrivacy();
  const formatText = useCallback((text: string) => maskSensitiveText(text, masked), [masked]);
  return <ToastProvider formatText={formatText}>{children}</ToastProvider>;
}
const router = createBrowserRouter([{path:"*",element:<><UnsavedGuard /><PageScrollArea viewportProps={{tabIndex:-1}}><QueryStatus /><Application /></PageScrollArea></>}]);
watchSystemTheme();
bootAppearance();
createRoot(document.getElementById("root")!).render(<StrictMode><QueryClientProvider client={queryClient}><Favicon /><PrivacyToastProvider><ConfirmProvider><RouterProvider router={router} /></ConfirmProvider></PrivacyToastProvider></QueryClientProvider></StrictMode>);
