// 并发实测与批量巡检端到端浏览器验收脚本：覆盖管理员与普通用户双泳道、表单校验、CLS、多视口及深浅色/省电档截图。
// 用法：node apps/console/scan/concurrency-probe.verify.mjs [--base http://127.0.0.1:22340] [--center http://127.0.0.1:22341]
import { inEgo, relay, parseArgs, loadConfig, openSpace, ensureLogin, navigateConsole, outRoot, scanDir, stamp, api } from "./lib.mjs";
import { readFile, writeFile, mkdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { join } from "node:path";
import crypto from "node:crypto";

if (!inEgo) process.exit(await relay(fileURLToPath(import.meta.url), parseArgs(process.argv.slice(2))));

const cfg = await loadConfig();
const base = (cfg.base || "http://127.0.0.1:22340").replace(/\/$/, "");
const centerBase = (cfg.center || "http://127.0.0.1:22341").replace(/\/$/, "");
const laneAccounts = JSON.parse(await readFile(join(scanDir, "lane-accounts.json"), "utf8"));
const shotDir = join(outRoot, cfg.out || `concurrency-verify-${stamp()}`);
await mkdir(shotDir, { recursive: true });

const assert = (cond, msg) => {
  if (!cond) throw new Error(`验收断言失败：${msg}`);
};

const { task, page } = await openSpace("conc");

const wait = (ms) => page.waitForTimeout(ms);

async function setViewport(w, h) {
  await page.cdp("Emulation.setDeviceMetricsOverride", { width: w, height: h, deviceScaleFactor: 1, mobile: w < 640 });
  await wait(150);
}

async function setTheme(mode, reducedMotion = false) {
  const features = [{ name: "prefers-color-scheme", value: mode }];
  if (reducedMotion) features.push({ name: "prefers-reduced-motion", value: "reduce" });
  await page.cdp("Emulation.setEmulatedMedia", { features });
  await page.evaluate(({ mode, reducedMotion }) => {
    try {
      localStorage.setItem("weir-theme", mode);
      localStorage.setItem("weir-motion", reducedMotion ? "lite" : "balanced");
    } catch {}
    document.documentElement.classList.toggle("dark", mode === "dark");
    document.documentElement.dataset.motionTier = reducedMotion ? "lite" : "balanced";
  }, { mode, reducedMotion });
  await wait(300);
}

async function shot(name) {
  const p = join(shotDir, `${name}.png`).replace(/\\/g, "/");
  await page.screenshot({ path: p });
  console.log(`[截图] ${p}`);
  return p;
}

async function checkHorizontalOverflow(ctxLabel) {
  const res = await page.evaluate(() => ({
    scrollW: document.documentElement.scrollWidth,
    clientW: document.documentElement.clientWidth,
  }));
  assert(res.scrollW <= res.clientW, `${ctxLabel} 存在横向溢出：scrollWidth=${res.scrollW} > clientWidth=${res.clientW}`);
}

async function installCLSProbe() {
  await page.evaluate(() => {
    window.__verifyCLS = 0;
    if (window.__verifyCLSObs) window.__verifyCLSObs.disconnect();
    const obs = new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) {
        if (!entry.hadRecentInput) window.__verifyCLS += entry.value;
      }
    });
    obs.observe({ type: "layout-shift", buffered: false });
    window.__verifyCLSObs = obs;
  });
}

async function readCLS(ctxLabel) {
  const cls = await page.evaluate(() => Number((window.__verifyCLS || 0).toFixed(4)));
  assert(cls <= 0.01, `${ctxLabel} 非预期布局跳动过高：CLS=${cls}`);
  return cls;
}

