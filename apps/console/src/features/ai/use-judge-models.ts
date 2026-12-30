// 判断模型列表拉取：条件满足时按签名去重并防抖 600ms 自动拉取（首次挂载满足条件即拉），
// 请求在签名变化或卸载时作废，绝不让旧响应覆盖新列表；手动点击始终可拉。不设轮询定时器。
import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, errorMessage } from "../../api";
import { formatJudgeVerdictCode, type JudgeFormDraft, type JudgeSettings } from "./judge-model";
import {
  buildJudgeModelsPayload,
  isJudgeBaseURLChanged,
  isJudgeLoopbackURL,
  isJudgeProtocol,
  isValidJudgeBaseURL,
  judgePathHasEndpoint,
  normalizeJudgeBaseURL,
  parseValidJudgeBaseURL,
  type JudgeModelItem,
  type JudgeModelsPayload,
  type JudgeModelsResponse,
} from "./judge-protocol";

export const JUDGE_MODELS_DEBOUNCE_MS = 600;

export type JudgeModelsFetcher = (
  payload: JudgeModelsPayload,
  signal?: AbortSignal,
) => Promise<JudgeModelsResponse>;

export interface JudgeModelsState {
  models: JudgeModelItem[];
  truncated: boolean;
  fetched: boolean;
  loading: boolean;
  error: string;
}

const EMPTY_STATE: JudgeModelsState = {
  models: [],
  truncated: false,
  fetched: false,
  loading: false,
  error: "",
};

// 签名不包含 API Key 原文，只包含 Key 是否非空。
export function buildJudgeModelsSignature(
  form: Pick<JudgeFormDraft, "protocol" | "base_url" | "key" | "clear_key">,
): string {
  return [
    form.protocol.trim(),
    normalizeJudgeBaseURL(form.base_url),
    form.key.trim() !== "" ? "1" : "0",
    form.clear_key ? "1" : "0",
  ].join("|");
}

export function shouldAutoFetchJudgeModels(
  form: Pick<JudgeFormDraft, "protocol" | "base_url" | "key" | "clear_key">,
  settings: Pick<JudgeSettings, "base_url" | "key_set">,
  lastFetchedSignature: string | null,
): { shouldFetch: boolean; signature: string } {
  const signature = buildJudgeModelsSignature(form);
  const protoOk = isJudgeProtocol(form.protocol.trim());
  const urlOk = isValidJudgeBaseURL(form.base_url);
  const hasKey = form.key.trim() !== "";
  const conflict = form.clear_key && hasKey;
  const canReuseSavedKey =
    !form.clear_key &&
    Boolean(normalizeJudgeBaseURL(settings.base_url)) &&
    !isJudgeBaseURLChanged(form.base_url, settings.base_url) &&
    settings.key_set;
  const loopback = urlOk && isJudgeLoopbackURL(form.base_url);
  const canFetch = protoOk && urlOk && !conflict && (hasKey || canReuseSavedKey || loopback);
  return {
    shouldFetch: canFetch && signature !== lastFetchedSignature,
    signature,
  };
}

export function formatJudgeModelsError(err: unknown): string {
  if (err instanceof ApiError) {
    const info = formatJudgeVerdictCode(err.code);
    if (info.known) return info.label;
    return err.message || errorMessage(err.code);
  }
  if (err instanceof Error && err.message) {
    return err.message;
  }
  return "拉取模型列表失败";
}

export function shouldShowCustomModelBadge(
  model: string,
  state: Pick<JudgeModelsState, "fetched" | "error" | "models">,
): boolean {
  const current = model.trim();
  if (!current || !state.fetched || state.error) return false;
  return !state.models.some((item) => item.id === current);
}

