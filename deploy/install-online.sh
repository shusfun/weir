#!/bin/bash
# Weir 在线安装脚本：
#   curl -sSL https://raw.githubusercontent.com/shusfun/weir/main/deploy/install-online.sh | bash
set -euo pipefail

if [[ -z ${BASH_VERSION:-} ]]; then
  echo "Error: This installer must be run with Bash 4.0 or later." >&2
  exit 1
fi
if [[ ${BASH_VERSION%%.*} -lt 4 ]]; then
  echo "Error: Bash 4.0 or later is required. Current version: $BASH_VERSION" >&2
  exit 1
fi

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m'

GITHUB_REPO=${WEIR_GITHUB_REPO:-shusfun/weir}
CURL_BIN=${WEIR_CURL:-curl}
TTY_DEVICE=${WEIR_DEV_TTY:-/dev/tty}
ROLE_FILE=${WEIR_ROLE_FILE:-/etc/weir/role}
CENTER_CONFIG=${WEIR_CENTER_CONFIG:-/etc/weir/center/config.json}
GATE_CONFIG=${WEIR_GATE_CONFIG:-/etc/weir/gate/agent.json}
VERSION_FILE=${WEIR_VERSION_FILE:-/opt/weir/current/VERSION}
LANG_CHOICE=zh
LISTEN_HOST=127.0.0.1
LISTEN_PORT=19810
ROLE=""
EXPLICIT_ROLE=false
EXPLICIT_LISTEN=false
TARGET_VERSION=""
UNINSTALL_MODE=""
UNINSTALL_MODE_CONFLICT=false
WORKDIR=""
READ_EOF=false
MIRRORS=()
trap '[[ -n ${WORKDIR:-} && -d ${WORKDIR:-} ]] && rm -rf "$WORKDIR"' EXIT
# 中断时同样经由 EXIT 清理临时下载目录
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

