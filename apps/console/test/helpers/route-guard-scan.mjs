// 验收脚本 .route() 守卫扫描入口：按 JS/Python 规则解析 handler 并检查非 GET 请求不得直接 route.fulfill。
import {
  JS_IDENT_RE,
  PY_IDENT_RE,
  skipStringOrComment,
  stripCommentsPreserveLines,
  findMatchingDelim,
  findMatchingParen,
  isIdentChar,
  findFirstFulfill,
  walkTopLevel,
  maskStringsPreserveOffsets,
  splitTopLevelByChar,
  unwrapOuterParens,
  isStandaloneNonGetCondition,
  isContinueCallExpr,
  isValidGuardBranchStatements,
  pickNearestCandidate,
} from "./route-guard-lexer.mjs";

function nextNonSpaceChar(source, idx) {
  let j = idx;
  while (j < source.length && /\s/.test(source[j])) j += 1;
  return source[j] ?? "";
}

function isJsAsiBoundary(source, stmtStart, nlIdx) {
  const cur = source.slice(stmtStart, nlIdx).trim();
  const nextCh = nextNonSpaceChar(source, nlIdx + 1);
  return Boolean(cur && nextCh !== "." && !/(?:\.|=|&&|\|\||,|\?|:)$/.test(cur));
}

function splitJsTopLevelStatements(body) {
  const stmts = [];
  let start = 0;
  walkTopLevel(body, false, 0, (ch, i) => {
    if (ch === ";" || (ch === "\n" && isJsAsiBoundary(body, start, i))) {
      stmts.push(body.slice(start, i).trim());
      start = i + 1;
    }
  });
  const tail = body.slice(start).trim();
  if (tail) stmts.push(tail);
  return stmts;
}

function readJsSingleStmtEnd(source, start) {
  const end = walkTopLevel(source, false, start, (ch, i) => {
    if (ch === ";" || (ch === "\n" && isJsAsiBoundary(source, start, i))) return { stop: i + 1 };
  });
  return end === -1 ? source.length : end;
}

function findMatchingOpenParenBackward(source, closeIdx) {
  let depth = 1;
  let i = closeIdx - 1;
  while (i >= 0) {
    if (source[i] === ")") depth += 1;
    else if (source[i] === "(" && --depth === 0) return i;
    i -= 1;
  }
  return -1;
}

function prevNonSpaceTokenKind(source, idx) {
  let j = idx - 1;
  let crossedNewline = false;
  while (j >= 0 && /\s/.test(source[j])) {
    if (source[j] === "\n") crossedNewline = true;
    j -= 1;
  }
  if (j < 0) return "start";
  if (source[j] === ";" || source[j] === "}") return "boundary";
  if (source[j] === ")") {
    const open = findMatchingOpenParenBackward(maskStringsPreserveOffsets(source.slice(0, j + 1), false), j);
    if (open !== -1) {
      let k = open - 1;
      while (k >= 0 && /\s/.test(source[k])) k -= 1;
      const wordEnd = k + 1;
      while (k >= 0 && isIdentChar(source[k])) k -= 1;
      const word = source.slice(k + 1, wordEnd);
      if (["if", "for", "while", "with", "switch"].includes(word)) return "control";
    }
    return "boundary";
  }
  const wordEnd = j + 1;
  while (j >= 0 && isIdentChar(source[j])) j -= 1;
  const word = source.slice(j + 1, wordEnd);
  if (word === "else") return "else";
  if (crossedNewline && word !== "do") return "boundary";
  return "other";
}

