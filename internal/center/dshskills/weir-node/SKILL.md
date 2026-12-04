---
name: weir-node
description: 管理员要新建节点、推荐协议、节点连不上或速度慢、要换伪装或协议参数、要删节点，或要按网络场景（移动宽带、UDP 受限、看流媒体）调整节点时使用。
---

# 新建与调整 Weir 节点

## 先查清楚

1. `get_console_context`：管理员可能正停在「新建节点」弹窗里，已经选了方案、VPS 或填了端口；接着他填的往下做，不要让他复述。
2. `list_presets` 读可选的协议方案。推荐协议只在这些方案里选，说出方案名，不要提列表里没有的协议。
3. `list_gates` / `get_gate` 看 VPS 是否在线、配置是否生效、公网地址、正在监听的端口与到期时间；`list_nodes` 看已有节点（含 `role`：`client` / `relay`）。

## 角色与双跳架构

- **`relay` 隐藏落地节点**（`role: "relay"`）：只做国内/中转入口 VPS 的后端落地，**不开放公网客户端入站端口，也不填 `preset` 和证书**；只在同草稿或后续步骤被 `exit.create`（`kind: "node"`, `node_id: "$relay"`）经原生 sing-box SS-2022 UoT 承载流量。
- **`client` 面向客户端节点**（默认 `role: "client"`）：必须选定 `preset`；若要借另一台 VPS 落地，先确认目标 VPS 跑着 `relay`（或已有节点），建好 `exit.create(kind="node")` 再在 `node.create` 传入 `exit_id: "$exit"`。
- 一次全链路一键编排示例（放入同一份 `submit_draft`）：
  1. `node.create`（`gate_id: 后端VPS`, `role: "relay"`, `as: "r"`）
  2. `exit.create`（`kind: "node"`, `node_id: "$r"`, `as: "ex"`）
  3. `node.create`（`gate_id: 入口VPS`, `preset: "ss2022"`, `exit_id: "$ex"`, `as: "entry"`）
  4. `proxy.group_create`（`members: "node:$entry"`, ...；也支持 `chain:$别名`）

## 单源入口锁定与到期

- 对静态家宽或仅允许单来源 IP 访问的外部出口，使用 `pin_mode: "pinned"` 与 `pinned_gate_id` 锁定在唯一入口 VPS。
- 如原绑定 VPS 已删导致出口进入 `pending_rebind`，不能直接启用或使用，须先重绑新入口或改为 `unrestricted`。
- 切换单源出口的绑定入口必须先撤回原入口引用并等待原入口确认与在途探测结束；仅原入口确认已停用或离线时，才传 `confirm_offline_switch: true`。
- `gate.update` 与外部 `exit.create`/`exit.update` 可改 `expires_at`（`YYYY-MM-DD` 或空串清空）；纯改 `expires_at` 不触发配置重生成。`billing_note` 仅管理员界面可见，dsh 不读不写。

## 新建节点

0. 建议先 `list_presets`（带 `gate_id`）：`available: false` 的方案这台 VPS 现在用不了，`why` 是原因，不要提交去试（`relay` 角色不选方案，只要求目标 VPS 能力支持原生 UoT）。
1. 按场景选方案：需要抗探测、不确定网络时用 REALITY 类方案；UDP 受限时避开 Hysteria2 / TUIC；只需要轻量中转时用 Shadowsocks 2022。说明理由与代价。
2. 端口：不指定时系统自动分配（REALITY 优先 443）。管理员想要某个端口时先 `check_port`；`relay` 节点不占公网端口。
3. REALITY 伪装目标：不填时由目标 VPS 用 DoH 解析内置候选，再取 TLS 1.3、h2、无跨域跳转且握手最快的。DoH 失败的候选不算合适。管理员想先看候选站点时调用 `probe_reality`。
4. 节点出口可填已有公共 `exit_id`，或用 `chain_kind`（socks5 / http / https / link / node / source）新建，两者互斥。新建出口资料不要求先选 VPS（`pinned` 单源出口除外）。节点引用时由这台 VPS 实测，不通就不挂上。另一节点出口必须位于不同 VPS。
5. 提交 `node.create` 草稿。可以把后续步骤拼进同一份草稿：`node.create`（as: n）→ `user.create` 或 `user.update`（node_ids 含 "$n"）→ `link.create` / `proxy.group_create`。
6. 一次要建几个节点时放进同一份草稿，不要拆开。
7. 试运行会在 VPS 上用真实内核实测；不通过时按返回的原因改（换伪装目标、换端口、换方案）后重新提交。

## 调整与排查

1. `get_node_state` 读节点参数与 `editable_fields`；`test_node` 实测现在的参数；连不上、断流时读 `get_kernel_diagnostics`。
2. 先判断原因再改：VPS 离线、配置未生效、端口被占用、内核版本不支持这个组合，这些不是改节点参数能解决的，直接告诉管理员原因与该去哪里处理。
3. 只改 `editable_fields` 里的字段；`<redacted>` 是隐藏的机密值，不要猜测或修改。提交 `node.update` 草稿，Weir 实测通过才弹窗。
4. 删节点用 `node.delete`（危险操作，只能是最后一步）；先说明会影响哪些用户。

没有数据时说「未知」，不要说正常。