declare -A MSG=(
  [zh.info]="信息" [zh.success]="成功" [zh.warning]="警告" [zh.error]="错误"
  [zh.select_lang]="请选择语言 / Select language"
  [zh.lang_zh]="中文" [zh.lang_en]="English" [zh.enter_choice]="请输入选项"
  [zh.title]="Weir 安装"
  [zh.role_title]="选择安装角色"
  [zh.role_control]="中心" [zh.role_gate]="Gate" [zh.role_standalone]="单机（中心 + 本机 Gate）"
  [zh.standalone_pair]="本机 Gate 会在中心初始化完成后自动配对，无需手动 pair"
  [zh.host_prompt]="监听地址" [zh.port_prompt]="监听端口" [zh.invalid_port]="端口必须是 1-65535"
  [zh.plain_http]="非本机监听为明文 HTTP 直连；建议保持 127.0.0.1，由反代提供 HTTPS"
  [zh.proxy_hint]="公共域名按访问请求自动识别；在 1Panel 等反代中指向此地址即可"
  [zh.summary]="监听地址"
  [zh.downloading]="正在下载" [zh.verifying]="正在校验安装包" [zh.installing]="正在安装"
  [zh.done]="安装完成" [zh.visit]="本机监听"
  [zh.menu]="下一步执行 weir，打开中文菜单。服务、初始化、管理员账号和初始化凭证都在菜单里"
  [zh.web_setup]="Web 初始化：用 https://域名 打开向导，填上面打印的初始化凭证（30 分钟有效）"
  [zh.rotate_setup]="凭证过期或找不到时，执行 weir 选 6：没过期就照旧显示，过期了自动换新"
  [zh.cli_setup]="终端初始化：在 weir 菜单里选择，或执行 weir center --setup"
  [zh.one_setup]="不要同时提交 Web 和终端初始化"
  [zh.not_installed]="尚未安装" [zh.upgrading]="正在升级" [zh.current]="当前版本"
  [zh.rollback]="正在回退" [zh.same]="已经是这个版本"
  [zh.installed_detected]="检测到已安装 Weir"
  [zh.menu_upgrade]="升级到最新正式版 / 重新安装修复"
  [zh.menu_uninstall]="卸载"
  [zh.menu_exit]="退出"
  [zh.reinstall_confirm]="确认重新安装以修复服务？ [y/N] "
  [zh.reinstalling]="正在重新安装以修复服务"
  [zh.already_latest]="当前已是最新正式版"
  [zh.role_conflict]="本机已安装其他角色，不能直接切换为 center/gate；请先卸载或改为安装 standalone"
  [zh.gate_paired_conflict]="本机 Gate 已有配对身份，不能直接扩展为 standalone；请先卸载后再安装"
  [zh.exited]="已退出"
  [zh.unknown]="未知"
  [zh.invalid_choice]="无效选项，请重新输入"
  [zh.reinstall_cancelled]="已取消重新安装"
  [zh.uninstall_confirm]="即将卸载 Weir。以下内容按本机角色列出："
  [zh.are_you_sure]="确认继续？[y/N] "
  [zh.cancelled]="卸载已取消"
  [zh.uninstall_mode_keep]="仅卸载程序，保留数据（可重装恢复）"
  [zh.uninstall_mode_purge]="全部删除（含配置、数据目录与已下载内核缓存）"
  [zh.uninstall_mode_cancel]="取消卸载"
  [zh.uninstall_choice_prompt]="请输入选项（1/2/0）: "
  [zh.uninstall_plan_role]="本机角色"
  [zh.uninstall_plan_program]="程序（都会删除）"
  [zh.uninstall_plan_services]="服务（都会停用并删除）"
  [zh.uninstall_plan_config]="配置（选 2 全部删除时删除）"
  [zh.uninstall_plan_data]="数据库/数据目录（选 2 全部删除时删除）"
  [zh.uninstall_plan_kernels]="已下载内核缓存（选 2 全部删除时删除）"
  [zh.uninstall_plan_logs]="日志（不删除）"
  [zh.uninstall_plan_pg_note]="外部 PostgreSQL weir schema 与 Redis weir:* 键不会删除"
  [zh.uninstall_plan_logs_note]="systemd journal 日志不会被卸载脚本清理"
  [zh.uninstall_selected_keep]="已选择：仅卸载程序，保留数据与已下载内核缓存"
  [zh.uninstall_selected_purge]="已选择：全部删除（含配置、数据目录与已下载内核缓存）"
  [zh.uninstall_plan_failed]="无法读取卸载清单（install.sh uninstall-plan 失败或输出无效）"
  [zh.purged]="已删除程序、服务、配置、数据与已下载内核缓存（系统 journal 日志与外部 PostgreSQL/Redis 未动）"
  [zh.need_uninstall_mode]="没有终端或处于非交互模式。卸载必须显式指定 --purge 或 --keep-data（不会默认保留或删除）"
  [zh.uninstall_mode_conflict]="参数冲突：--purge 与 --keep-data 不能同时使用"
  [zh.unknown_option]="未知参数"
  [zh.usage]="用法"
  [zh.cmd_install]="安装最新正式版"
  [zh.cmd_upgrade]="升级到最新正式版"
  [zh.cmd_rollback]="回退到指定版本"
  [zh.cmd_versions]="列出 GitHub Release"
  [zh.cmd_uninstall]="卸载（非交互须显式指定 --purge 或 --keep-data）"
  [zh.opt_version]="指定版本，例如 v0.1.10"
  [zh.opt_keep_data]="仅卸载程序，保留配置、数据与已下载内核缓存"
  [zh.opt_purge]="全部删除（含程序、服务、配置、数据与已下载内核缓存）"
  [zh.env_mirrors]="加速镜像主机名，逗号分隔；off 关闭"
  [zh.direct_slow]="直连 GitHub 下载过慢或失败，改用加速镜像"
  [zh.mirror_failed]="镜像不可用"
  [zh.mirror_bad_sum]="镜像返回的安装包校验不一致，已丢弃"
  [zh.final_direct]="继续直连 GitHub 下载，速度可能较慢"
  [zh.checksum_failed]="压缩包校验失败" [zh.arch_unsupported]="不支持的处理器架构（只支持 amd64 与 arm64）"
  [zh.bad_mirrors]="WEIR_GITHUB_MIRRORS 只能是 off 或逗号分隔的主机名"
  [en.info]="info" [en.success]="success" [en.warning]="warning" [en.error]="error"
  [en.select_lang]="请选择语言 / Select language"
  [en.lang_zh]="中文" [en.lang_en]="English" [en.enter_choice]="Enter choice"
  [en.title]="Weir installer"
  [en.role_title]="Choose role"
  [en.role_control]="Center" [en.role_gate]="Gate" [en.role_standalone]="Standalone (center + local Gate)"
  [en.standalone_pair]="The local Gate pairs itself after the center is initialized; no manual pair needed"
  [en.host_prompt]="Listen address" [en.port_prompt]="Listen port" [en.invalid_port]="Port must be 1-65535"
  [en.plain_http]="A non-local listener serves plain HTTP; prefer 127.0.0.1 behind an HTTPS reverse proxy"
  [en.proxy_hint]="The public domain is detected from each request; point your reverse proxy (e.g. 1Panel) here"
  [en.summary]="Listen address"
  [en.downloading]="Downloading" [en.verifying]="Verifying archive" [en.installing]="Installing"
  [en.done]="Installation complete" [en.visit]="Local listener"
  [en.menu]="Next, run weir to open the Chinese menu for the service, setup, administrator, and setup token"
  [en.web_setup]="Web setup: open https://<domain> and enter the initialization token printed above (valid 30 minutes)"
  [en.rotate_setup]="If the token expired or is lost, run weir and choose 6: it shows the current token, or a fresh one once it has expired"
  [en.cli_setup]="Terminal setup: choose it in weir, or run weir center --setup"
  [en.one_setup]="Do not submit the Web wizard and the terminal wizard at the same time"
  [en.not_installed]="Not installed" [en.upgrading]="Upgrading" [en.current]="Current version"
  [en.rollback]="Rolling back" [en.same]="Already at this version"
  [en.installed_detected]="Existing Weir installation detected"
  [en.menu_upgrade]="Upgrade to latest stable / reinstall to repair"
  [en.menu_uninstall]="Uninstall"
  [en.menu_exit]="Exit"
  [en.reinstall_confirm]="Reinstall to repair the service? [y/N] "
  [en.reinstalling]="Reinstalling to repair the service"
  [en.already_latest]="Already on the latest stable release"
  [en.role_conflict]="Another role is already installed; cannot switch directly between center and gate. Uninstall first or install standalone"
  [en.gate_paired_conflict]="This Gate is already paired; uninstall first before installing standalone"
  [en.exited]="Exited"
  [en.unknown]="unknown"
  [en.invalid_choice]="Invalid choice, please try again"
  [en.reinstall_cancelled]="Reinstall cancelled"
  [en.uninstall_confirm]="About to uninstall Weir. Items for this machine role:"
  [en.are_you_sure]="Continue? [y/N] "
  [en.cancelled]="Uninstall cancelled"
  [en.uninstall_mode_keep]="Uninstall program only, keep data (can reinstall to restore)"
  [en.uninstall_mode_purge]="Delete everything (including configuration, data and downloaded kernel cache)"
  [en.uninstall_mode_cancel]="Cancel uninstall"
  [en.uninstall_choice_prompt]="Enter choice (1/2/0): "
  [en.uninstall_plan_role]="Installed role"
  [en.uninstall_plan_program]="Program (always removed)"
  [en.uninstall_plan_services]="Services (always stopped and removed)"
  [en.uninstall_plan_config]="Configuration (removed when choosing 2)"
  [en.uninstall_plan_data]="Database/data directories (removed when choosing 2)"
  [en.uninstall_plan_kernels]="Downloaded kernel cache (removed when choosing 2)"
  [en.uninstall_plan_logs]="Logs (kept)"
  [en.uninstall_plan_pg_note]="external PostgreSQL weir schema and Redis weir:* keys are not touched"
  [en.uninstall_plan_logs_note]="systemd journal logs are not cleared by the uninstaller"
  [en.uninstall_selected_keep]="Selected: uninstall program only, keep data and downloaded kernel cache"
  [en.uninstall_selected_purge]="Selected: delete everything (including configuration, data and downloaded kernel cache)"
  [en.uninstall_plan_failed]="Failed to read uninstall plan (install.sh uninstall-plan failed or returned invalid output)"
  [en.purged]="Removed program, services, configuration, data and downloaded kernel cache (systemd journal logs and external PostgreSQL/Redis untouched)"
  [en.need_uninstall_mode]="Non-interactive mode detected. Uninstall requires --purge or --keep-data explicitly (no silent default)."
  [en.uninstall_mode_conflict]="Conflicting options: --purge and --keep-data cannot be used together."
  [en.unknown_option]="Unknown option"
  [en.usage]="Usage"
  [en.cmd_install]="Install the latest stable release"
  [en.cmd_upgrade]="Upgrade to the latest stable release"
  [en.cmd_rollback]="Roll back to a version"
  [en.cmd_versions]="List GitHub releases"
  [en.cmd_uninstall]="Uninstall (non-interactive requires --purge or --keep-data)"
  [en.opt_version]="Specify version, e.g. v0.1.10"
  [en.opt_keep_data]="Uninstall program only; keep configuration, data and downloaded kernel cache"
  [en.opt_purge]="Delete everything (program, services, configuration, data and downloaded kernel cache)"
  [en.env_mirrors]="Mirror hostnames separated by commas; off to disable"
  [en.direct_slow]="Direct GitHub download is slow or failed; trying mirrors"
  [en.mirror_failed]="Mirror unavailable"
  [en.mirror_bad_sum]="Mirror archive checksum mismatch; discarded"
  [en.final_direct]="Continuing direct GitHub download; this may be slow"
  [en.checksum_failed]="Archive checksum verification failed" [en.arch_unsupported]="Unsupported CPU architecture (only amd64 and arm64)"
  [en.bad_mirrors]="WEIR_GITHUB_MIRRORS must be off or comma-separated hostnames"
)