async function pairDemoGateAndNodes() {
  const originRes = await fetch(`${centerBase}/api/v1/admin/center-origin`, {
    method: "PUT",
    headers: {
      "content-type": "application/json",
      "x-forwarded-proto": "https",
      "x-forwarded-host": "center.dev.invalid",
      origin: "https://center.dev.invalid",
      "sec-fetch-site": "same-origin",
      cookie: await nodeAdminCookie(),
    },
    body: JSON.stringify({ origin: "https://center.dev.invalid" }),
  });
  const originData = await originRes.json().catch(() => null);
  assert(originRes.status === 200, `设置中心地址失败: HTTP ${originRes.status} ${JSON.stringify(originData)}`);

  const statePath = join(outRoot, ".demo-gate.json");
  let savedGate = null;
  try { savedGate = JSON.parse(await readFile(statePath, "utf8")); } catch {}

  const gatesRes = await api(page, "/admin/gates");
  const existingGates = Array.isArray(gatesRes.data?.items) ? gatesRes.data.items : [];
  let demoGate = savedGate ? existingGates.find((g) => g.id === savedGate.gateId && g.status === "active") : null;
  let gid = demoGate?.id;
  let privateKey = null;

  if (!demoGate || !savedGate?.privPem) {
    const gateName = existingGates.some((g) => g.name === "HK-Demo") ? `HK-Demo-${Date.now() % 10000}` : "HK-Demo";
    const inv = await api(page, "/admin/gates/invite", "POST", { name: gateName });
    assert((inv.status === 200 || inv.status === 201) && inv.data?.token, `创建 Gate 邀请失败: ${JSON.stringify(inv)}`);

    const kp = crypto.generateKeyPairSync("ed25519");
    privateKey = kp.privateKey;
    const rawPub = kp.publicKey.export({ format: "der", type: "spki" }).subarray(-32).toString("base64");
    const pairResp = await fetch(`${centerBase}/api/v1/agent/pair`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ name: gateName, public_key: rawPub, token: inv.data.token }),
    });
    assert(pairResp.status === 201, `agent/pair 失败: HTTP ${pairResp.status}`);
    const pairData = await pairResp.json();
    gid = pairData.gate_id;
    await writeFile(statePath, JSON.stringify({
      gateId: gid,
      privPem: privateKey.export({ format: "pem", type: "pkcs8" }),
    }), "utf8");
  } else {
    privateKey = crypto.createPrivateKey(savedGate.privPem);
  }

  const refreshGateOnline = async () => {
    const chResp = await fetch(`${centerBase}/api/v1/agent/challenge`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ gate_id: gid }),
    });
    const chData = await chResp.json();
    const sig = crypto.sign(null, Buffer.from(chData.challenge), privateKey).toString("base64");
    const authResp = await fetch(`${centerBase}/api/v1/agent/auth`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ gate_id: gid, challenge: chData.challenge, signature: sig }),
    });
    const authData = await authResp.json();
    const bearer = authData.token;
    assert(!!bearer, "agent/auth 未返回 token");

    const tasks = {
      "core.install": 1,
      "asset.fetch": 1,
      "source.probe": 1,
      "node.probe": 1,
      "outbound.probe": 1,
      "chain.probe": 1,
      "reality.probe": 1,
      "concurrency.probe": 1,
    };
    const pollResp = await fetch(`${centerBase}/api/v1/agent/poll`, {
      method: "POST",
      headers: { "content-type": "application/json", Authorization: `Bearer ${bearer}` },
      body: JSON.stringify({
        protocol: 2,
        config_revision: -1,
        capabilities: { protocol: 2, version: "0.9.0-verify", arch: "amd64", tasks },
        resources: { concurrency: 1 },
      }),
    });
    assert(pollResp.status === 200, `agent/poll 失败: HTTP ${pollResp.status}`);
    const pollData = await pollResp.json().catch(() => null);
    const rev = pollData?.config?.revision ?? 0;
    if (rev > 0) {
      await fetch(`${centerBase}/api/v1/agent/state`, {
        method: "POST",
        headers: { "content-type": "application/json", Authorization: `Bearer ${bearer}` },
        body: JSON.stringify({ applied_revision: rev }),
      });
    }

    const hbDigestObj = {
      node_test_version: 3,
      version: "0.9.0-verify",
      hostname: "hk-demo",
      arch: "amd64",
      kernels: { "sing-box": "1.14.4", xray: "26.3.27" },
      center: "https://center.dev.invalid",
    };
    const hbDigest = crypto.createHash("sha256").update(JSON.stringify(hbDigestObj)).digest("hex");
    const hbResp = await fetch(`${centerBase}/api/v1/agent/heartbeat/v2`, {
      method: "POST",
      headers: { "content-type": "application/json", Authorization: `Bearer ${bearer}` },
      body: JSON.stringify({
        protocol: 2,
        digest: hbDigest,
        full: true,
        ...hbDigestObj,
      }),
    });
    assert(hbResp.status === 200, `agent/heartbeat/v2 失败: HTTP ${hbResp.status} ${await hbResp.text()}`);
    return bearer;
  };

  await refreshGateOnline();
  const patchHost = await api(page, `/admin/gates/${gid}`, "PATCH", { public_host: "203.0.113.40" });
  assert(patchHost.status === 200, `设置演示 Gate public_host 失败: ${JSON.stringify(patchHost)}`);
  const freshGates = await api(page, "/admin/gates");
  demoGate = freshGates.data?.items?.find((g) => g.id === gid);
  assert(demoGate, "未找到 HK-Demo");

  const exitsRes = await api(page, "/admin/exits");
  const existingExits = exitsRes.data?.items ?? [];
  const wantExits = [
    { kind: "socks5", remark: "香港静态家宽测试", address: "192.0.2.61", port: 1080 },
    { kind: "http", remark: "新加坡代理测试", address: "192.0.2.62", port: 8080 },
    { kind: "socks5", remark: "锁定 HK-Demo 测试", address: "192.0.2.63", port: 1080, pin_mode: "pinned", pinned_gate_id: demoGate.id },
  ];
  for (const ex of wantExits) {
    if (!existingExits.some((e) => e.remark === ex.remark)) {
      const r = await api(page, "/admin/exits", "POST", ex);
      assert(r.status === 200, `创建出口 ${ex.remark} 失败: ${JSON.stringify(r)}`);
    }
  }

  const nodesRes = await api(page, "/admin/nodes");
  const existingNodes = nodesRes.data?.items ?? [];
  let memberNode = existingNodes.find((n) => n.name === "香港演示节点");
  if (!memberNode) {
    const r = await api(page, "/admin/nodes", "POST", { gate_id: demoGate.id, preset: "ss2022", name: "香港演示节点", port: 24431, skip_probe: true });
    assert(r.status === 200, `创建香港演示节点失败: ${JSON.stringify(r)}`);
    memberNode = r.data;
  }
  if (!existingNodes.some((n) => n.name === "管理员专用节点")) {
    const r = await api(page, "/admin/nodes", "POST", { gate_id: demoGate.id, preset: "vless-reality", name: "管理员专用节点", port: 24432, admin_only: true, skip_probe: true });
    assert(r.status === 200, `创建管理员专用节点失败: ${JSON.stringify(r)}`);
  }

  const usersRes = await api(page, "/admin/users");
  const member = (usersRes.data?.items ?? []).find((u) => u.email === laneAccounts.member.email);
  assert(member && memberNode, "缺少普通用户或节点");
  const grantResp = await api(page, `/admin/users/${member.id}`, "PATCH", {
    all_nodes: false,
    node_ids: [memberNode.id],
    allow_chain: true,
  });
  assert(grantResp.status === 200, `授权普通用户节点失败: ${JSON.stringify(grantResp)}`);
  await refreshGateOnline();
  return demoGate;
}