export function useJudgeModels({
  form,
  settings,
  onFetchModels,
  debounceMs = JUDGE_MODELS_DEBOUNCE_MS,
}: {
  form: Pick<JudgeFormDraft, "protocol" | "base_url" | "key" | "clear_key">;
  settings: Pick<JudgeSettings, "base_url" | "key_set">;
  onFetchModels?: JudgeModelsFetcher;
  debounceMs?: number;
}) {
  const [state, setState] = useState<JudgeModelsState>(EMPTY_STATE);
  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const inFlightSigRef = useRef<string | null>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastSigRef = useRef<string | null>(null);
  const didMountCheckRef = useRef(false);
  const mountedRef = useRef(true);
  const fetcherRef = useRef(onFetchModels);
  fetcherRef.current = onFetchModels;

  const formRef = useRef(form);
  formRef.current = form;

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const abortInFlight = useCallback(() => {
    seqRef.current += 1;
    if (abortRef.current) {
      const abortedSig = inFlightSigRef.current;
      inFlightSigRef.current = null;
      abortRef.current.abort();
      abortRef.current = null;
      if (abortedSig !== null && abortedSig === lastSigRef.current) {
        lastSigRef.current = null;
      }
      setState((prev) => (prev.loading ? { ...prev, loading: false } : prev));
    }
  }, []);

  const clearModels = useCallback(() => {
    clearTimer();
    abortInFlight();
    lastSigRef.current = null;
    setState(EMPTY_STATE);
  }, [abortInFlight, clearTimer]);

  const executeFetch = useCallback(
    async (manual: boolean) => {
      const fetcher = fetcherRef.current;
      if (!fetcher) return;
      const currentForm = formRef.current;
      const signature = buildJudgeModelsSignature(currentForm);
      if (!manual && signature === lastSigRef.current) return;

      if (manual) {
        if (!isJudgeProtocol(currentForm.protocol.trim())) {
          setState((prev) => ({
            ...prev,
            loading: false,
            error: errorMessage("invalid_judge_protocol"),
          }));
          return;
        }
        const parsedUrl = parseValidJudgeBaseURL(currentForm.base_url);
        if (!parsedUrl) {
          setState((prev) => ({
            ...prev,
            loading: false,
            error: errorMessage("invalid_judge_url"),
          }));
          return;
        }
        if (judgePathHasEndpoint(parsedUrl.pathname)) {
          setState((prev) => ({
            ...prev,
            loading: false,
            error: errorMessage("judge_base_url_has_endpoint"),
          }));
          return;
        }
      }

      clearTimer();
      abortInFlight();
      const seq = seqRef.current;
      const controller = new AbortController();
      abortRef.current = controller;
      inFlightSigRef.current = signature;
      lastSigRef.current = signature;

      setState((prev) => ({ ...prev, loading: true, error: "" }));
      try {
        const res = await fetcher(buildJudgeModelsPayload(currentForm), controller.signal);
        if (!mountedRef.current || seq !== seqRef.current || controller.signal.aborted) return;
        const models = Array.isArray(res?.models) ? res.models : [];
        setState({
          models,
          truncated: Boolean(res?.truncated),
          fetched: true,
          loading: false,
          error: "",
        });
      } catch (err) {
        if (!mountedRef.current || seq !== seqRef.current || controller.signal.aborted) return;
        setState((prev) => ({
          ...prev,
          loading: false,
          error: formatJudgeModelsError(err),
        }));
      } finally {
        if (abortRef.current === controller) {
          abortRef.current = null;
          inFlightSigRef.current = null;
        }
      }
    },
    [abortInFlight, clearTimer],
  );

  const signature = buildJudgeModelsSignature(form);
  const savedUrl = settings.base_url;
  const savedKeySet = settings.key_set;

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      clearTimer();
      abortInFlight();
    };
  }, [abortInFlight, clearTimer]);

  useEffect(() => {
    if (!onFetchModels) return;
    const isInitial = !didMountCheckRef.current;
    didMountCheckRef.current = true;

    const decision = shouldAutoFetchJudgeModels(
      formRef.current,
      { base_url: savedUrl, key_set: savedKeySet },
      lastSigRef.current,
    );
    clearTimer();
    if (!decision.shouldFetch) {
      // 签名变化但新条件不满足时，作废旧请求，避免旧响应覆盖新状态。
      if (abortRef.current && decision.signature !== lastSigRef.current) {
        abortInFlight();
      }
      return;
    }
    if (isInitial || debounceMs <= 0) {
      void executeFetch(false);
      return;
    }
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      void executeFetch(false);
    }, debounceMs);
    return clearTimer;
  }, [abortInFlight, clearTimer, debounceMs, executeFetch, onFetchModels, savedKeySet, savedUrl, signature]);

  const fetchManual = useCallback(() => {
    void executeFetch(true);
  }, [executeFetch]);

  return {
    ...state,
    clearModels,
    fetchManual,
  };
}