msg() { printf '%s' "${MSG[$LANG_CHOICE.$1]}"; }
print_info() { echo -e "${BLUE}[$(msg info)]${NC} $1"; }
print_success() { echo -e "${GREEN}[$(msg success)]${NC} $1"; }
print_warning() { echo -e "${YELLOW}[$(msg warning)]${NC} $1"; }
print_error() { echo -e "${RED}[$(msg error)]${NC} $1" >&2; }

if [[ -n ${WEIR_DEV_TTY:-} && -r $TTY_DEVICE ]]; then
  exec 3<"$TTY_DEVICE"
fi

# 能真正打开终端才算可交互：SSH 不带终端执行时 /dev/tty 存在、权限也对，但打不开（No such device）。
is_interactive() {
  [[ ${WEIR_NONINTERACTIVE:-} == 1 ]] && return 1
  [[ -e $TTY_DEVICE && -r $TTY_DEVICE && -w $TTY_DEVICE ]] || return 1
  [[ -n ${WEIR_DEV_TTY:-} ]] && return 0
  { : <>"$TTY_DEVICE"; } 2>/dev/null
}

# 本机架构：amd64 或 arm64，其他直接退出。WEIR_ARCH 只用于测试。
host_arch() {
  case "${WEIR_ARCH:-$(uname -m)}" in
    x86_64|amd64) echo amd64 ;;
    aarch64|arm64) echo arm64 ;;
    *) print_error "$(msg arch_unsupported): $(uname -m)"; exit 1 ;;
  esac
}

