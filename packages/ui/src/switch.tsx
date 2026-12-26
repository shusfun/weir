// 来源 codedthemes/uiable switch；本地改为 iOS UISwitch：灰色轨道、打开为绿色，白色拨钮按弹簧落位，按住及切换时拨钮横向弹性拉长。
// 触屏下 .weir-hit 把命中区扩到 44×44。样式见 styles/controls.css 的 .weir-switch。
import { useEffect, useRef, useState } from "react";
import { Switch as SwitchPrimitive } from "@base-ui/react/switch";
import { cn } from "cn";

function Switch({ className, size = "default", onCheckedChange, ...props }: SwitchPrimitive.Root.Props & { size?: "sm" | "default" }) {
  const [toggling, setToggling] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current);
  }, []);

  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      data-size={size}
      data-toggling={toggling ? "true" : undefined}
      className={cn("weir-switch weir-hit peer group/switch", className)}
      onCheckedChange={(checked, details) => {
        setToggling(true);
        if (timer.current) clearTimeout(timer.current);
        timer.current = setTimeout(() => setToggling(false), 140);
        onCheckedChange?.(checked, details);
      }}
      {...props}
    >
      <SwitchPrimitive.Thumb data-slot="switch-thumb" className="weir-switch-thumb" />
    </SwitchPrimitive.Root>
  );
}

export { Switch };
