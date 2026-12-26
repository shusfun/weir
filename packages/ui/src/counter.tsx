// 机械滚动计数器（Counter）与行内短状态微过渡（InlineMorph）：
// Counter：每一位是一条 0-9 数字带，数值变化时各位独立滚动；lite 档直接换数字。
// InlineMorph（交互参考 LeiBox 行内文字变形，实现为自写）：行内短状态文本/数字切换时的平顺垂直位移微过渡，lite 档直接替换。
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "cn";
import { useMotionTier } from "./motion-tier";

const copies = 6;
const middle = 30; // 静止时停在第 4 份，向上向下各可走 29 格
const strip = Array.from({ length: copies * 10 }, (_, i) => i % 10);

function Column({ digit, turns, dir, tick }: { digit: number; turns: number; dir: number; tick: number }) {
  const [state, setState] = useState({ index: middle + digit, animate: false });
  const prev = useRef(digit);
  useLayoutEffect(() => {
    const p = prev.current;
    prev.current = digit;
    if (!dir) return;
    const steps = (dir > 0 ? (digit - p + 10) % 10 : (p - digit + 10) % 10) + 10 * turns;
    if (!steps) return;
    setState({ index: middle + p + dir * steps, animate: true });
  }, [digit, turns, dir, tick]);
  return (
    <span className="weir-counter-digit" aria-hidden>
      <span
        className="weir-counter-strip"
        style={{
          transform: `translateY(${-state.index * 1.2}em)`,
          transition: state.animate ? "transform var(--weir-settle) var(--weir-decel)" : "none",
        }}
        // 停稳后无动画地归位到中间一份，下次可继续双向滚动
        onTransitionEnd={() => setState({ index: middle + digit, animate: false })}
      >
        {strip.map((n, i) => (
          <span key={i} data-d={n} />
        ))}
      </span>
    </span>
  );
}

const numeric = /^([+-]?[\d,]*\.?\d+)(.*)$/;
// 只有“数字 + 可选单位”才滚动；日期、版本号、未知、长期有效等保持静态
export function isCountable(value: unknown) {
  if (typeof value === "number") return Number.isFinite(value);
  if (typeof value !== "string") return false;
  const m = numeric.exec(value.trim());
  return !!m && !/\d/.test(m[2]);
}

function Counter({ value, framed = false, className }: { value: string | number; framed?: boolean; className?: string }) {
  const tier = useMotionTier();
  const text = String(value).trim();
  const match = numeric.exec(text);
  const head = match ? match[1] : text;
  const tail = match ? match[2] : "";
  const amount = Number(head.replace(/[,.]/g, ""));
  // 渲染期派生上一次数值，保证子列拿到的是本次变化量
  const [snap, setSnap] = useState({ amount, delta: 0, tick: 0 });
  if (snap.amount !== amount) setSnap({ amount, delta: amount - snap.amount, tick: snap.tick + 1 });

  if (tier === "lite") {
    return (
      <span className={cn("weir-counter", className)} data-framed={framed}>
        <span className="weir-counter-static">{head}</span>
        {tail && <span className="weir-counter-static weir-readout-unit">{tail}</span>}
      </span>
    );
  }

  const dir = Math.sign(snap.delta);
  const chars = [...head];
  let position = chars.filter((c) => /\d/.test(c)).length;
  return (
    <span className={cn("weir-counter", className)} data-framed={framed}>
      <span className="sr-only">{text}</span>
      <span className="weir-counter-visual" aria-hidden="true">
        {chars.map((c, i) => {
          if (!/\d/.test(c)) return <span key={"s" + i} className="weir-counter-static" data-t={c} />;
          position -= 1;
          const turns = Math.min(2, Math.floor(Math.abs(snap.delta) / 10 ** (position + 1)));
          return <Column key={"d" + (chars.length - i)} digit={Number(c)} turns={turns} dir={dir} tick={snap.tick} />;
        })}
        {tail && <span className="weir-counter-static weir-readout-unit" data-t={tail} />}
      </span>
    </span>
  );
}

type InlineMorphProps = {
  value: ReactNode;
  morphKey?: string | number;
  countDigits?: boolean;
  className?: string;
};

function InlineMorph({
  value,
  morphKey,
  countDigits = true,
  className,
}: InlineMorphProps) {
  const tier = useMotionTier();
  const key = morphKey ?? (typeof value === "string" || typeof value === "number" ? String(value) : undefined);

  // 如果传入纯数字或「数字 + 单位」且允许数字滚动，交给 Counter 做连续滚动
  if (countDigits && isCountable(value)) {
    return <Counter value={value as string | number} className={className} />;
  }

  const [curr, setCurr] = useState<{ key: string | number | undefined; node: ReactNode; seq: number }>({
    key,
    node: value,
    seq: 0,
  });
  const [exiting, setExiting] = useState<{ node: ReactNode; seq: number } | null>(null);

  useEffect(() => {
    if (key === curr.key) {
      if (value !== curr.node) setCurr((prev) => ({ ...prev, node: value }));
      return;
    }
    if (tier !== "lite") {
      setExiting({ node: curr.node, seq: curr.seq });
    } else {
      setExiting(null);
    }
    setCurr((prev) => ({ key, node: value, seq: prev.seq + 1 }));
  }, [key, value, tier]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!exiting) return;
    const t = setTimeout(() => setExiting(null), 260);
    return () => clearTimeout(t);
  }, [exiting]);

  if (tier === "lite") {
    return <span data-slot="inline-morph" className={cn("inline-block", className)}>{value}</span>;
  }

  return (
    <span data-slot="inline-morph" className={cn("weir-inline-morph", className)}>
      {exiting && (
        <span key={`exit-${exiting.seq}`} className="weir-inline-morph-exit" aria-hidden>
          {exiting.node}
        </span>
      )}
      <span key={`enter-${curr.seq}`} className={curr.seq > 0 ? "weir-inline-morph-enter" : undefined}>
        {curr.node}
      </span>
    </span>
  );
}

export { Counter, InlineMorph };
export type { InlineMorphProps };
