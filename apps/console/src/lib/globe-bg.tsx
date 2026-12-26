// 允许 3D 地球视图挂载时暂停工作区背景的 2D 点阵地球，避免视觉重叠与无谓重绘。
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

interface GlobeBackgroundPauseContextValue {
  paused: boolean;
  acquirePause: () => () => void;
}

const GlobeBackgroundPauseContext = createContext<GlobeBackgroundPauseContextValue>({
  paused: false,
  acquirePause: () => () => {},
});

export function GlobeBackgroundPauseProvider({ children }: { children: ReactNode }) {
  const [count, setCount] = useState(0);
  const acquirePause = useCallback(() => {
    setCount((n) => n + 1);
    return () => setCount((n) => Math.max(0, n - 1));
  }, []);
  const value = useMemo(() => ({ paused: count > 0, acquirePause }), [count, acquirePause]);
  return (
    <GlobeBackgroundPauseContext.Provider value={value}>
      {children}
    </GlobeBackgroundPauseContext.Provider>
  );
}

export function useGlobeBackgroundPaused(): boolean {
  return useContext(GlobeBackgroundPauseContext).paused;
}

export function usePauseGlobeBackground(active: boolean) {
  const { acquirePause } = useContext(GlobeBackgroundPauseContext);
  useEffect(() => {
    if (!active) return;
    return acquirePause();
  }, [active, acquirePause]);
}