function hasValidJsGetGuardBefore(body, limitIndex) {
  const found = walkTopLevel(body, false, 0, (ch, i) => {
    if (i >= limitIndex) return { stop: -2 };
    if (ch === "i" && body.startsWith("if", i) && !isIdentChar(body[i - 1]) && !isIdentChar(body[i + 2])) {
      let j = i + 2;
      while (j < body.length && /\s/.test(body[j])) j += 1;
      const prevKind = prevNonSpaceTokenKind(body, i);
      if (body[j] === "(" && (prevKind === "start" || prevKind === "boundary")) {
        const condEnd = findMatchingParen(body, j, false);
        const cond = body.slice(j + 1, condEnd === body.length ? condEnd : condEnd - 1);
        let branchStart = condEnd;
        while (branchStart < body.length && /\s/.test(body[branchStart])) branchStart += 1;
        let branchEnd;
        let branchStmts;
        if (body[branchStart] === "{") {
          branchEnd = findMatchingDelim(body, branchStart, "{", "}", false);
          branchStmts = splitJsTopLevelStatements(
            body.slice(branchStart + 1, branchEnd === body.length ? branchEnd : branchEnd - 1),
          );
        } else {
          branchEnd = readJsSingleStmtEnd(body, branchStart);
          branchStmts = [body.slice(branchStart, branchEnd)];
        }
        if (isStandaloneNonGetCondition(cond, false) && isValidGuardBranchStatements(branchStmts, false)) {
          return { stop: 1 };
        }
        return { skipTo: branchEnd };
      }
    }
  });
  return found === 1;
}

function extractJsArrowBody(source, arrowIdx) {
  let bodyStart = arrowIdx + 2;
  while (bodyStart < source.length && /\s/.test(source[bodyStart])) bodyStart += 1;
  if (source[bodyStart] === "{") {
    const closeBrace = findMatchingDelim(source, bodyStart, "{", "}", false);
    return { kind: "block", body: source.slice(bodyStart + 1, closeBrace === source.length ? closeBrace : closeBrace - 1) };
  }
  const exprEnd = readJsSingleStmtEnd(source, bodyStart);
  return { kind: "expr", body: source.slice(bodyStart, exprEnd) };
}

function extractJsFunctionOrArrow(source, startIdx) {
  let i = startIdx;
  while (i < source.length && /\s/.test(source[i])) i += 1;
  if (source.startsWith("async", i) && !isIdentChar(source[i + 5])) {
    i += 5;
    while (i < source.length && /\s/.test(source[i])) i += 1;
  }
  if (source.startsWith("function", i) && !isIdentChar(source[i + 8])) {
    const openParen = source.indexOf("(", i + 8);
    if (openParen === -1) return null;
    const afterParams = findMatchingParen(source, openParen, false);
    const braceIdx = walkTopLevel(source, false, afterParams, (ch, idx) => {
      if (ch === "{") return { stop: idx };
      if (ch === ";") return { stop: -2 };
    });
    if (braceIdx < 0) return null;
    const closeBrace = findMatchingDelim(source, braceIdx, "{", "}", false);
    return { kind: "block", body: source.slice(braceIdx + 1, closeBrace === source.length ? closeBrace : closeBrace - 1) };
  }
  if (source[i] === "(") {
    const afterParams = findMatchingParen(source, i, false);
    const arrowIdx = walkTopLevel(source, false, afterParams, (ch, idx) => {
      if (ch === "=" && source[idx + 1] === ">") return { stop: idx };
      if (ch === ";" || ch === "{") return { stop: -2 };
    });
    if (arrowIdx < 0) return null;
    return extractJsArrowBody(source, arrowIdx);
  }
  const identMatch = /^[A-Za-z_$][A-Za-z0-9_$]*/.exec(source.slice(i));
  if (identMatch) {
    let p = i + identMatch[0].length;
    while (p < source.length && /\s/.test(source[p])) p += 1;
    if (source.startsWith("=>", p)) return extractJsArrowBody(source, p);
  }
  return null;
}

