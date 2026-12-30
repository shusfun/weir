import test from "node:test";
import assert from "node:assert/strict";
import { registerConsoleTsLoader } from "./helpers/console-test-helper.mjs";

registerConsoleTsLoader();

const { errorMessage, translateErrorCode } = await import("../src/api.ts");
const {
  EMPTY_JUDGE_SETTINGS,
  JUDGE_COST_UNKNOWN_TEXT,
  JUDGE_VERDICT_CODE_LABELS,
  buildJudgePutPayload,
  buildJudgeTestPayload,
  buildJudgeTogglePayload,
  formatJudgeConfidence,
  formatJudgeUsageSummary,
  formatJudgeVerdictCode,
  isJudgeFormDirty,
  judgeHealthCapsuleMeta,
  judgeHealthRowMeta,
  judgeSettingsToDraft,
  judgeVerdictCategoryMeta,
  validateJudgeForm,
} = await import("../src/features/ai/judge-model.ts");
const {
  JUDGE_PROTOCOL_META,
  buildJudgeModelsPayload,
  isJudgeProtocol,
  isSameJudgeDraftSnapshot,
  judgeDraftSnapshot,
  resolveJudgeProtocolInput,
} = await import("../src/features/ai/judge-protocol.ts");
const {
  buildJudgeModelsSignature,
  shouldAutoFetchJudgeModels,
  shouldShowCustomModelBadge,
} = await import("../src/features/ai/use-judge-models.ts");

test("JUDGE_VERDICT_CODE_LABELS 完整覆盖 11 个契约 code，回退 api.ts 文案，未知 code 显式标未知", () => {
  const expected = {
    not_configured: "未配置",
    observation_disabled: "观察点已关闭",
    judge_unreachable: "连不上接口",
    judge_auth_failed: "密钥被拒",
    judge_rate_limited: "接口限流",
    judge_http_error: "接口返回错误",
    invalid_response: "模型输出不合格（已按未知处理）",
    inference_timeout: "超时",
    cancelled: "已取消",
    low_confidence: "把握不足",
    insufficient_evidence: "证据不足",
  };
  assert.deepEqual(Object.keys(JUDGE_VERDICT_CODE_LABELS).sort(), Object.keys(expected).sort());
  for (const [code, label] of Object.entries(expected)) {
    const info = formatJudgeVerdictCode(code);
    assert.equal(info.known, true);
    assert.equal(info.label, label);
  }

  const fallback = formatJudgeVerdictCode("internal_error");
  assert.equal(fallback.known, true);
  assert.equal(fallback.code, "internal_error");
  assert.match(fallback.label, /中心内部错误/);

  const unknown = formatJudgeVerdictCode("provider_weird_code");
  assert.equal(unknown.known, false);
  assert.equal(unknown.code, "provider_weird_code");
  assert.match(unknown.label, /未知/);
  assert.match(unknown.label, /provider_weird_code/);

  const proto = formatJudgeVerdictCode("toString");
  assert.equal(proto.known, false);
  assert.equal(proto.label, "未知（toString）");

  const empty = formatJudgeVerdictCode("");
  assert.equal(empty.known, false);
  assert.equal(empty.label, "未知");

  assert.deepEqual(judgeVerdictCategoryMeta("unknown"), { label: "未知", tone: "neutral" });
  assert.deepEqual(judgeVerdictCategoryMeta("unexpected"), { label: "未知", tone: "neutral" });
  assert.deepEqual(judgeVerdictCategoryMeta("normal"), { label: "正常", tone: "ok" });
  assert.deepEqual(judgeVerdictCategoryMeta("suspicious"), { label: "可疑", tone: "warn" });
});

