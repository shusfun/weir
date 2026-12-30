// 验收脚本 .route() 守卫扫描共用词法与通用判定 helper：注释/字符串跳过、顶层扫描与独立非 GET 条件/分支守卫判断。
export const JS_IDENT_RE = /^[A-Za-z_$][A-Za-z0-9_$]*$/;
export const PY_IDENT_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;
const JS_METHOD_CALL = "(?:[A-Za-z_$][A-Za-z0-9_$]*\\.)*(?:request\\(\\)\\.method\\(\\)|method\\(\\))";
const JS_NON_GET_RE = new RegExp(
  `^(?:${JS_METHOD_CALL}\\s*!==?\\s*["']GET["']|["']GET["']\\s*!==?\\s*${JS_METHOD_CALL})$`,
);
const PY_METHOD_ATTR = "(?:[A-Za-z_][A-Za-z0-9_]*\\.)*(?:request\\.method|method)";
const PY_NON_GET_RE = new RegExp(
  `^(?:${PY_METHOD_ATTR}\\s*!=\\s*["']GET["']|["']GET["']\\s*!=\\s*${PY_METHOD_ATTR})$`,
);
const PY_EQ_GET_RE = new RegExp(
  `^(?:${PY_METHOD_ATTR}\\s*==\\s*["']GET["']|["']GET["']\\s*==\\s*${PY_METHOD_ATTR})$`,
);

function skipQuoted(source, start, quote) {
  let i = start + quote.length;
  while (i < source.length) {
    if (source[i] === "\\") { i += 2; continue; }
    if (source.startsWith(quote, i)) return i + quote.length;
    i += 1;
  }
  return source.length;
}

function skipTemplateLiteral(source, start) {
  let i = start + 1;
  while (i < source.length) {
    const ch = source[i];
    if (ch === "\\") { i += 2; continue; }
    if (ch === "`") return i + 1;
    if (ch === "$" && source[i + 1] === "{") {
      i += 2;
      let braceDepth = 1;
      while (i < source.length && braceDepth > 0) {
        const tok = skipStringOrComment(source, i, false);
        if (tok) { i = Math.max(tok.next, i + 1); continue; }
        if (source[i] === "{") braceDepth += 1;
        else if (source[i] === "}") braceDepth -= 1;
        i += 1;
      }
      continue;
    }
    i += 1;
  }
  return source.length;
}

export function skipStringOrComment(source, i, isPython) {
  const ch = source[i];
  const next = source[i + 1];
  if (isPython) {
    if (ch === "#") {
      const nl = source.indexOf("\n", i + 1);
      return { next: nl === -1 ? source.length : nl, isComment: true };
    }
    if (source.startsWith('"""', i) || source.startsWith("'''", i)) {
      return { next: skipQuoted(source, i, source.slice(i, i + 3)), isComment: false };
    }
  } else {
    if (ch === "/" && next === "/") {
      const nl = source.indexOf("\n", i + 2);
      return { next: nl === -1 ? source.length : nl, isComment: true };
    }
    if (ch === "/" && next === "*") {
      const end = source.indexOf("*/", i + 2);
      return { next: end === -1 ? source.length : end + 2, isComment: true };
    }
    if (ch === "`") return { next: skipTemplateLiteral(source, i), isComment: false };
  }
  if (ch === '"' || ch === "'") return { next: skipQuoted(source, i, ch), isComment: false };
  return null;
}

export function stripCommentsPreserveLines(source, isPython) {
  let out = "";
  let i = 0;
  while (i < source.length) {
    const tok = skipStringOrComment(source, i, isPython);
    if (tok) {
      const end = Math.max(tok.next, i + 1);
      const slice = source.slice(i, end);
      out += tok.isComment ? slice.replace(/[^\n]/g, " ") : slice;
      i = end;
      continue;
    }
    out += source[i];
    i += 1;
  }
  return out;
}

export function findMatchingDelim(source, openIdx, openChar, closeChar, isPython) {
  let depth = 1;
  let i = openIdx + 1;
  while (i < source.length) {
    const tok = skipStringOrComment(source, i, isPython);
    if (tok) { i = Math.max(tok.next, i + 1); continue; }
    if (source[i] === openChar) depth += 1;
    else if (source[i] === closeChar && --depth === 0) return i + 1;
    i += 1;
  }
  return source.length;
}

export function findMatchingParen(source, openParen, isPython) {
  return findMatchingDelim(source, openParen, "(", ")", isPython);
}

export function isIdentChar(ch) {
  return ch !== undefined && /[A-Za-z0-9_$]/.test(ch);
}

export function findFirstFulfill(source, isPython) {
  let i = 0;
  while (i < source.length) {
    const tok = skipStringOrComment(source, i, isPython);
    if (tok) { i = Math.max(tok.next, i + 1); continue; }
    if (source.startsWith("fulfill", i) && !isIdentChar(source[i - 1])) {
      let j = i + "fulfill".length;
      while (j < source.length && /\s/.test(source[j])) j += 1;
      if (source[j] === "(") return i;
    }
    i += 1;
  }
  return -1;
}

