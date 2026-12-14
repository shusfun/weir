export type PasswordWeakReason =
  | "too_short"
  | "common_password"
  | "contains_email"
  | "repeated_or_sequential"
  | "single_char_class";

const commonWeakPasswords = new Set([
  "password",
  "12345678",
  "123456789",
  "1234567890",
  "qwertyui",
  "qwertyuiop",
  "qwerty123",
  "1q2w3e4r",
  "1q2w3e4r5t",
  "admin123",
  "admin1234",
  "admin888",
  "root1234",
  "letmein1",
  "welcome1",
  "iloveyou",
  "abc12345",
  "abcd1234",
  "11111111",
  "00000000",
  "88888888",
  "66666666",
  "passw0rd",
  "password1",
  "password123",
  "p@ssw0rd",
  "p@ssword",
  "changeme",
  "weir1234",
  "weiradmin",
  "migate123",
  "1234qwer",
  "qwer1234",
  "zxcvbnm1",
  "asdfghjk",
  "a1234567",
  "a12345678",
  "test1234",
  "user1234",
]);

const keyboardSequences = [
  "qwertyuiopasdfghjklzxcvbnm",
  "mnbvcxzlkjhgfdsapoiuytrewq",
  "1qaz2wsx3edc4rfv5tgb6yhn7ujm8ik,9ol.0p;/",
  "/;p0.lo9,ki8mju7nhy6bgt5vfr4cde3xsw2zaq1",
  "zyxwvutsrqponmlkjihgfedcba",
];

function isAsciiAlphaNumStepSequence(chars: string[]): boolean {
  if (chars.length < 3) return false;
  const codes = chars.map((ch) => ch.charCodeAt(0));
  for (let i = 0; i < chars.length; i++) {
    const c = codes[i];
    if (!((c >= 97 && c <= 122) || (c >= 48 && c <= 57)) || Array.from(chars[i]).length !== 1) {
      return false;
    }
  }
  let asc = true;
  let desc = true;
  for (let i = 1; i < codes.length; i++) {
    const diff = codes[i] - codes[i - 1];
    if (diff !== 1) asc = false;
    if (diff !== -1) desc = false;
  }
  return asc || desc;
}

export function accountPasswordError(password: string): string {
  const characters = Array.from(password).length;
  const bytes = new TextEncoder().encode(password).length;
  if (characters < 6 || bytes > 72) {
    return "密码至少 6 个字符，且不能超过 72 字节。";
  }
  return "";
}

export function assessAccountPassword(password: string, email = ""): { weak: boolean; reason: PasswordWeakReason | "" } {
  const chars = Array.from(password);
  if (chars.length < 8) {
    return { weak: true, reason: "too_short" };
  }

  const normalized = password.trim().toLowerCase();
  if (commonWeakPasswords.has(normalized)) {
    return { weak: true, reason: "common_password" };
  }

  const lowerPw = password.toLowerCase();
  const normEmail = email.trim().toLowerCase();
  if (normEmail) {
    const at = normEmail.indexOf("@");
    const hasAt = at >= 0;
    const local = hasAt ? normEmail.slice(0, at) : normEmail;
    if (lowerPw.includes(normEmail) || (hasAt && Array.from(local).length >= 3 && lowerPw.includes(local))) {
      return { weak: true, reason: "contains_email" };
    }
  }

  const distinct = new Set(chars);
  if (distinct.size <= 2) {
    return { weak: true, reason: "repeated_or_sequential" };
  }

  for (const period of [1, 2, 3]) {
    if (chars.length <= period) continue;
    if (chars.every((ch, idx) => ch === chars[idx % period])) {
      return { weak: true, reason: "repeated_or_sequential" };
    }
  }

  const lowerChars = Array.from(lowerPw);
  if (isAsciiAlphaNumStepSequence(lowerChars) || keyboardSequences.some((seq) => seq.includes(lowerPw))) {
    return { weak: true, reason: "repeated_or_sequential" };
  }

  if (chars.length < 12) {
    let hasLower = false;
    let hasUpper = false;
    let hasDigit = false;
    let hasOther = false;
    for (const ch of chars) {
      if (ch >= "a" && ch <= "z") hasLower = true;
      else if (ch >= "A" && ch <= "Z") hasUpper = true;
      else if (ch >= "0" && ch <= "9") hasDigit = true;
      else hasOther = true;
    }
    const classes = [hasLower, hasUpper, hasDigit, hasOther].filter(Boolean).length;
    if (classes <= 1) {
      return { weak: true, reason: "single_char_class" };
    }
  }

  return { weak: false, reason: "" };
}

export function passwordWeakMessage(reason?: string): string {
  switch (reason) {
    case "too_short":
      return "当前密码少于 8 个字符，建议改为更长的密码。";
    case "common_password":
      return "当前密码过于常见，容易被字典猜解，建议更换。";
    case "contains_email":
      return "密码包含账号邮箱信息，容易被猜到，建议更换。";
    case "repeated_or_sequential":
      return "密码为重复或连续字符，容易被猜解，建议更换。";
    case "single_char_class":
      return "建议至少 8 位并混合大小写字母、数字或符号（或使用 12 位以上口令）。";
    default:
      return "当前密码强度偏弱，建议尽快修改。";
  }
}
