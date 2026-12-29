# sing-box 用户热增删补丁

本目录存放 Weir 用于自编译 `sing-box` 的补丁与构建脚本，提供运行时按入站全量替换用户表与按用户名撤权断连的能力，无需重启进程。

## 文件清单

- `BASE`：`key=value` 基线，`build.py`、`deploy/e2e.py` 与 `.github/workflows/sing-box.yml` 共用：`sing_box_version`（不带 v）、`patch_revision`（补丁修订号，发布标签为 `sing-box-v<版本>-weir<修订号>`）、`github.com/sagernet/sing-quic` 与 `github.com/sagernet/sing-vmess` 在 `go.mod` 中锁定的版本。
- `sing-box-1.14.11.patch`：`sing-box` 主仓补丁。
- `sing-quic.patch`：`github.com/sagernet/sing-quic` 模块补丁。
- `sing-vmess.patch`：`github.com/sagernet/sing-vmess` 模块补丁。
- `build.py`：仅依赖 Python 标准库的拉取、校验、打补丁、`-race` 测试与交叉编译脚本。

## 补丁内容清单

### `sing-box-1.14.11.patch`

- `adapter/weir_hot_users.go`：定义 `UserKey`、`HotUserInbound`、`V2RayStatsUserUpdater`、`HotUserConflictError`、`HotUserSet` 与严格数组解码 `DecodeHotUsers`。
- 8 种热更新入站实现 `HotUserInbound`（`PrepareUsers` + `CloseUser`）：
  - `protocol/vless/inbound.go`：`vless.Service[adapter.UserKey]`；删 `users` 切片；校验 kTLS 兼容条件是否翻转（翻转返回 409 冲突）；鉴权后按 `HotUserSet` 复核。
  - `protocol/vmess/inbound.go`：`vmess.Service[adapter.UserKey]`；删 `users` 切片；鉴权后按 `HotUserSet` 复核。
  - `protocol/trojan/inbound.go`：`trojan.Service[adapter.UserKey]`；删 `users` 切片；调用 `service.PrepareUsers` 校验重复密码；鉴权后复核。
  - `protocol/shadowsocks/inbound_multi.go`：保留 `ManagedSSMServer` 的 `UpdateUsers`，补充 `PrepareUsers` 与 `HotUserSet` 复核（0 用户启动的单用户 `Inbound` 不实现该接口，返回 409）。
  - `protocol/hysteria2/inbound.go`：`hysteria2.Service[adapter.UserKey]`；删 `userNameList`；`CloseUser` 调底层 `Service.CloseUser` 关闭 QUIC 会话；鉴权后复核。
  - `protocol/tuic/inbound.go`：`tuic.Service[adapter.UserKey]`；删 `userNameList`；`CloseUser` 调底层 `Service.CloseUser` 关闭 QUIC 会话；鉴权后复核。
  - `protocol/anytls/inbound.go`：`atomic.Pointer[anytls.Service]` 整体重建替换；经 context 登记底层 TLS conn，鉴权后复核并在撤权时锁外关闭该用户的全部多路复用会话。
  - `protocol/shadowtls/inbound.go`：`atomic.Pointer[shadowtls.Service]` 整体重建替换；仅 v3 支持热更新，新用户表为空返回 409 冲突；鉴权后复核。
- `transport/trojan/service.go`：`users`/`keys` 合并为 `atomic.Pointer[trojanState[K]]`，新增 `PrepareUsers`。
- `experimental/v2rayapi/stats.go`、`server.go`：`users` 改为 `atomic.Pointer[map[string]bool]`；新增 `PrepareStatsUsers` 且不清空 `counters`；`StatsService()` 在未启用时返回无类型 `nil`。
- `experimental/clashapi/connections.go`：`/connections` metadata 补充 `inboundName`、`inboundUser`。
- `experimental/clashapi/server.go`：`/version` 新增 `"weir_hot_users": 1`；挂载 `/weir` 子路由。
- `experimental/clashapi/weir_users.go`：实现 `PUT /weir/inbounds/{tag}/users`（无 secret 返回 403、鉴权失败 401、请求体 > 2 MiB 返回 413、未知入站 404、不支持/冲突 409、非法用户表 422、close 阶段失败 500；parse/prepare 全通过后才一次性 commit）。
- 补丁单测：`transport/trojan/service_weir_test.go`、`experimental/v2rayapi/stats_weir_test.go`、`experimental/clashapi/weir_users_weir_test.go`、`protocol/trojan/inbound_weir_test.go`、`protocol/shadowtls/inbound_weir_test.go`、`protocol/vless/inbound_weir_test.go`。