test("三个暂不可用码经回退得到 api.ts 文案且 known 为 true", () => {
  for (const code of [
    "judge_credentials_unavailable",
    "judge_configuration_unavailable",
    "ai_profile_unavailable",
  ]) {
    assert.equal(Object.hasOwn(JUDGE_VERDICT_CODE_LABELS, code), false, `${code} 不应重复写在专表中`);
    const expectedLabel = translateErrorCode(code);
    assert.notEqual(expectedLabel, code, `api.ts 应收录 ${code} 的中文文案`);
    const info = formatJudgeVerdictCode(code);
    assert.equal(info.known, true);
    assert.equal(info.code, code);
    assert.equal(info.label, expectedLabel);
  }
});

test("formatJudgeUsageSummary 在 usage_reported_calls === 0 或缺失时 token 显未知，费用始终按接口计费金额未知", () => {
  const missing = formatJudgeUsageSummary(null);
  assert.equal(missing.tokensKnown, false);
  assert.equal(missing.tokensText, "未知");
  assert.equal(missing.costText, JUDGE_COST_UNKNOWN_TEXT);

  const unreported = formatJudgeUsageSummary({
    calls: 5,
    failures: 1,
    prompt_tokens: 1200,
    completion_tokens: 300,
    usage_reported_calls: 0,
  });
  assert.equal(unreported.tokensKnown, false);
  assert.equal(unreported.tokensText, "未知");
  assert.equal(unreported.costText, "按接口计费，金额未知");
  assert.equal(unreported.callsText, "5 次（失败 1）");

  const reported = formatJudgeUsageSummary({
    calls: 4,
    failures: 0,
    prompt_tokens: 1200,
    completion_tokens: 300,
    usage_reported_calls: 4,
  });
  assert.equal(reported.tokensKnown, true);
  assert.equal(reported.tokensText, "1,500 tok");
  assert.equal(reported.costText, "按接口计费，金额未知");
  assert.equal(reported.callsText, "4 次");
});

