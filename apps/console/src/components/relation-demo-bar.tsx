// 仅开发环境渲染的关系视图与全球地图演示场景切换条。
import { Badge, Button, Segmented } from "@weir/ui";
import { LINKMAP_DEMO_SCENARIOS, type LinkMapDemoScenario } from "../lib/linkmap-demo";

export function RelationDemoBar({
  scenario,
  onChange,
  compact = false,
}: {
  scenario: LinkMapDemoScenario | null;
  onChange: (next: LinkMapDemoScenario | null) => void;
  compact?: boolean;
}) {
  const options = compact
    ? LINKMAP_DEMO_SCENARIOS.filter((s) => s.id !== "scale")
    : LINKMAP_DEMO_SCENARIOS;
  return (
    <div className="rel-demo-bar" aria-label="开发演示数据开关">
      <Badge variant="soft" tone="warn">仅 DEV</Badge>
      <span>演示场景：</span>
      <Segmented
        size="sm"
        overflow="wrap"
        value={scenario ?? "real"}
        onValueChange={(v) => onChange(v === "real" ? null : (v as LinkMapDemoScenario))}
        options={[
          ["real", "真实数据"],
          ...options.map((s) => [s.id, s.label] as const),
        ]}
        aria-label="切换演示场景"
      />
      {scenario && (
        <Button size="xs" variant="ghost" onClick={() => onChange(null)}>
          退出演示
        </Button>
      )}
    </div>
  );
}
