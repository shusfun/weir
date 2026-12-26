// 生产构建产物门禁：在 pnpm build 之后运行。
// 校验：
// 1. index.html 的 <script> 与 <link rel="modulepreload"> 不含 three chunk；
// 2. 主入口 JS chunk 不含 three 核心符号（WebGLRenderer / SphereGeometry / UnrealBloomPass）；
// 3. apps/weir/static/assets 不含 linkmap-demo 与 relation-demo-bar；
// 4. 贴图已通过 ES import 输出到 /assets/ 且带哈希，不存在 public/textures 遗留目录。
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const staticDir = path.resolve(__dirname, "../../weir/static");
const assetsDir = path.join(staticDir, "assets");
const indexPath = path.join(staticDir, "index.html");

assert.ok(fs.existsSync(indexPath), `缺少构建入口：${indexPath}，请先运行 pnpm build`);
assert.ok(fs.existsSync(assetsDir), `缺少构建产物目录：${assetsDir}，请先运行 pnpm build`);

const indexHtml = fs.readFileSync(indexPath, "utf8");
const files = fs.readdirSync(assetsDir);

// 1. 禁止 modulepreload 或入口 script 引用 three chunk
const scriptRefs = [...indexHtml.matchAll(/<script[^>]+src="([^"]+)"/gi)].map((m) => m[1]);
const preloadRefs = [...indexHtml.matchAll(/<link[^>]+rel="modulepreload"[^>]+href="([^"]+)"/gi)].map((m) => m[1]);
const entryRefs = [...scriptRefs, ...preloadRefs];

assert.ok(entryRefs.length > 0, "index.html 未发现入口 script 或 modulepreload 引用");
for (const ref of entryRefs) {
  assert.ok(!/three/i.test(ref), `入口或 modulepreload 不应引用 three chunk：${ref}`);
  assert.ok(!/linkmap-demo|relation-demo-bar/i.test(ref), `入口不应引用 demo chunk：${ref}`);
}

// 2. 检查主入口 JS 内容不含 three 标识
const entryJsFiles = entryRefs
  .filter((ref) => ref.endsWith(".js"))
  .map((ref) => path.join(staticDir, ref.replace(/^\//, "")))
  .filter((full) => fs.existsSync(full));

assert.ok(entryJsFiles.length > 0, "未找到 index.html 指向的入口 JS 文件");
for (const file of entryJsFiles) {
  const code = fs.readFileSync(file, "utf8");
  for (const marker of ["WebGLRenderer", "UnrealBloomPass", "EffectComposer", "SphereGeometry", "THREE.ShaderMaterial"]) {
    assert.ok(!code.includes(marker), `主入口 chunk ${path.basename(file)} 不应包含 three 符号：${marker}`);
  }
}

// 3. 生产产物不得包含 linkmap-demo / relation-demo-bar 文件或内容
for (const name of files) {
  assert.ok(!/linkmap-demo|relation-demo-bar/i.test(name), `生产产物不应包含 demo chunk：${name}`);
}
const jsFiles = files.filter((f) => f.endsWith(".js"));
for (const name of jsFiles) {
  const code = fs.readFileSync(path.join(assetsDir, name), "utf8");
  assert.ok(!code.includes("LINKMAP_DEMO_SCENARIOS") && !code.includes("buildLinkMapDemo"), `生产产物 JS 不应包含 demo 代码：${name}`);
}

// 4. 贴图必须在 /assets/ 下带哈希，不得留在 /textures/
assert.ok(!fs.existsSync(path.join(staticDir, "textures")), "构建产物中不应再存在 public/textures 目录");
assert.ok(files.some((f) => /^earth-day-2k-[A-Za-z0-9_-]+\.jpg$/.test(f)), "缺少带哈希的 earth-day-2k 贴图产物");
assert.ok(files.some((f) => /^earth-night-2k-[A-Za-z0-9_-]+\.jpg$/.test(f)), "缺少带哈希的 earth-night-2k 贴图产物");

console.log(
  JSON.stringify(
    {
      ok: true,
      entryRefs: entryRefs.length,
      totalAssets: files.length,
      threeChunk: files.find((f) => /^three-.*\.js$/.test(f)) ?? null,
      textures: files.filter((f) => /^earth-(day|night)-2k-.*\.jpg$/.test(f)),
    },
    null,
    2,
  ),
);