test("validateJudgeForm 校验改地址未填 Key、协议、超时边界与清除密钥冲突", () => {
  const saved = { base_url: "https://api.example.com/v1", key_set: true };

  // 改地址但未填 Key（已存有 Key 且未勾清除） -> judge_key_required
  const changedUrlNoKey = validateJudgeForm(
    {
      protocol: "openai_chat",
      base_url: "https://other.example/v1",
      model: "gpt-4o-mini",
      key: "",
      clear_key: false,
      timeout_seconds: 15,
    },
    saved,
  );
  assert.equal(changedUrlNoKey.valid, false);
  assert.equal(changedUrlNoKey.errorCode, "judge_key_required");
  assert.match(changedUrlNoKey.errors.key, /更换接口地址/);

  // 回归：已存无 Key 时回环换回环不拦
  const savedNoKeyLoopback = validateJudgeForm(
    {
      protocol: "openai_chat",
      base_url: "http://127.0.0.1:9090/v1",
      model: "local-judge",
      key: "",
      clear_key: false,
      timeout_seconds: 15,
    },
    { base_url: "http://127.0.0.1:8080/v1", key_set: false },
  );
  assert.equal(savedNoKeyLoopback.valid, true);

  // 回归：勾清除 Key 后换到本机回环不拦
  const clearKeyToLoopback = validateJudgeForm(
    {
      protocol: "openai_chat",
      base_url: "http://127.0.0.1:8080/v1",
      model: "local-judge",
      key: "",
      clear_key: true,
      timeout_seconds: 15,
    },
    saved,
  );
  assert.equal(clearKeyToLoopback.valid, true);

  // 未知或空协议 -> invalid_judge_protocol 且错误挂 protocol 字段
  for (const badProto of ["", "legacy_openai", "toString"]) {
    const res = validateJudgeForm(
      {
        protocol: badProto,
        base_url: "https://api.example.com/v1",
        model: "gpt-4o-mini",
        key: "",
        clear_key: false,
        timeout_seconds: 15,
      },
      saved,
    );
    assert.equal(res.valid, false, `badProto=${badProto}`);
    assert.equal(res.errorCode, "invalid_judge_protocol");
    assert.ok(res.errors.protocol, `badProto=${badProto} 应挂在 protocol 字段`);
  }

  // 同地址（忽略尾部斜杠）留空 Key -> 保留旧密钥通过
  const sameUrlBlankKey = validateJudgeForm(
    {
      protocol: "openai_chat",
      base_url: "https://api.example.com/v1/",
      model: "gpt-4o-mini",
      key: "",
      clear_key: false,
      timeout_seconds: 15,
    },
    saved,
  );
  assert.equal(sameUrlBlankKey.valid, true);

  // 非回环 HTTP、带账号或查询参数 -> invalid_judge_url
  for (const badUrl of [
    "http://example.com/v1",
    "https://user:pass@api.example.com/v1",
    "https://api.example.com/v1?foo=bar",
    "https://api.example.com/v1#frag",
  ]) {
    const res = validateJudgeForm(
      {
        protocol: "anthropic",
        base_url: badUrl,
        model: "claude-haiku-4-5",
        key: "sk-test",
        clear_key: false,
        timeout_seconds: 15,
      },
      saved,
    );
    assert.equal(res.valid, false, badUrl);
    assert.equal(res.errorCode, "invalid_judge_url", badUrl);
  }

  // 本机回环 HTTP 允许
  const loopback = validateJudgeForm(
    {
      protocol: "gemini",
      base_url: "http://127.0.0.1:8080/v1beta",
      model: "local-judge",
      key: "AIza-local",
      clear_key: false,
      timeout_seconds: 3,
    },
    saved,
  );
  assert.equal(loopback.valid, true);

  // 超时越界
  for (const badTimeout of [0, 2, 61, 15.5, NaN]) {
    const res = validateJudgeForm(
      {
        protocol: "openai_responses",
        base_url: "https://api.example.com/v1",
        model: "gpt-4.1-mini",
        key: "",
        clear_key: false,
        timeout_seconds: badTimeout,
      },
      saved,
    );
    assert.equal(res.valid, false, String(badTimeout));
    assert.ok(res.errors.timeout_seconds, String(badTimeout));
  }

  // 同时填新 Key 并清除 -> 拒绝
  const conflict = validateJudgeForm(
    {
      protocol: "openai_chat",
      base_url: "https://api.example.com/v1",
      model: "gpt-4o-mini",
      key: "sk-new",
      clear_key: true,
      timeout_seconds: 15,
    },
    saved,
  );
  assert.equal(conflict.valid, false);
  assert.equal(conflict.errorCode, "invalid_secret_replacement");
});

