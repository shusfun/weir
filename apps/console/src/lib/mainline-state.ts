// 四步配置主线导览条的折叠状态纯逻辑：上线清单完成后默认紧凑单行，用户可展开/收起并记住选择。
export const MAINLINE_EXPANDED_KEY = "weir-mainline-expanded";
export const REQUIRED_ONBOARDING_STEPS = ["gate", "node", "user_link", "import_verify"] as const;
export const ONBOARDING_COMPACT_THRESHOLD = 6;

export interface OnboardingCompactInput {
  dismissed?: boolean;
  completed?: readonly string[];
}

export function isMainlineCompactByDefault(onboarding?: OnboardingCompactInput | null): boolean {
  if (!onboarding) return false;
  if (onboarding.dismissed) return true;
  const completed = new Set(onboarding.completed ?? []);
  if (completed.size >= ONBOARDING_COMPACT_THRESHOLD) return true;
  return REQUIRED_ONBOARDING_STEPS.every((key) => completed.has(key));
}

export function resolveMainlineCompact(savedChoice: "0" | "1" | null, defaultCompact: boolean): boolean {
  if (savedChoice === "1") return false;
  if (savedChoice === "0") return true;
  return defaultCompact;
}
