// 登录与注册策略的单一文案来源与外层摘要格式化纯函数。
export interface SecurityPolicyFlags {
  totp_enabled?: boolean;
  passkey_enabled?: boolean;
  require_admin_mfa?: boolean;
  registration_enabled?: boolean;
  email_verification?: boolean;
}

export interface SecurityPolicyField {
  key: keyof SecurityPolicyFlags;
  label: string;
  description: string;
  disabledReason?: string;
}

export const securityPolicyFields: readonly SecurityPolicyField[] = [
  {
    key: "totp_enabled",
    label: "允许二次验证",
    description: "关闭后，已绑定用户仍可使用现有二次验证，不能再绑定新设备。",
  },
  {
    key: "passkey_enabled",
    label: "允许通行密钥登录",
    description: "关闭后不能绑定或使用通行密钥登录。开启时，浏览器会在邮箱框提供本站可发现密钥。",
  },
  {
    key: "require_admin_mfa",
    label: "管理员必须开启二次验证",
    description: "",
    disabledReason: "需要先允许二次验证。",
  },
  {
    key: "registration_enabled",
    label: "允许自助注册",
    description: "邀请码可附带初始套餐；未附带时，新用户没有流量与节点。",
  },
  {
    key: "email_verification",
    label: "注册时验证邮箱",
    description: "需要邮件服务。",
  },
] as const;

function isBoolean(value: unknown): value is boolean {
  return typeof value === "boolean";
}

// 数据缺失或字段不全时返回「未知」，绝不把缺失状态误显示为「关闭」。
// 「邮箱验证」仅在自助注册开启时出现在摘要中。
export function formatSecurityPolicySummary(flags: SecurityPolicyFlags | null | undefined): string {
  if (!flags || typeof flags !== "object" || Array.isArray(flags)) return "未知";
  if (
    !isBoolean(flags.registration_enabled) ||
    !isBoolean(flags.totp_enabled) ||
    !isBoolean(flags.passkey_enabled) ||
    !isBoolean(flags.require_admin_mfa)
  ) {
    return "未知";
  }
  if (flags.registration_enabled && !isBoolean(flags.email_verification)) {
    return "未知";
  }
  const parts = [
    flags.registration_enabled ? "自助注册开启" : "自助注册关闭",
    ...(flags.registration_enabled ? [flags.email_verification ? "邮箱验证开启" : "邮箱验证关闭"] : []),
    flags.totp_enabled ? "二次验证允许" : "二次验证关闭",
    flags.passkey_enabled ? "通行密钥允许" : "通行密钥关闭",
    ...(flags.require_admin_mfa ? ["管理员强制二次验证"] : []),
  ];
  return parts.join(" · ");
}