test("buildJudgePutPayload / buildJudgeTestPayload / buildJudgeModelsPayload 与 judgeHealthCapsuleMeta 遵循契约", () => {
  const put = buildJudgePutPayload(
    {
      protocol: "anthropic",
      base_url: " https://api.example.com/v1/ ",
      model: " claude-haiku-4-5 ",
      key: "sk-secret",
      clear_key: false,
      timeout_seconds: 15,
    },
    false,
  );
  assert.deepEqual(put, {
    enabled: false,
    protocol: "anthropic",
    base_url: "https://api.example.com/v1",
    model: "claude-haiku-4-5",
    key: "sk-secret",
    clear_key: false,
    timeout_seconds: 15,
  });

  const cleared = buildJudgePutPayload(
    {
      protocol: "openai_chat",
      base_url: "https://api.example.com/v1",
      model: "gpt-4o-mini",
      key: "ignored",
      clear_key: true,
      timeout_seconds: 15,
    },
    false,
  );
  assert.equal(cleared.key, "");
  assert.equal(cleared.clear_key, true);
  assert.equal(cleared.protocol, "openai_chat");

  assert.deepEqual(
    buildJudgeTestPayload({
      protocol: "openai_responses",
      base_url: "https://api.example.com/v1/",
      model: "m1",
      key: "",
      clear_key: false,
      timeout_seconds: 20,
    }),
    { protocol: "openai_responses", base_url: "https://api.example.com/v1", model: "m1", key: "", clear_key: false, timeout_seconds: 20 },
  );
  assert.deepEqual(
    buildJudgeTestPayload({
      protocol: "gemini",
      base_url: "https://api.example.com/v1beta/",
      model: "m1",
      key: "ignored",
      clear_key: true,
      timeout_seconds: 20,
    }),
    { protocol: "gemini", base_url: "https://api.example.com/v1beta", model: "m1", key: "", clear_key: true, timeout_seconds: 20 },
  );
  assert.deepEqual(
    buildJudgeModelsPayload({
      protocol: "anthropic",
      base_url: "https://api.anthropic.com/v1/",
      key: "sk-ant-1",
      clear_key: false,
    }),
    { protocol: "anthropic", base_url: "https://api.anthropic.com/v1", key: "sk-ant-1", clear_key: false },
  );
  assert.deepEqual(
    buildJudgeModelsPayload({
      protocol: "anthropic",
      base_url: "https://api.anthropic.com/v1/",
      key: "ignored",
      clear_key: true,
    }),
    { protocol: "anthropic", base_url: "https://api.anthropic.com/v1", key: "", clear_key: true },
  );

  assert.equal(judgeHealthCapsuleMeta({ state: "disabled" }).visible, false);
  for (const missing of [null, undefined]) {
    assert.deepEqual(judgeHealthCapsuleMeta(missing), {
      visible: true,
      tone: "unknown",
      text: "判断模型 未知",
      detail: "判断模型状态未知",
    });
  }
  assert.deepEqual(judgeHealthCapsuleMeta({ state: "ok", model: "m1" }), {
    visible: true,
    tone: "ok",
    text: "判断模型 在线",
    detail: "模型 m1",
  });
  assert.deepEqual(judgeHealthCapsuleMeta({ state: "failed", code: "judge_auth_failed" }), {
    visible: true,
    tone: "bad",
    text: "判断模型 异常",
    detail: "密钥被拒",
  });
  assert.deepEqual(judgeHealthCapsuleMeta({ state: "unknown", code: "mystery_code" }), {
    visible: true,
    tone: "unknown",
    text: "判断模型 未知",
    detail: "未知（mystery_code）",
  });
});