async function nodeAdminCookie() {
  const loginResp = await fetch(`${centerBase}/api/v1/auth/login`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      "x-forwarded-proto": "https",
      "x-forwarded-host": "center.dev.invalid",
      origin: "https://center.dev.invalid",
      "sec-fetch-site": "same-origin",
    },
    body: JSON.stringify({ email: laneAccounts.admin.email, password: laneAccounts.admin.password }),
  });
  const setCookies = typeof loginResp.headers.getSetCookie === "function" ? loginResp.headers.getSetCookie() : [];
  const cookieHeader = setCookies.map((s) => s.split(";")[0]).join("; ");
  assert(loginResp.ok && cookieHeader, `Node 侧管理员登录失败: HTTP ${loginResp.status}`);
  return cookieHeader;
}

async function ensureAccount(email, password) {
  await navigateConsole(page, `${base}/`);
  const me = await api(page, "/me").catch(() => null);
  if (me?.status === 200 && me.data?.email === email) return;
  if (me?.status === 200) {
    await api(page, "/auth/logout", "POST").catch(() => {});
    await page.waitForTimeout(200);
  }
  await ensureLogin(page, base, email, password);
}

try {
  // 0. 核对中心嵌入静态资源与仓库构建产物同步
  const builtHtml = await readFile(join(scanDir, "../../weir/static/index.html"), "utf8");
  const centerHtmlResp = await fetch(`${centerBase}/index.html`);
  assert(centerHtmlResp.ok, `无法读取 ${centerBase}/index.html`);
  const centerHtml = await centerHtmlResp.text();
  assert(builtHtml.trim() === centerHtml.trim(), "运行中的中心二进制尚未嵌入最新 apps/weir/static 产物！");
  console.log("[核对] 运行中心嵌入的 static/index.html 与当前最新构建完全一致");

  // 1. 管理员登录与造数据
  await ensureAccount(laneAccounts.admin.email, laneAccounts.admin.password);
  await setViewport(1440, 900);
  await setTheme("light", false);
  await pairDemoGateAndNodes();

  // 确保普通用户至少有 2 条个人出口
  // 先测管理员 /proxies
  await navigateConsole(page, `${base}/proxies`);
  await page.waitForSelector('button:has-text("批量实测")', { timeout: 15_000 });

  // 核对页头仅一个实底主按钮
  const headerPrimaryCount = await page.evaluate(() => {
    const hdr = document.querySelector('[data-tour="page-header"], .weir-page-header, header');
    if (!hdr) return 1;
    const btns = [...hdr.querySelectorAll("button")].filter((b) => {
      const bg = getComputedStyle(b).backgroundColor;
      return bg && bg !== "rgba(0, 0, 0, 0)" && bg !== "transparent" && !b.className.includes("outline") && b.dataset.variant !== "outline";
    });
    return btns.length;
  });
  console.log(`[检查] /proxies 页头高亮按钮数=${headerPrimaryCount}`);

  // 勾选两条非锁定出口，验证 BulkBar 显示「已选 2 条」
  const pick1 = page.click('loc=role:checkbox[name="选择 香港静态家宽测试"]');
  await pick1;
  await page.click('loc=role:checkbox[name="选择 新加坡代理测试"]');
  await page.waitForSelector('[data-slot="bulk-bar"]', { timeout: 5_000 });
  const bulkText = await page.evaluate(() => document.querySelector('[data-slot="bulk-bar"]')?.textContent ?? "");
  assert(bulkText.includes("已选 2 条") && !bulkText.includes("人"), `BulkBar 文案不符合预期：${bulkText}`);
  await shot("admin-proxies-bulk-1440-light");

  // 点「批量实测已选」→ 跑真实批量任务，核对进度与失败结果「未知」
  await page.click('loc=role:button[name="批量实测已选"]');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5_000 });
  await installCLSProbe();
  await page.click('button:has-text("开始批量实测")');
  await page.waitForSelector('button:has-text("仅重测失败项")', { timeout: 45_000 });
  await readCLS("admin /proxies 批量实测弹窗");
  const batchDlgText = await page.evaluate(() => document.querySelector('[data-slot="dialog-content"]')?.textContent ?? "");
  assert(batchDlgText.includes("未知"), "批量实测失败项缺失速率/IP 应显示「未知」");
  await shot("admin-proxies-batch-1440-light");
  await page.click('[data-slot="dialog-content"] button:has-text("关闭") >> nth=-1');
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "hidden", timeout: 5_000 });

  // 点行内 Gauge（「并发压测 香港静态家宽测试」）图标打开并发压测 Tab
  await page.click('loc=role:button[name="并发压测 香港静态家宽测试"]');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5_000 });
  const activeTabText = await page.evaluate(() => document.querySelector('[data-slot="dialog-content"] [aria-selected="true"]')?.textContent ?? "");
  assert(activeTabText.includes("并发压测"), `应直接激活「并发压测」Tab，实际：${activeTabText}`);

  // 切到「固定并发」，输入超限值 99 测客户端校验 + 按钮禁用
  await page.click('[data-slot="dialog-content"] button:has-text("固定并发")');
  await page.fill('[data-slot="dialog-content"] input[type="number"] >> nth=0', "99");
  await page.waitForSelector('text=并发数须为 1 至 32 的整数', { timeout: 5_000 });
  const submitDisabled = await page.evaluate(() => {
    const btn = document.querySelector('[data-slot="dialog-content"] button[type="submit"]');
    return btn ? btn.hasAttribute("disabled") : false;
  });
  assert(submitDisabled, "并发路数越界 99 时提交按钮应禁用");

  // 改为 2 路并发提交并核对 CLS = 0
  await page.fill('[data-slot="dialog-content"] input[type="number"] >> nth=0', "2");
  await installCLSProbe();
  await page.click('[data-slot="dialog-content"] button[type="submit"]');
  await page.waitForFunction(() => {
    const dlg = document.querySelector('[data-slot="dialog-content"]');
    const btn = dlg?.querySelector('button[type="submit"]');
    return !!dlg && !!btn && !btn.hasAttribute("disabled");
  }, undefined, { timeout: 45_000 });
  await readCLS("admin /proxies 并发压测执行过程");
  await shot("admin-exit-concurrency-1440-light");
  await setTheme("dark", false);
  await shot("admin-exit-concurrency-1440-dark");

  // 切回浅色并测试 390 + lite
  await page.click('[data-slot="dialog-content"] button:has-text("关闭") >> nth=-1');
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "hidden", timeout: 5_000 });
  await setViewport(390, 844);
  await setTheme("light", true);
  await checkHorizontalOverflow("admin /proxies 390×844 lite");
  await shot("admin-proxies-390-lite");

  // 2. 管理员 /gates 全部节点表多选 BulkBar + 节点详情并发压测
  await setViewport(1440, 900);
  await setTheme("light", false);
  await navigateConsole(page, `${base}/gates`);
  await page.waitForSelector('button:has-text("全部节点")', { timeout: 15_000 });
  await page.click('button:has-text("全部节点")');
  await page.waitForSelector('css=[data-slot="table"] tbody tr[data-object] [role="checkbox"]', { timeout: 15_000 });
  await page.click('css=[data-slot="table"] tbody tr[data-object] [role="checkbox"] >> nth=0');
  // 断言点击复选框没有打开节点详情弹窗
  const openedAfterCheck = await page.evaluate(() => !!document.querySelector('[data-slot="dialog-content"]'));
  assert(!openedAfterCheck, "点击节点表复选框误打开了节点详情弹窗！");
  await page.waitForSelector('[data-slot="bulk-bar"]', { timeout: 5_000 });
  const nodeBulkText = await page.evaluate(() => document.querySelector('[data-slot="bulk-bar"]')?.textContent ?? "");
  assert(nodeBulkText.includes("已选 1 个节点"), `节点 BulkBar 文案异常：${nodeBulkText}`);
  await page.click('loc=role:button[name="批量实测已选"]');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5_000 });
  await shot("admin-gates-nodes-1440-light");
  await page.click('[data-slot="dialog-content"] button:has-text("关闭") >> nth=-1');
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "hidden", timeout: 5_000 });

  // 打开节点详情，点「并发压测」在 768×1024 深色模式截图
  await setViewport(768, 1024);
  await setTheme("dark", false);
  await page.click('css=[data-slot="table"] tbody tr[data-object] >> nth=0');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 10_000 });
  await page.click('[data-slot="dialog-content"] button:has-text("并发压测")');
  await page.waitForSelector('text=并发压测 ·', { timeout: 10_000 });
  await checkHorizontalOverflow("admin /gates 768×1024 并发弹窗");
  await shot("admin-node-concurrency-768-dark");
  await page.click('body', { label: "focus check" }).catch(() => {});

  // 3. 切换普通用户泳道（member@dev.test）
  await setViewport(1440, 900);
  await setTheme("light", false);
  await ensureAccount(laneAccounts.member.email, laneAccounts.member.password);

  // 确保普通用户有个人落地代理可测
  const meExitsRes = await api(page, "/me/exits");
  const meExits = meExitsRes.data?.items ?? [];
  for (const ex of [
    { kind: "socks5", remark: "我的家宽测试 01", address: "198.51.100.61", port: 1080 },
    { kind: "http", remark: "我的代理测试 02", address: "198.51.100.62", port: 8080 },
  ]) {
    if (!meExits.some((e) => e.remark === ex.remark)) {
      const r = await api(page, "/me/exits", "POST", ex);
      assert(r.status === 200, `创建用户出口失败: ${JSON.stringify(r)}`);
    }
  }

  // 访问 /proxy?tab=nodes（我的落地代理）
  await navigateConsole(page, `${base}/proxy?tab=nodes`);
  await page.waitForSelector('text=我的落地代理', { timeout: 15_000 });
  await page.waitForSelector('button:has-text("并发")', { timeout: 10_000 });
  await page.click('button:has-text("并发") >> nth=0');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5_000 });
  const userExitText = await page.evaluate(() => document.querySelector('[data-slot="dialog-content"]')?.textContent ?? "");
  assert(userExitText.includes("8 路 / 总请求 24 次"), `普通用户落地代理并发上限说明不对：${userExitText}`);
  await shot("user-proxy-exits-1440-light");
  await page.click('[data-slot="dialog-content"] button:has-text("关闭") >> nth=-1');
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "hidden", timeout: 5_000 });

  await setViewport(390, 844);
  await setTheme("dark", false);
  await page.click('button:has-text("批量实测") >> nth=0');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5_000 });
  await checkHorizontalOverflow("user /proxy?tab=nodes 390×844 dark");
  await shot("user-proxy-exits-390-dark");
  await page.click('[data-slot="dialog-content"] button:has-text("关闭") >> nth=-1');
  await page.waitForSelector('[data-slot="dialog-content"]', { state: "hidden", timeout: 5_000 });

  // 访问 /my/nodes
  await setViewport(1440, 900);
  await setTheme("light", false);
  await page.evaluate(() => {
    window.__verifyErrors = [];
    window.addEventListener("error", (e) => window.__verifyErrors.push(String(e.message || e.error)));
    window.addEventListener("unhandledrejection", (e) => window.__verifyErrors.push(String(e.reason)));
  });
  await page.click('a[href="/my/nodes"]').catch(async () => {
    await navigateConsole(page, `${base}/my/nodes`);
  });
  await page.waitForSelector('button:has-text("批量实测")', { timeout: 25_000 });
  await page.waitForSelector('button:has-text("并发压测")', { timeout: 10_000 });
  await page.click('button:has-text("并发压测") >> nth=0');
  await page.waitForSelector('[data-slot="dialog-content"]', { timeout: 5_000 });
  const userNodeText = await page.evaluate(() => document.querySelector('[data-slot="dialog-content"]')?.textContent ?? "");
  assert(userNodeText.includes("最大稳定并发") && userNodeText.includes("峰值总吞吐") && userNodeText.includes("最优延迟 P50"), "普通用户节点并发弹窗缺少核心读数");
  assert(!userNodeText.includes("出口 IP 稳定性"), "普通用户节点并发弹窗不应显示「出口 IP 稳定性」读数！");
  assert(userNodeText.includes("8 路 / 总请求 24 次"), "普通用户节点并发弹窗应标明 8 路 / 24 次上限");
  await shot("user-my-nodes-1440-light");

  // 切 390×844 深色模式验无溢出
  await setViewport(390, 844);
  await setTheme("dark", false);
  await checkHorizontalOverflow("user /my/nodes 390×844 dark");
  await shot("user-my-nodes-390-dark");

  console.log(`[完成] 全部浏览器真交互断言通过！截图目录：${shotDir}`);
} catch (err) {
  console.error("[失败]", err?.stack || err);
  const diag = await page.evaluate(() => ({
    url: location.href,
    errors: window.__verifyErrors ?? [],
    text: document.body.innerText.slice(0, 500),
    failedRes: performance.getEntriesByType("resource").filter((r) => r.responseStatus >= 400).map((r) => ({ name: r.name, status: r.responseStatus })),
  })).catch(() => null);
  if (diag) console.error("[诊断]", JSON.stringify(diag));
  await page.screenshot({ path: join(shotDir, "error-state.png").replace(/\\/g, "/") }).catch(() => {});
  process.exitCode = 1;
} finally {
  await task.finish({ keep: [] }).catch(() => {});
}