function findAssignmentEq(source, startIdx) {
  let angle = 0;
  return walkTopLevel(source, false, startIdx, (ch, i) => {
    if (ch === "<") angle += 1;
    else if (ch === ">" && source[i - 1] !== "=") angle = Math.max(0, angle - 1);
    else if (angle === 0 && ch === "=") {
      if (source[i + 1] === ">" || source[i + 1] === "=" || source[i - 1] === "!" || source[i - 1] === "<" || source[i - 1] === ">") {
        return { skipTo: i + (source[i + 1] === ">" || source[i + 1] === "=" ? 2 : 1) };
      }
      return { stop: i };
    } else if (angle === 0 && (ch === ";" || ch === "\n")) {
      return { stop: -1 };
    }
  });
}

function findJsNamedHandler(clean, masked, ident, callIndex) {
  const esc = ident.replace(/[$]/g, "\\$&");
  const candidates = [];
  const fnRe = new RegExp(`(?:^|[^A-Za-z0-9_$.])(?:async\\s+)?function\\s+${esc}\\s*\\(`, "g");
  let m;
  while ((m = fnRe.exec(masked)) !== null) {
    const openParen = clean.indexOf("(", m.index);
    const afterParams = findMatchingParen(clean, openParen, false);
    const braceIdx = walkTopLevel(clean, false, afterParams, (ch, idx) => {
      if (ch === "{") return { stop: idx };
      if (ch === ";") return { stop: -2 };
    });
    if (braceIdx < 0) continue;
    const closeBrace = findMatchingDelim(clean, braceIdx, "{", "}", false);
    candidates.push({
      index: m.index,
      handler: { kind: "block", body: clean.slice(braceIdx + 1, closeBrace === clean.length ? closeBrace : closeBrace - 1) },
    });
  }
  const varRe = new RegExp(`(?:^|[^A-Za-z0-9_$.])(?:const|let|var)\\s+${esc}(?![A-Za-z0-9_$])`, "g");
  while ((m = varRe.exec(masked)) !== null) {
    let afterIdent = m.index + m[0].length;
    while (afterIdent < clean.length && /\s/.test(clean[afterIdent])) afterIdent += 1;
    let eqIdx = -1;
    if (clean[afterIdent] === "=" && clean[afterIdent + 1] !== "=" && clean[afterIdent + 1] !== ">") {
      eqIdx = afterIdent;
    } else if (clean[afterIdent] === ":") {
      eqIdx = findAssignmentEq(clean, afterIdent + 1);
    }
    if (eqIdx === -1) continue;
    const handler = extractJsFunctionOrArrow(clean, eqIdx + 1);
    if (handler) candidates.push({ index: m.index, handler });
  }
  return pickNearestCandidate(candidates, callIndex);
}

function resolveJsHandler(clean, masked, handlerArg, callIndex) {
  if (JS_IDENT_RE.test(handlerArg)) return findJsNamedHandler(clean, masked, handlerArg, callIndex);
  const arrowIdx = walkTopLevel(handlerArg, false, 0, (ch, i) => {
    if (ch === "=" && handlerArg[i + 1] === ">") return { stop: i };
  });
  if (arrowIdx !== -1) return extractJsArrowBody(handlerArg, arrowIdx);
  return extractJsFunctionOrArrow(handlerArg, 0) ?? { kind: "expr", body: handlerArg };
}

function indentWidth(line) {
  let w = 0;
  for (let i = 0; i < line.length; i += 1) {
    if (line[i] === " ") w += 1;
    else if (line[i] === "\t") w += 4;
    else break;
  }
  return w;
}

function findPyTopLevelColon(source, startIdx) {
  return walkTopLevel(source, true, startIdx, (ch, i) => {
    if (ch === ":") return { stop: i };
  });
}

function findPyTopLevelKeyword(source, keyword, startIdx) {
  return walkTopLevel(source, true, startIdx, (ch, i) => {
    if (
      ch === keyword[0] &&
      source.startsWith(keyword, i) &&
      !isIdentChar(source[i - 1]) &&
      !isIdentChar(source[i + keyword.length])
    ) {
      return { stop: i };
    }
  });
}

