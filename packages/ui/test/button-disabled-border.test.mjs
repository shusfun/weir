import { test } from "node:test";
import assert from "node:assert/strict";
import { buttonVariants } from "../src/button.tsx";

const tokenize = (className) => className.split(/\s+/).filter(Boolean);

test("Button default 变体常态带 border border-transparent，禁用态不新增边框宽度类", () => {
  const tokens = tokenize(buttonVariants({ variant: "default" }));

  assert.equal(
    tokens.includes("border"),
    true,
    `default 变体常态应带 border，实际: ${tokens.join(" ")}`,
  );
  assert.equal(
    tokens.includes("border-transparent"),
    true,
    `default 变体常态应带 border-transparent，实际: ${tokens.join(" ")}`,
  );
  assert.equal(
    tokens.includes("disabled:border-[var(--weir-disabled-line)]"),
    true,
    "default 变体禁用态应仅替换边框色为 var(--weir-disabled-line)",
  );
  assert.equal(
    tokens.includes("disabled:border"),
    false,
    "default 变体禁用态不应重复/单独添加 disabled:border",
  );
});

test("Button 全部变体均不存在禁用态单独新增边框宽度的问题", () => {
  for (const variant of ["default", "outline", "secondary", "ghost", "destructive", "link"]) {
    const tokens = tokenize(buttonVariants({ variant }));
    const hasDisabledBorderWidth = tokens.some(
      (t) => t === "disabled:border" || /^disabled:border-(?:\d+|\[)/.test(t) && !t.startsWith("disabled:border-[var(--weir-"),
    );
    if (hasDisabledBorderWidth) {
      assert.equal(
        tokens.includes("border"),
        true,
        `${variant} 变体禁用态改变边框宽度时，常态也必须带 border`,
      );
    }
  }
});