export function walkTopLevel(source, isPython, startIdx, onChar) {
  let paren = 0;
  let brace = 0;
  let bracket = 0;
  let i = startIdx;
  while (i < source.length) {
    const tok = skipStringOrComment(source, i, isPython);
    if (tok) { i = Math.max(tok.next, i + 1); continue; }
    const ch = source[i];
    if (paren === 0 && brace === 0 && bracket === 0) {
      const action = onChar(ch, i);
      if (action && typeof action === "object") {
        if ("stop" in action) return action.stop;
        if ("skipTo" in action) { i = Math.max(action.skipTo, i + 1); continue; }
      }
    }
    if (ch === "(") paren += 1;
    else if (ch === ")") paren = Math.max(0, paren - 1);
    else if (ch === "{") brace += 1;
    else if (ch === "}") brace = Math.max(0, brace - 1);
    else if (ch === "[") bracket += 1;
    else if (ch === "]") bracket = Math.max(0, bracket - 1);
    i += 1;
  }
  return -1;
}

export function maskStringsPreserveOffsets(source, isPython) {
  let out = "";
  let i = 0;
  while (i < source.length) {
    const tok = skipStringOrComment(source, i, isPython);
    if (tok && !tok.isComment) {
      const end = Math.max(tok.next, i + 1);
      out += source.slice(i, end).replace(/[^\n]/g, " ");
      i = end;
      continue;
    }
    out += source[i];
    i += 1;
  }
  return out;
}

export function splitTopLevelByChar(source, sep, isPython) {
  const parts = [];
  let start = 0;
  walkTopLevel(source, isPython, 0, (ch, i) => {
    if (ch === sep) {
      parts.push(source.slice(start, i).trim());
      start = i + 1;
    }
  });
  const tail = source.slice(start).trim();
  if (tail || parts.length > 0) parts.push(tail);
  return parts;
}

export function unwrapOuterParens(text, isPython) {
  let s = text.trim();
  while (s.startsWith("(") && findMatchingParen(s, 0, isPython) === s.length) {
    s = s.slice(1, -1).trim();
  }
  return s;
}

export function isStandaloneNonGetCondition(cond, isPython) {
  const s = unwrapOuterParens(cond, isPython);
  if (!isPython) return JS_NON_GET_RE.test(s);
  if (PY_NON_GET_RE.test(s)) return true;
  if (/^not\s+/.test(s)) {
    return PY_EQ_GET_RE.test(unwrapOuterParens(s.replace(/^not\s+/, ""), true));
  }
  return false;
}

function stripTrailingSemicolon(stmt) {
  let s = stmt.trim();
  if (s.endsWith(";")) s = s.slice(0, -1).trim();
  return s;
}

export function isContinueCallExpr(expr, isPython) {
  const s = stripTrailingSemicolon(expr);
  if (!s || findFirstFulfill(s, isPython) !== -1) return false;
  const noAwait = s.replace(/^await\s+/, "");
  const headRe = isPython
    ? /^(?:[A-Za-z_][A-Za-z0-9_]*\.)+continue_?\s*\(/
    : /^(?:[A-Za-z_$][A-Za-z0-9_$]*\.)+continue\s*\(/;
  const m = headRe.exec(noAwait);
  if (!m) return false;
  let pos = findMatchingParen(noAwait, m[0].length - 1, isPython);
  while (pos < noAwait.length) {
    while (pos < noAwait.length && /\s/.test(noAwait[pos])) pos += 1;
    if (pos >= noAwait.length) return true;
    if (!isPython && noAwait.startsWith(".catch", pos)) {
      let j = pos + ".catch".length;
      while (j < noAwait.length && /\s/.test(noAwait[j])) j += 1;
      if (noAwait[j] !== "(") return false;
      pos = findMatchingParen(noAwait, j, false);
      continue;
    }
    return false;
  }
  return true;
}

function isValidContinueReturnStmt(stmt, isPython) {
  const s = stripTrailingSemicolon(stmt);
  if (!/^return\b/.test(s)) return false;
  return isContinueCallExpr(s.slice("return".length).trim(), isPython);
}

export function isValidGuardBranchStatements(stmts, isPython) {
  let seenContinue = false;
  for (const raw of stmts) {
    const stmt = stripTrailingSemicolon(raw);
    if (!stmt) continue;
    if (isValidContinueReturnStmt(stmt, isPython)) return true;
    if (isContinueCallExpr(stmt, isPython)) {
      seenContinue = true;
      continue;
    }
    if (findFirstFulfill(stmt, isPython) !== -1) return false;
    if (seenContinue && /^return\b/.test(stmt)) return true;
  }
  return false;
}

export function pickNearestCandidate(candidates, callIndex) {
  if (candidates.length === 0) return null;
  const before = candidates.filter((c) => c.index <= callIndex);
  return (before.length > 0 ? before[before.length - 1] : candidates[0]).handler;
}