function extractPyBalancedExpr(source, startIdx) {
  const nl = walkTopLevel(source, true, startIdx, (ch, i) => {
    if (ch === "\n") return { stop: i };
  });
  return source.slice(startIdx, nl === -1 ? source.length : nl).trim();
}

function findPyNamedHandler(clean, masked, ident, callIndex) {
  const candidates = [];
  const defRe = new RegExp(`^([ \\t]*)(?:async\\s+)?def\\s+${ident}\\s*\\(`, "gm");
  let m;
  while ((m = defRe.exec(masked)) !== null) {
    const defIndent = indentWidth(m[1]);
    const openParen = clean.indexOf("(", m.index);
    const colonIdx = findPyTopLevelColon(clean, findMatchingParen(clean, openParen, true));
    if (colonIdx === -1) continue;
    const nl = clean.indexOf("\n", colonIdx + 1);
    const sameLineRest = clean.slice(colonIdx + 1, nl === -1 ? clean.length : nl).trim();
    if (sameLineRest) {
      candidates.push({ index: m.index, handler: { kind: "block", body: sameLineRest } });
      continue;
    }
    if (nl === -1) continue;
    const bodyLines = [];
    for (const line of clean.slice(nl + 1).split("\n")) {
      if (!line.trim()) { bodyLines.push(line); continue; }
      if (indentWidth(line) <= defIndent) break;
      bodyLines.push(line);
    }
    candidates.push({ index: m.index, handler: { kind: "block", body: bodyLines.join("\n") } });
  }
  const lamRe = new RegExp(`^[ \\t]*${ident}\\s*=\\s*lambda\\b`, "gm");
  while ((m = lamRe.exec(masked)) !== null) {
    const colonIdx = findPyTopLevelColon(clean, m.index + m[0].length);
    if (colonIdx === -1) continue;
    candidates.push({ index: m.index, handler: { kind: "lambda", body: extractPyBalancedExpr(clean, colonIdx + 1) } });
  }
  return pickNearestCandidate(candidates, callIndex);
}

function resolvePyHandler(clean, masked, handlerArg, callIndex) {
  const expr = unwrapOuterParens(handlerArg, true);
  if (PY_IDENT_RE.test(expr)) return findPyNamedHandler(clean, masked, expr, callIndex);
  if (/^lambda\b/.test(expr)) {
    const colonIdx = findPyTopLevelColon(expr, "lambda".length);
    if (colonIdx !== -1) return { kind: "lambda", body: expr.slice(colonIdx + 1).trim() };
  }
  return { kind: "expr", body: expr };
}

function extractRouteHandlerArg(args, isPython) {
  if (isPython) {
    for (const arg of args) {
      const m = arg.match(/^handler\s*=(?!=)\s*([\s\S]*)$/);
      if (m) return { arg: m[1].trim(), isKwarg: true };
    }
    if (args.length >= 2 && !/^[A-Za-z_][A-Za-z0-9_]*\s*=(?!=)/.test(args[1])) {
      return { arg: args[1], isKwarg: false };
    }
    return null;
  }
  return args.length >= 2 ? { arg: args[1], isKwarg: false } : null;
}

function hasValidPyGetGuardBefore(body, limitIndex) {
  const lines = body.split("\n");
  let baseIndent = -1;
  let offset = 0;
  for (let idx = 0; idx < lines.length; idx += 1) {
    const line = lines[idx];
    const lineStart = offset;
    offset += line.length + 1;
    const trimmed = line.trim();
    if (!trimmed) continue;
    const ind = indentWidth(line);
    if (baseIndent === -1) baseIndent = ind;
    if (lineStart >= limitIndex) return false;
    if (ind !== baseIndent || !/^if\b/.test(trimmed)) continue;
    const colonIdx = findPyTopLevelColon(trimmed, 2);
    if (colonIdx === -1) continue;
    const cond = trimmed.slice(2, colonIdx).trim();
    const rest = trimmed.slice(colonIdx + 1).trim();
    let suiteStmts = [];
    if (rest) {
      suiteStmts = splitTopLevelByChar(rest, ";", true);
    } else {
      let suiteIndent = -1;
      for (let k = idx + 1; k < lines.length; k += 1) {
        const sl = lines[k];
        const st = sl.trim();
        if (!st) continue;
        const si = indentWidth(sl);
        if (si <= ind) break;
        if (suiteIndent === -1) suiteIndent = si;
        if (si === suiteIndent) suiteStmts.push(...splitTopLevelByChar(st, ";", true));
      }
    }
    if (isStandaloneNonGetCondition(cond, true) && isValidGuardBranchStatements(suiteStmts, true)) {
      return true;
    }
  }
  return false;
}