test("协议未知值不归类、新增态默认 openai_chat、isJudgeFormDirty 纳入协议", () => {
  assert.equal(isJudgeProtocol("openai_chat"), true);
  assert.equal(isJudgeProtocol("openai_responses"), true);
  assert.equal(isJudgeProtocol("anthropic"), true);
  assert.equal(isJudgeProtocol("gemini"), true);
  for (const bad of ["", "azure", "legacy", "toString", null, undefined, 123]) {
    assert.equal(isJudgeProtocol(bad), false, `bad=${String(bad)}`);
  }

  // 新增未配置默认 openai_chat
  assert.equal(resolveJudgeProtocolInput(EMPTY_JUDGE_SETTINGS), "openai_chat");
  assert.equal(judgeSettingsToDraft(EMPTY_JUDGE_SETTINGS).protocol, "openai_chat");
  assert.equal(isJudgeFormDirty(judgeSettingsToDraft(EMPTY_JUDGE_SETTINGS), EMPTY_JUDGE_SETTINGS), false);

  // 已存配置协议为空或非法 -> 保留 "" 要求重选，不静默兜底
  const invalidSaved = {
    enabled: false,
    protocol: "",
    base_url: "https://api.openai.com/v1",
    model: "gpt-4o-mini",
    key_set: true,
    timeout_seconds: 15,
    verified: false,
  };
  assert.equal(resolveJudgeProtocolInput(invalidSaved), "");
  assert.equal(judgeSettingsToDraft(invalidSaved).protocol, "");
  assert.equal(isJudgeFormDirty(judgeSettingsToDraft(invalidSaved), invalidSaved), false);

  const legacySaved = { ...invalidSaved, protocol: "unknown_proto" };
  assert.equal(resolveJudgeProtocolInput(legacySaved), "");

  // 协议变化 -> dirty
  const validSaved = { ...invalidSaved, protocol: "openai_chat" };
  const changedProtoDraft = { ...judgeSettingsToDraft(validSaved), protocol: "anthropic" };
  assert.equal(isJudgeFormDirty(changedProtoDraft, validSaved), true);

  // 快照不含 Key 原文，仅记录 has_key
  const snapA = judgeDraftSnapshot({
    protocol: "openai_chat",
    base_url: "https://api.openai.com/v1/",
    model: " gpt-4o-mini ",
    key: "sk-secret-a",
    clear_key: false,
    timeout_seconds: 15,
  });
  assert.equal(Object.hasOwn(snapA, "key"), false);
  assert.equal(snapA.has_key, true);
  assert.equal(
    isSameJudgeDraftSnapshot(
      snapA,
      judgeDraftSnapshot({
        protocol: "openai_chat",
        base_url: "https://api.openai.com/v1",
        model: "gpt-4o-mini",
        key: "sk-secret-a",
        clear_key: false,
        timeout_seconds: 15,
      }),
    ),
    true,
  );
  assert.equal(
    isSameJudgeDraftSnapshot(
      snapA,
      judgeDraftSnapshot({
        protocol: "openai_chat",
        base_url: "https://api.openai.com/v1",
        model: "gpt-4.1-mini",
        key: "sk-secret-a",
        clear_key: false,
        timeout_seconds: 15,
      }),
    ),
    false,
  );
  assert.equal(Object.keys(JUDGE_PROTOCOL_META).length, 4);
});

test("shouldAutoFetchJudgeModels 真值表与 shouldShowCustomModelBadge", () => {
  const emptySaved = { base_url: "", key_set: false };
  const savedWithKey = { base_url: "https://api.openai.com/v1", key_set: true };

  // 1. 新增态有 Key -> 拉
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "https://api.openai.com/v1", key: "sk-1", clear_key: false },
      emptySaved,
      null,
    ).shouldFetch,
    true,
  );
  // 2. 已存 Key 且地址未变（忽略尾斜杠） -> 拉
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "https://api.openai.com/v1/", key: "", clear_key: false },
      savedWithKey,
      null,
    ).shouldFetch,
    true,
  );
  // 3. 地址变了无 Key -> 不拉
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "https://other.example/v1", key: "", clear_key: false },
      savedWithKey,
      null,
    ).shouldFetch,
    false,
  );
  // 4. clear_key 不复用（非回环不拉）
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "https://api.openai.com/v1", key: "", clear_key: true },
      savedWithKey,
      null,
    ).shouldFetch,
    false,
  );
  // 5. 回环无 Key（包括 clear_key）可拉
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "http://127.0.0.1:8080/v1", key: "", clear_key: false },
      emptySaved,
      null,
    ).shouldFetch,
    true,
  );
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "http://127.0.0.1:8080/v1", key: "", clear_key: true },
      savedWithKey,
      null,
    ).shouldFetch,
    true,
  );
  // 6. 签名未变不重复拉
  const sig = buildJudgeModelsSignature({
    protocol: "openai_chat",
    base_url: "https://api.openai.com/v1",
    key: "sk-abc",
    clear_key: false,
  });
  assert.equal(sig.includes("sk-abc"), false, "签名严禁包含 Key 原文");
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "https://api.openai.com/v1/", key: "sk-xyz", clear_key: false },
      emptySaved,
      sig,
    ).shouldFetch,
    false,
  );
  // 7. 协议非法 / 地址非法 / clear_key 与 key 冲突 -> 不拉
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "bad", base_url: "https://api.openai.com/v1", key: "sk-1", clear_key: false },
      emptySaved,
      null,
    ).shouldFetch,
    false,
  );
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "http://example.com/v1", key: "sk-1", clear_key: false },
      emptySaved,
      null,
    ).shouldFetch,
    false,
  );
  assert.equal(
    shouldAutoFetchJudgeModels(
      { protocol: "openai_chat", base_url: "https://api.openai.com/v1", key: "sk-1", clear_key: true },
      emptySaved,
      null,
    ).shouldFetch,
    false,
  );

  // shouldShowCustomModelBadge
  const models = [{ id: "gpt-4o-mini" }, { id: "gpt-4.1-mini" }];
  assert.equal(shouldShowCustomModelBadge("custom-m", { fetched: false, error: "", models }), false);
  assert.equal(shouldShowCustomModelBadge("custom-m", { fetched: true, error: "密钥被拒", models }), false);
  assert.equal(shouldShowCustomModelBadge("", { fetched: true, error: "", models }), false);
  assert.equal(shouldShowCustomModelBadge("gpt-4o-mini", { fetched: true, error: "", models }), false);
  assert.equal(shouldShowCustomModelBadge("custom-m", { fetched: true, error: "", models }), true);
});