### `sing-quic.patch`

- `hysteria2/service.go`：`userMap` 改为 `atomic.Pointer[map[string]U]`；`authenticated` 改为 `atomic.Bool`；增加 `authAccess`、`sessions` 会话表、登记后复核与锁外关闭的 `CloseUser(match func(U) bool) int`。
- `tuic/service.go`：`userMap` 与 `passwordMap` 打包为 `atomic.Pointer[userState[U]]`；增加 `sessions` 会话表、登记后复核与锁外关闭的 `CloseUser(match func(U) bool) int`。
- 补丁单测：`hysteria2/service_weir_test.go`、`tuic/service_weir_test.go`（含并发 `-race` 与真实 loopback QUIC 会话定向断开验证）。

### `sing-vmess.patch`

- `service.go`：新增 `sync.RWMutex` 保护用户表与 legacy alterId 表；锁内不包住连接读写；支持启动时 0 alterId 后热加 alterId > 0 用户时延迟启动刷新 ticker；新增 `service_weir_test.go`。
- `vless/service.go`：`userMap` 与 `userFlow` 合并为 `atomic.Pointer[userState[T]]`，消除并发 `UpdateUsers` 竞态。

## 用法

校验补丁是否能干净应用（含空白符检查）：

```bash
python deploy/sing-box-patches/build.py --version 1.14.11 --check-only
```

Windows 环境若只有 `py` 启动器，请改用 `py`。

构建 Linux 二进制（可传多个架构）：

```bash
python deploy/sing-box-patches/build.py --version 1.14.11 --out dist/cores/staging --arch amd64
python deploy/sing-box-patches/build.py --version 1.14.11 --out dist/cores/staging --arch amd64 arm64
```

产物位置：`<out>/sing-box-<ver>-linux-<arch>/sing-box`。工作目录默认 `<repo>/.cache/sing-box-build`（已被 `.gitignore` 忽略），脚本会自动注入 `GOWORK=off` 避免受 Weir 根 `go.work` 影响。模块副本会被初始化为独立 git 仓库，补丁被跳过即构建失败。

运行 `-race` 单测（需要 gcc / CGO，建议在 Linux CI 或 `golang` 容器中执行；无 gcc 时脚本会非 0 退出，不会静默跳过）：

```bash
python deploy/sing-box-patches/build.py --version 1.14.11 --test-race
```

## 升级到新上游版本（rebase）

1. 将新版本 `sing-box` 标签（如 `v1.14.x`）拉取到独立目录，查看新 `go.mod` 中 `sing-quic` 与 `sing-vmess` 的锁定版本。
2. 对三份源码分别执行 `git apply --3way` 或人工合并冲突（注意补丁须保持 LF 换行并通过 `git apply --check --whitespace=error`）：
   - `sing-box` 主仓导出为 `sing-box-<newver>.patch`（**不要**把 `go.mod` 的临时 `-replace` 行导出进补丁）。
   - `sing-quic`、`sing-vmess` 导出为 `sing-quic.patch`、`sing-vmess.patch`。
3. 更新 `BASE` 的 `sing_box_version` 与两个模块版本；同一上游版本只改补丁时 `patch_revision` 加 1，换上游版本时重置为 1。
4. 依次跑通：
   - `build.py --version <newver> --check-only`
   - `build.py --version <newver> --test-race`（Linux / Docker）
   - `build.py --version <newver> --out dist/cores/staging --arch amd64`
5. 在容器内运行新二进制 `sing-box version`，确认版本与 Tags 均包含 `with_v2ray_api`、`with_clash_api`。