function isValidPyLambdaGuard(expr) {
  if (findFirstFulfill(expr, true) === -1) return true;
  const s = unwrapOuterParens(expr, true);
  const ifIdx = findPyTopLevelKeyword(s, "if", 0);
  if (ifIdx === -1) return false;
  const elseIdx = findPyTopLevelKeyword(s, "else", ifIdx + 2);
  if (elseIdx === -1) return false;
  return (
    isStandaloneNonGetCondition(s.slice(ifIdx + 2, elseIdx).trim(), true) &&
    isContinueCallExpr(s.slice(0, ifIdx).trim(), true)
  );
}

function isHandlerSafe(handler, isPython) {
  if (handler.kind === "lambda") return isValidPyLambdaGuard(handler.body);
  const firstFulfill = findFirstFulfill(handler.body, isPython);
  if (firstFulfill === -1) return true;
  if (handler.kind !== "block") return false;
  return isPython
    ? hasValidPyGetGuardBefore(handler.body, firstFulfill)
    : hasValidJsGetGuardBefore(handler.body, firstFulfill);
}

export function scanRouteHandlers(source, fileLabel) {
  const isPython = fileLabel.endsWith(".py");
  const clean = stripCommentsPreserveLines(source, isPython);
  const masked = maskStringsPreserveOffsets(clean, isPython);
  const violations = [];
  let i = 0;
  let line = 1;

  while (i < clean.length) {
    const tok = skipStringOrComment(clean, i, isPython);
    if (tok) {
      const end = Math.max(tok.next, i + 1);
      for (let k = i; k < end; k += 1) if (clean[k] === "\n") line += 1;
      i = end;
      continue;
    }
    if (clean.startsWith(".route(", i)) {
      const openParen = i + ".route".length;
      const closeEnd = findMatchingParen(clean, openParen, isPython);
      const argEnd = closeEnd === clean.length && clean[closeEnd - 1] !== ")" ? closeEnd : closeEnd - 1;
      const args = splitTopLevelByChar(clean.slice(openParen + 1, argEnd), ",", isPython);
      const target = extractRouteHandlerArg(args, isPython);
      if (target) {
        const handlerArg = target.arg;
        const unwrappedArg = isPython ? unwrapOuterParens(handlerArg, true) : handlerArg;
        const isNamed = isPython ? PY_IDENT_RE.test(unwrappedArg) : JS_IDENT_RE.test(handlerArg);
        const resolved = isPython
          ? resolvePyHandler(clean, masked, handlerArg, i)
          : resolveJsHandler(clean, masked, handlerArg, i);
        if (!handlerArg) {
          violations.push(`${fileLabel}:${line} (unresolved handler: empty)`);
        } else if (!resolved && isNamed) {
          violations.push(`${fileLabel}:${line} (unresolved handler: ${unwrappedArg})`);
        } else if (target.isKwarg && resolved?.kind === "expr") {
          violations.push(`${fileLabel}:${line} (unresolved handler: ${handlerArg})`);
        } else if (resolved && !isHandlerSafe(resolved, isPython)) {
          violations.push(`${fileLabel}:${line}`);
        }
      }
      i = openParen + 1;
      continue;
    }
    if (clean[i] === "\n") line += 1;
    i += 1;
  }
  return violations;
}