test("validateJudgeForm 与 shouldAutoFetchJudgeModels 拦截端点后缀并放行合法版本路径", () => {
  const emptySaved = { base_url: "", key_set: false };
  const blockedUrls = [
    "https://api.example.com/v1/chat/completions",
    "https://api.example.com/v1/chat/completions/",
    "https://api.example.com/v1/responses",
    "https://api.example.com/v1/messages",
    "https://api.example.com/v1/models",
    "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent",
  ];
  for (const url of blockedUrls) {
    const res = validateJudgeForm(
      {
        protocol: "openai_chat",
        base_url: url,
        model: "gpt-4o-mini",
        key: "sk-test",
        clear_key: false,
        timeout_seconds: 15,
      },
      emptySaved,
    );
    assert.equal(res.valid, false, url);
    assert.equal(res.errorCode, "judge_base_url_has_endpoint", url);
    assert.equal(res.errors.base_url, errorMessage("judge_base_url_has_endpoint"), url);

    assert.equal(
      shouldAutoFetchJudgeModels(
        { protocol: "openai_chat", base_url: url, key: "sk-test", clear_key: false },
        emptySaved,
        null,
      ).shouldFetch,
      false,
      `shouldAutoFetchJudgeModels 应拦截 ${url}`,
    );
  }

  for (const okUrl of [
    "https://api.example.com/v1",
    "https://generativelanguage.googleapis.com/v1beta",
    "https://x/v1/modelsx",
  ]) {
    const res = validateJudgeForm(
      {
        protocol: "openai_chat",
        base_url: okUrl,
        model: "gpt-4o-mini",
        key: "sk-test",
        clear_key: false,
        timeout_seconds: 15,
      },
      emptySaved,
    );
    assert.equal(res.valid, true, okUrl);
    assert.equal(
      shouldAutoFetchJudgeModels(
        { protocol: "openai_chat", base_url: okUrl, key: "sk-test", clear_key: false },
        emptySaved,
        null,
      ).shouldFetch,
      true,
      `shouldAutoFetchJudgeModels 应放行 ${okUrl}`,
    );
  }
});

test("buildJudgeTogglePayload 保留 protocol 且不填密钥，空 protocol 原样透传", () => {
  const withProto = buildJudgeTogglePayload(
    {
      enabled: false,
      protocol: "anthropic",
      base_url: "https://api.anthropic.com/v1/",
      model: " claude-haiku-4-5 ",
      key_set: true,
      timeout_seconds: 20,
      verified: true,
    },
    true,
  );
  assert.deepEqual(withProto, {
    enabled: true,
    protocol: "anthropic",
    base_url: "https://api.anthropic.com/v1",
    model: "claude-haiku-4-5",
    key: "",
    clear_key: false,
    timeout_seconds: 20,
  });

  const emptyProto = buildJudgeTogglePayload(
    {
      enabled: true,
      protocol: "",
      base_url: "https://api.example.com/v1",
      model: "m1",
      key_set: true,
      timeout_seconds: 15,
      verified: true,
    },
    false,
  );
  assert.equal(emptyProto.protocol, "", "空 protocol 不得静默兜底默认值");
  assert.equal(emptyProto.key, "");
  assert.equal(emptyProto.clear_key, false);
  assert.equal(emptyProto.enabled, false);
});