read_tty() {
  READ_EOF=false
  local ok=true
  if [[ -n ${WEIR_DEV_TTY:-} ]]; then
    IFS= read -r REPLY <&3 || ok=false
  else
    IFS= read -r REPLY < /dev/tty || ok=false
  fi
  REPLY=${REPLY//$'\r'/}
  if [[ $ok != true && -z $REPLY ]]; then
    READ_EOF=true
  fi
}

prompt_tty() {
  if [[ -n ${WEIR_DEV_TTY:-} ]]; then
    printf '%s' "$1" >&2
  else
    printf '%s' "$1" >/dev/tty
  fi
  read_tty
}

select_language() {
  if ! is_interactive; then
    LANG_CHOICE=zh
    return
  fi
  echo ""
  echo -e "${CYAN}=============================================="
  echo "  $(msg select_lang)"
  echo -e "==============================================${NC}"
  echo "  1) $(msg lang_zh) (默认/default)"
  echo "  2) $(msg lang_en)"
  echo ""
  prompt_tty "$(msg enter_choice) [1]: "
  case "$REPLY" in
    2|en|EN|english|English) LANG_CHOICE=en ;;
    *) LANG_CHOICE=zh ;;
  esac
}

valid_version() {
  local raw=${1#v}
  [[ $raw =~ ^[0-9]\.(0|[1-9][0-9]?)\.(0|[1-9][0-9]{0,2})$ ]]
}

valid_port() { [[ $1 =~ ^[0-9]+$ ]] && (( 10#$1 >= 1 && 10#$1 <= 65535 )); }

check_root() {
  if [[ $(id -u) -ne 0 && -z ${WEIR_ALLOW_NON_ROOT:-} ]]; then
    print_error "root required"
    exit 1
  fi
}

ask_role() {
  [[ -n $ROLE ]] && return
  if ! is_interactive; then
    ROLE=center
    return
  fi
  echo ""
  echo -e "${CYAN}  $(msg role_title)${NC}"
  echo "  1) $(msg role_standalone) (默认/default)"
  echo "  2) $(msg role_control)"
  echo "  3) $(msg role_gate)"
  echo ""
  prompt_tty "$(msg enter_choice) [1]: "
  case "$REPLY" in
    2|center|Center) ROLE=center ;;
    3|gate|Gate) ROLE=gate ;;
    *) ROLE=standalone ;;
  esac
}

configure_control() {
  [[ $ROLE == gate ]] && return
  if is_interactive; then
    ask_listen
  fi
  print_info "$(msg summary): ${LISTEN_HOST}:${LISTEN_PORT}"
  # 公共地址按请求推导；非本机监听只能是明文 HTTP 直连
  if [[ $LISTEN_HOST != 127.0.0.1 && $LISTEN_HOST != localhost ]]; then
    print_warning "$(msg plain_http)"
  fi
}

ask_listen() {
  echo ""
  prompt_tty "$(msg host_prompt) [${LISTEN_HOST}]: "
  [[ -n $REPLY ]] && LISTEN_HOST=$REPLY
  while true; do
    prompt_tty "$(msg port_prompt) [${LISTEN_PORT}]: "
    if [[ -z $REPLY ]]; then
      break
    elif valid_port "$REPLY"; then
      LISTEN_PORT=$REPLY
      break
    else
      print_error "$(msg invalid_port)"
    fi
  done
}

# 下载失败返回非零，地址不合规直接退出。参数：目标 地址 [最低速度 B/s] [持续秒数] [重试次数]
try_fetch_url() {
  local dest=$1 url=$2 speed_limit=${3:-1024} speed_time=${4:-60} retries=${5:-3} hops=0 code header
  while (( hops < 4 )); do
    case "$url" in
      https://*) ;;
      *) print_error "下载地址被拒绝"; exit 1 ;;
    esac
    case "$url" in
      *'@'*|*' '*|*'#'*|*$'\n'*|*$'\r'*) print_error "下载地址被拒绝"; exit 1 ;;
    esac
    local host=${url#https://}
    host=${host%%/*}
    local signed=false
    case "$host" in
      api.github.com|github.com) ;;
      # GitHub 附件跳转到带签名查询串的存储地址
      release-assets.githubusercontent.com|objects.githubusercontent.com|github-releases.githubusercontent.com) signed=true ;;
      *) print_error "下载地址被拒绝"; exit 1 ;;
    esac
    # 查询串仅允许签名附件地址与固定的发布列表分页
    if [[ $url == *\?* && $signed != true && $url != "https://api.github.com/repos/${GITHUB_REPO}/releases?per_page=20" ]]; then
      print_error "下载地址被拒绝"
      exit 1
    fi
    print_info "$(msg downloading) ${url%%\?*}"
    header=$WORKDIR/headers
    local curl_config=()
    # 令牌只发送给 GitHub 自身，不转发到签名存储主机
    if [[ -n ${WEIR_GITHUB_TOKEN:-} && $signed != true ]]; then
      printf 'header = "Authorization: Bearer %s"\n' "$WEIR_GITHUB_TOKEN" > "$WORKDIR/curl-config"
      chmod 600 "$WORKDIR/curl-config"
      curl_config=(--config "$WORKDIR/curl-config")
    fi
    # 有终端时显示附件下载进度；速度持续低于下限视为卡住，中止并按次数重试
    local progress=(--silent)
    if [[ $signed == true ]] && is_interactive; then
      progress=(--progress-bar)
    fi
    code=$("$CURL_BIN" "${progress[@]}" --show-error --connect-timeout 20 --speed-limit "$speed_limit" --speed-time "$speed_time" --retry "$retries" --retry-delay 3 --proto '=https' "${curl_config[@]}" -D "$header" -o "$dest" -w '%{http_code}' "$url") || return 1
    code=${code//$'\n'/}
    case "$code" in
      200) return 0 ;;
      301|302|303|307|308)
        url=$(grep -i '^location:' "$header" | tail -n 1 | awk '{print $2}' | tr -d '\r')
        [[ -n $url ]] || return 1
        ;;
      *) return 1 ;;
    esac
    hops=$((hops + 1))
  done
  print_error "下载重定向过多"
  exit 1
}

fetch_url() {
  try_fetch_url "$@" || { print_error "下载失败，请检查服务器到 GitHub 的网络"; exit 1; }
}

resolve_version() {
  if [[ -n $TARGET_VERSION ]]; then
    valid_version "$TARGET_VERSION" || { print_error "版本号无效"; exit 1; }
    TARGET_VERSION=${TARGET_VERSION#v}
    return
  fi
  fetch_url "$WORKDIR/release.json" "https://api.github.com/repos/${GITHUB_REPO}/releases/latest"
  local tag
  tag=$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$WORKDIR/release.json" | head -n 1)
  TARGET_VERSION=${tag#v}
  valid_version "$TARGET_VERSION" || { print_error "发布版本无效"; exit 1; }
}

# 加速镜像列表：WEIR_GITHUB_MIRRORS=off 关闭，或写逗号分隔的主机名替换默认列表
load_mirrors() {
  local raw=${WEIR_GITHUB_MIRRORS:-gh-proxy.com,ghfast.top,ghproxy.net,gh.llkk.cc} item
  local pattern='^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$'
  local -a items
  MIRRORS=()
  [[ $raw == off ]] && return 0
  IFS=, read -ra items <<< "$raw"
  for item in "${items[@]}"; do
    [[ $item =~ $pattern ]] || { print_error "$(msg bad_mirrors)"; exit 1; }
    MIRRORS+=("$item")
  done
}

# 经镜像下载压缩包：不跟随跳转、不发送令牌；完整性由直连 GitHub 获取的 checksums.txt 保证
fetch_mirror() {
  local dest=$1 mirror=$2 url=$3 code
  local progress=(--silent)
  if is_interactive; then
    progress=(--progress-bar)
  fi
  print_info "$(msg downloading) https://${mirror}/${url}"
  code=$("$CURL_BIN" "${progress[@]}" --show-error --connect-timeout 10 --speed-limit 102400 --speed-time 15 --proto '=https' -o "$dest" -w '%{http_code}' "https://${mirror}/${url}") || return 1
  [[ ${code//$'\n'/} == 200 ]]
}

verify_archive() {
  [[ -s $1 && $(sha256sum "$1" | awk '{print $1}') == "$2" ]]
}

ensure_workdir() {
  [[ -n ${WORKDIR:-} && -d ${WORKDIR:-} ]] || WORKDIR=$(mktemp -d "${TMPDIR:-/tmp}/weir-install-XXXXXX")
}

download_package() {
  ensure_workdir
  load_mirrors
  resolve_version
  local name=weir-${TARGET_VERSION}-linux-$(host_arch).tar.gz
  local base=https://github.com/${GITHUB_REPO}/releases/download/v${TARGET_VERSION}
  # 校验和始终直连 GitHub 获取，镜像只提供压缩包
  fetch_url "$WORKDIR/checksums.txt" "$base/checksums.txt"
  local expected mirror got=false archive=$WORKDIR/$name
  expected=$(awk -v archive="$name" '$2==archive {print $1}' "$WORKDIR/checksums.txt")
  [[ $expected =~ ^[0-9a-f]{64}$ ]] || { print_error "$(msg checksum_failed)"; exit 1; }
  # 先直连：低于 100 KiB/s 持续 15 秒视为网络不佳，依次换镜像，都不行再慢速直连
  if try_fetch_url "$archive" "$base/$name" 102400 15 0 && verify_archive "$archive" "$expected"; then
    got=true
  elif (( ${#MIRRORS[@]} > 0 )); then
    print_warning "$(msg direct_slow)"
    for mirror in "${MIRRORS[@]}"; do
      if ! fetch_mirror "$archive" "$mirror" "$base/$name"; then
        print_warning "$(msg mirror_failed): $mirror"
      elif verify_archive "$archive" "$expected"; then
        got=true
        break
      else
        print_warning "$(msg mirror_bad_sum): $mirror"
      fi
    done
  fi
  if [[ $got != true ]]; then
    print_warning "$(msg final_direct)"
    fetch_url "$archive" "$base/$name"
    verify_archive "$archive" "$expected" || { print_error "$(msg checksum_failed)"; exit 1; }
  fi
  print_info "$(msg verifying)"
  tar -xzf "$archive" -C "$WORKDIR"
  ( cd "$WORKDIR" && sha256sum -c SHA256SUMS >/dev/null )
}

install_package() {
  download_package
  print_info "$(msg installing) v${TARGET_VERSION}"
  if [[ -n ${WEIR_INSTALL_RECORD:-} ]]; then
    printf '%s %s:%s\n' "$ROLE" "$LISTEN_HOST" "$LISTEN_PORT" >> "$WEIR_INSTALL_RECORD"
    return
  fi
  local package=$WORKDIR
  if [[ $ROLE == gate ]]; then
    sh "$package/install.sh" gate
  else
    sh "$package/install.sh" "$ROLE" "${LISTEN_HOST}:${LISTEN_PORT}"
  fi
  rm -rf "$WORKDIR"
  WORKDIR=""
  echo ""
  echo "=============================================="
  print_success "$(msg done)"
  echo "=============================================="
  if [[ $ROLE != gate ]]; then
    [[ $ROLE == standalone ]] && echo "  $(msg standalone_pair)"
    echo "  $(msg visit): http://${LISTEN_HOST}:${LISTEN_PORT}"
    if [[ $LISTEN_HOST == 127.0.0.1 || $LISTEN_HOST == localhost ]]; then
      echo "  $(msg proxy_hint)"
    fi
    echo "  $(msg menu)"
    echo "  $(msg web_setup)"
    echo "  $(msg rotate_setup)"
    echo "  $(msg cli_setup)"
    echo "  $(msg one_setup)"
    echo ""
    echo "  weir"
    echo "  weir center --setup"
    echo "  systemctl status weir-center"
    echo "  journalctl -u weir-center -f"
  else
    echo "  weir gate version"
    echo "  systemctl status weir-gate"
    echo "  journalctl -u weir-gate -f"
  fi
  echo ""
}

# installed_role 读取本机已安装的角色（standalone / center / gate），未安装时为空。
installed_role() {
  [[ -f $ROLE_FILE ]] && tr -d '[:space:]' < "$ROLE_FILE"
}

installed_version() {
  [[ -f $VERSION_FILE ]] && tr -d '[:space:]' < "$VERSION_FILE"
}

load_installed_listen() {
  [[ $EXPLICIT_LISTEN != true && $ROLE != gate ]] || return 0
  [[ -f $CENTER_CONFIG ]] || return 0
  local raw addr host port
  raw=$(grep -o '"listen"[[:space:]]*:[[:space:]]*"[^"]*"' "$CENTER_CONFIG" 2>/dev/null | head -n 1 || true)
  [[ -n $raw ]] || return 0
  addr=$(printf '%s\n' "$raw" | sed -n 's/^"listen"[[:space:]]*:[[:space:]]*"\([^"]*\)"$/\1/p')
  [[ $addr == *:* ]] || return 0
  host=${addr%:*}
  port=${addr##*:}
  if [[ -n $host && $host != *[[:space:]]* ]] && valid_port "$port"; then
    LISTEN_HOST=$host
    LISTEN_PORT=$port
  fi
}

role_installed() {
  local current
  current=$(installed_role || true)
  [[ -n $current && ( $current == "$1" || $current == standalone ) ]]
}

ensure_role() {
  [[ -n $ROLE ]] && return
  ROLE=$(installed_role || true)
  [[ -n $ROLE ]] || ask_role
}

fresh_install() {
  check_root
  ask_role
  configure_control
  install_package
}

change_version() {
  check_root
  ensure_role
  role_installed "$ROLE" || { print_error "$(msg not_installed)"; exit 1; }
  local current_role
  current_role=$(installed_role || true)
  [[ $current_role == standalone ]] && ROLE=standalone
  load_installed_listen
  ensure_workdir
  local requested_ver=$TARGET_VERSION
  resolve_version
  local existing_ver
  existing_ver=$(installed_version || true)
  if [[ -n $existing_ver && $existing_ver == "$TARGET_VERSION" ]]; then
    [[ -z $requested_ver ]] && print_info "$(msg already_latest)"
    print_info "$(msg current): v${existing_ver} ($(msg same))"
    if is_interactive; then
      prompt_tty "$(msg reinstall_confirm)"
      if [[ $REPLY =~ ^[Yy]$ ]]; then
        print_info "$(msg reinstalling)"
        install_package
      else
        print_info "$(msg reinstall_cancelled)"
        return 0
      fi
    else
      print_info "$(msg reinstalling)"
      install_package
    fi
    return 0
  fi
  if [[ -n $existing_ver ]]; then
    print_info "$(msg upgrading): v${existing_ver} -> v${TARGET_VERSION}"
  else
    print_info "$(msg upgrading): v${TARGET_VERSION}"
  fi
  install_package
}

handle_existing_install() {
  local existing_role=$1
  check_root
  case "$existing_role" in
    center|gate|standalone) ;;
    *) print_error "无法识别已安装角色: $existing_role"; exit 1 ;;
  esac
  local existing_ver
  existing_ver=$(installed_version || true)

  if [[ $EXPLICIT_ROLE == true ]]; then
    if [[ $existing_role == standalone ]]; then
      ROLE=standalone
    elif [[ $ROLE == standalone && $existing_role != standalone ]]; then
      if [[ $existing_role == gate && ( -e $GATE_CONFIG || -L $GATE_CONFIG ) ]]; then
        print_error "$(msg gate_paired_conflict)"
        exit 1
      fi
      load_installed_listen
      print_info "$(msg installed_detected): ${existing_role} -> ${ROLE} ($(msg current): ${existing_ver:+v$existing_ver}${existing_ver:-$(msg unknown)})"
      install_package
      return 0
    elif [[ $ROLE != "$existing_role" && $ROLE != standalone ]]; then
      print_error "$(msg role_conflict) (${existing_role} -> ${ROLE})"
      exit 1
    fi
  else
    ROLE=$existing_role
  fi

  if [[ -n $TARGET_VERSION ]]; then
    change_version
    return 0
  fi

  print_info "$(msg installed_detected): ${ROLE} ($(msg current): ${existing_ver:+v$existing_ver}${existing_ver:-$(msg unknown)})"
  if ! is_interactive; then
    change_version
    return 0
  fi

  echo ""
  echo "  1) $(msg menu_upgrade) (默认/default)"
  echo "  2) $(msg menu_uninstall)"
  echo "  0) $(msg menu_exit)"
  echo ""
  while true; do
    prompt_tty "$(msg enter_choice) [1]: "
    if [[ $READ_EOF == true ]]; then
      print_error "$(msg invalid_choice)"
      exit 1
    fi
    case "$REPLY" in
      ""|1)
        change_version
        return 0
        ;;
      2)
        run_uninstall
        return 0
        ;;
      0)
        print_info "$(msg exited)"
        return 0
        ;;
      *)
        print_error "$(msg invalid_choice)"
        ;;
    esac
  done
}

role_label() {
  case "$1" in
    center) msg role_control ;;
    gate) msg role_gate ;;
    standalone) msg role_standalone ;;
    *) echo "$1" ;;
  esac
}

format_plan_list() {
  local out="" item
  for item in $1; do
    out="${out:+$out, }$item"
  done
  printf '%s' "$out"
}

format_log_list() {
  local out="" item
  for item in $1; do
    out="${out:+$out / }$item"
  done
  printf 'journalctl -u %s' "$out"
}

render_uninstall_plan() {
  local installer=$1 raw line key val
  local plan_role="" plan_program="" plan_services="" plan_config="" plan_data="" plan_kernels="" plan_logs=""
  if ! raw=$(sh "$installer" uninstall-plan); then
    print_error "$(msg uninstall_plan_failed)"
    exit 1
  fi
  while IFS= read -r line || [[ -n $line ]]; do
    line=${line%$'\r'}
    [[ $line == *=* ]] || continue
    key=${line%%=*}
    val=${line#*=}
    case "$key" in
      role) plan_role=$val ;;
      program) plan_program=$val ;;
      services) plan_services=$val ;;
      config) plan_config=$val ;;
      data) plan_data=$val ;;
      kernels) plan_kernels=$val ;;
      logs) plan_logs=$val ;;
    esac
  done <<< "$raw"
  case "$plan_role" in
    center|gate|standalone) ;;
    *) print_error "$(msg uninstall_plan_failed)"; exit 1 ;;
  esac
  if [[ -z $plan_program || -z $plan_services || -z $plan_config || -z $plan_data || -z $plan_kernels || -z $plan_logs ]]; then
    print_error "$(msg uninstall_plan_failed)"
    exit 1
  fi
  echo "  $(msg uninstall_plan_role): $(role_label "$plan_role")"
  echo "  - $(msg uninstall_plan_program): $(format_plan_list "$plan_program")"
  echo "  - $(msg uninstall_plan_services): $(format_plan_list "$plan_services")"
  echo "  - $(msg uninstall_plan_config): $(format_plan_list "$plan_config")"
  if [[ $plan_role == center || $plan_role == standalone ]]; then
    echo "  - $(msg uninstall_plan_data): $(format_plan_list "$plan_data") ($(msg uninstall_plan_pg_note))"
  else
    echo "  - $(msg uninstall_plan_data): $(format_plan_list "$plan_data")"
  fi
  echo "  - $(msg uninstall_plan_kernels): $(format_plan_list "$plan_kernels")"
  echo "  - $(msg uninstall_plan_logs): $(format_log_list "$plan_logs") ($(msg uninstall_plan_logs_note))"
}

run_uninstall() {
  check_root
  local installer=${WEIR_LOCAL_INSTALLER:-/usr/local/lib/weir/install.sh}
  local role
  role=$(installed_role || true)
  [[ -f $installer && -n $role ]] || { print_error "$(msg not_installed)"; exit 1; }
  print_warning "$(msg uninstall_confirm)"
  if ! is_interactive; then
    if [[ -z $UNINSTALL_MODE ]]; then
      print_error "$(msg need_uninstall_mode)"
      show_help >&2
      exit 1
    fi
  else
    render_uninstall_plan "$installer"
    echo ""
    if [[ -z $UNINSTALL_MODE ]]; then
      echo "  1) $(msg uninstall_mode_keep)"
      echo "  2) $(msg uninstall_mode_purge)"
      echo "  0) $(msg uninstall_mode_cancel)"
      echo ""
      while true; do
        prompt_tty "$(msg uninstall_choice_prompt)"
        if [[ $READ_EOF == true ]]; then
          print_error "$(msg invalid_choice)"
          exit 1
        fi
        case "$REPLY" in
          1) UNINSTALL_MODE=keep-data; break ;;
          2) UNINSTALL_MODE=purge; break ;;
          0) print_info "$(msg cancelled)"; exit 0 ;;
          *) print_error "$(msg invalid_choice)" ;;
        esac
      done
    else
      if [[ $UNINSTALL_MODE == purge ]]; then
        print_warning "$(msg uninstall_selected_purge)"
      else
        print_info "$(msg uninstall_selected_keep)"
      fi
      prompt_tty "$(msg are_you_sure)"
      [[ $REPLY =~ ^[Yy]$ ]] || { print_info "$(msg cancelled)"; exit 0; }
    fi
  fi
  if [[ $UNINSTALL_MODE == purge ]]; then
    sh "$installer" uninstall --purge
    print_success "$(msg purged)"
  else
    sh "$installer" uninstall --keep-data
  fi
}

list_versions() {
  WORKDIR=$(mktemp -d "${TMPDIR:-/tmp}/weir-install-XXXXXX")
  fetch_url "$WORKDIR/releases.json" "https://api.github.com/repos/${GITHUB_REPO}/releases?per_page=20"
  grep -o '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' "$WORKDIR/releases.json" | sed -n 's/.*"\([^"]*\)"$/\1/p'
  rm -rf "$WORKDIR"
}

show_help() {
  echo "$(msg usage): $0 [command] [role] [options]"
  echo ""
  echo "Commands:"
  echo "  install              $(msg cmd_install)"
  echo "  upgrade              $(msg cmd_upgrade)"
  echo "  rollback <version>   $(msg cmd_rollback)"
  echo "  list-versions        $(msg cmd_versions)"
  echo "  uninstall            $(msg cmd_uninstall)"
  echo ""
  echo "Roles: standalone | center | gate"
  echo ""
  echo "Options:"
  echo "  -v, --version <ver>  $(msg opt_version)"
  echo "  --keep-data          $(msg opt_keep_data)"
  echo "  --purge              $(msg opt_purge)"
  echo ""
  echo "Environment:"
  echo "  WEIR_GITHUB_MIRRORS  $(msg env_mirrors)"
  echo ""
  echo "Examples:"
  echo "  curl -sSL https://raw.githubusercontent.com/shusfun/weir/main/deploy/install-online.sh | bash"
  echo "  $0 install standalone"
  echo "  $0 upgrade"
  echo "  $0 rollback v0.1.10"
  echo "  $0 uninstall --keep-data"
  echo "  $0 uninstall --purge"
}

main() {
  local positional=()
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --purge)
        [[ $UNINSTALL_MODE == keep-data ]] && UNINSTALL_MODE_CONFLICT=true
        UNINSTALL_MODE=purge; shift ;;
      --keep-data)
        [[ $UNINSTALL_MODE == purge ]] && UNINSTALL_MODE_CONFLICT=true
        UNINSTALL_MODE=keep-data; shift ;;
      -v|--version)
        TARGET_VERSION=${2:-}
        [[ -n $TARGET_VERSION ]] || { print_error "版本号无效"; exit 1; }
        shift 2 ;;
      --version=*) TARGET_VERSION=${1#*=}; shift ;;
      --help|-h) positional+=("$1"); shift ;;
      -*)
        print_error "$(msg unknown_option): $1"
        show_help >&2
        exit 1 ;;
      *) positional+=("$1"); shift ;;
    esac
  done
  set -- "${positional[@]}"
  select_language
  if [[ $UNINSTALL_MODE_CONFLICT == true ]]; then
    print_error "$(msg uninstall_mode_conflict)"
    show_help >&2
    exit 1
  fi
  echo ""
  echo "=============================================="
  echo "       $(msg title)"
  echo "=============================================="
  echo ""
  local action=${1:-}
  local arg
  for arg in "$@"; do
    case "$arg" in
      center|gate|standalone) ROLE=$arg; EXPLICIT_ROLE=true ;;
      install|upgrade|update|rollback|list-versions|versions|uninstall|remove|--help|-h|help) action=$arg ;;
      *:*) LISTEN_HOST=${arg%%:*}; LISTEN_PORT=${arg##*:}; EXPLICIT_LISTEN=true ;;
      v[0-9]*|[0-9]*) TARGET_VERSION=$arg ;;
    esac
  done
  [[ $action == center || $action == gate || $action == standalone ]] && action=install
  case "$action" in
    upgrade|update)
      change_version
      ;;
    install|"")
      local existing_role
      existing_role=$(installed_role || true)
      if [[ -n $existing_role ]]; then
        handle_existing_install "$existing_role"
      else
        fresh_install
      fi
      ;;
    rollback)
      TARGET_VERSION=${TARGET_VERSION:-${2:-}}
      [[ -n $TARGET_VERSION ]] || { print_error "版本号无效"; show_help; exit 1; }
      print_info "$(msg rollback)"
      change_version
      ;;
    list-versions|versions)
      list_versions
      ;;
    uninstall|remove)
      run_uninstall
      ;;
    --help|-h|help)
      show_help
      ;;
    *)
      print_error "无法识别的参数"
      show_help
      exit 1
      ;;
  esac
}

main "$@"
