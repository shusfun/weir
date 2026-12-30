// 判断模型试判结果展示：分类徽章复用 judge-model.ts 唯一真源，异常/未知 code 时置信度显「未知」。
import { Badge, Notice, NoticeIcon } from "@weir/ui";
import {
  JUDGE_DRAFT_TEST_HINT,
  formatJudgeConfidence,
  formatJudgeVerdictCode,
  judgeVerdictCategoryMeta,
  type JudgeTestResult,
} from "./judge-model";

export const JUDGE_TEST_TOPBAR_HINT = "试判不计入顶栏状态，顶栏只反映真实判断结果";

export function JudgeTestResultNotice({ result, draft = false }: { result: JudgeTestResult; draft?: boolean }) {
  const verdictMeta = judgeVerdictCategoryMeta(result.verdict.category);
  const verdictCode = result.verdict.code ? formatJudgeVerdictCode(result.verdict.code) : null;
  const confidenceText = formatJudgeConfidence(result.verdict);
  const latencyText = Number.isFinite(result.latency_ms) && result.latency_ms >= 0 ? `${Math.round(result.latency_ms)} ms` : "未知";
  return (
    <div className="stack-tight">
      <Notice tone={result.ok ? "ok" : "bad"}>
        <div className="stack-tight">
          <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
            <span className="inline-flex items-center gap-[var(--weir-gap-5)]">
              <NoticeIcon tone={result.ok ? "ok" : "bad"} />
              <strong>{result.ok ? "测试通过" : "测试失败"}</strong>
            </span>
            <Badge variant="soft" tone={verdictMeta.tone}>分类：{verdictMeta.label}</Badge>
            <span className="text-meta tabular-nums">置信度：{confidenceText}</span>
            <span className="text-meta tabular-nums">耗时：{latencyText}</span>
          </div>
          {verdictCode && (
            <div className="text-meta" title={verdictCode.code ? `错误码：${verdictCode.code}` : undefined}>原因：{verdictCode.label}</div>
          )}
          {draft && (
            <div className="text-meta text-[var(--weir-ink-3)]">{JUDGE_DRAFT_TEST_HINT}</div>
          )}
        </div>
      </Notice>
      <small data-slot="judge-test-topbar-hint" className="text-meta text-[var(--weir-ink-3)]">
        {JUDGE_TEST_TOPBAR_HINT}
      </small>
    </div>
  );
}