test("formatJudgeConfidence 仅在空 code、low_confidence、insufficient_evidence 且值合法时返回百分比，其余返回未知", () => {
  assert.equal(formatJudgeConfidence({ code: "judge_auth_failed", confidence: 0 }), "未知");
  assert.equal(formatJudgeConfidence({ code: "invalid_response", confidence: 0.4 }), "未知");
  assert.equal(formatJudgeConfidence({ code: "judge_unreachable", confidence: 0 }), "未知");
  assert.equal(formatJudgeConfidence({ code: "provider_weird_code", confidence: 0.8 }), "未知");
  assert.equal(formatJudgeConfidence(null), "未知");
  assert.equal(formatJudgeConfidence(undefined), "未知");

  assert.equal(formatJudgeConfidence({ code: "", confidence: 0.91 }), "91%");
  assert.equal(formatJudgeConfidence({ code: undefined, confidence: 0 }), "0%");
  assert.equal(formatJudgeConfidence({ code: "   ", confidence: 1 }), "100%");
  assert.equal(formatJudgeConfidence({ code: "low_confidence", confidence: 0.42 }), "42%");
  assert.equal(formatJudgeConfidence({ code: "insufficient_evidence", confidence: 0.3 }), "30%");

  assert.equal(formatJudgeConfidence({ code: "", confidence: Number.NaN }), "未知");
  assert.equal(formatJudgeConfidence({ code: "", confidence: Number.POSITIVE_INFINITY }), "未知");
  assert.equal(formatJudgeConfidence({ code: "", confidence: -0.01 }), "未知");
  assert.equal(formatJudgeConfidence({ code: "low_confidence", confidence: 1.01 }), "未知");
});

test("judgeHealthRowMeta 覆盖 ok/failed+judge_http_error/unknown/disabled 与未知 state", () => {
  assert.deepEqual(judgeHealthRowMeta({ state: "ok", model: "gpt-4o-mini" }), {
    badgeLabel: "在线",
    tone: "ok",
    reasonText: null,
  });
  assert.deepEqual(judgeHealthRowMeta({ state: "failed", code: "judge_http_error" }), {
    badgeLabel: "异常",
    tone: "bad",
    reasonText: "接口返回错误",
  });
  assert.deepEqual(judgeHealthRowMeta({ state: "failed", code: "invalid_judge_protocol" }), {
    badgeLabel: "异常",
    tone: "bad",
    reasonText: "接口协议不支持，请从列表选择",
  });
  assert.deepEqual(judgeHealthRowMeta({ state: "failed" }), {
    badgeLabel: "异常",
    tone: "bad",
    reasonText: null,
  });
  assert.deepEqual(judgeHealthRowMeta({ state: "unknown" }), {
    badgeLabel: "未知",
    tone: "warn",
    reasonText: null,
  });
  assert.deepEqual(judgeHealthRowMeta({ state: "unknown", code: "mystery_code" }), {
    badgeLabel: "未知",
    tone: "warn",
    reasonText: "未知（mystery_code）",
  });
  assert.deepEqual(judgeHealthRowMeta({ state: "disabled" }), {
    badgeLabel: "未启用",
    tone: "neutral",
    reasonText: null,
  });
  for (const unknownInput of [null, undefined, { state: "weird_state" }, { state: "available" }]) {
    const meta = judgeHealthRowMeta(unknownInput);
    assert.equal(meta.badgeLabel, "未知");
    assert.equal(meta.tone, "warn");
  }
});
