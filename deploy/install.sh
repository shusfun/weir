#!/bin/sh
# 安装本机已上传并解压的发布包（目标机器不编译源码）。
#   sh install.sh standalone|center [监听地址]   单机 / 管理端（默认 127.0.0.1:19810）
#   sh install.sh gate                           只装 Gate 执行端
#   sh install.sh uninstall-plan                 只读输出本机角色的卸载范围（机读 key=value，值为空格分隔列表）：
#                                                role / program / services / config / data / kernels / logs
#   sh install.sh uninstall --purge|--keep-data  卸载：--purge 全部删除（含配置、数据与内核缓存），--keep-data 仅删程序并保留数据与内核缓存
# 新版直接覆盖旧版：发现旧版服务单元与程序目录时停止并删除；旧数据目录只列出，不自动删除。
set -eu
umask 077

read_memtotal_kib() {
 meminfo_file=${1:-/proc/meminfo}
 [ -r "$meminfo_file" ] || { echo "cannot read memory info: $meminfo_file" >&2; return 1; }
 kib=$(awk '/^MemTotal:[[:space:]]+[0-9]+[[:space:]]+kB/ {print $2; exit}' "$meminfo_file")
 case "$kib" in ''|0|*[!0-9]*) echo "invalid MemTotal in $meminfo_file" >&2; return 1;; esac
 printf '%s\n' "$kib"
}

# 按宿主机 MemTotal 分档：
#   < 1.5 GiB (1572864 KiB)：center 256MiB，其他 Go 进程 128MiB
#   1.5–3 GiB (3145728 KiB)：center 320MiB，其他 Go 进程 160MiB
#   >= 3 GiB：center 384MiB，其他 Go 进程 192MiB
configure_memory_limits() {
 memtotal_kib=$(read_memtotal_kib "${WEIR_MEMINFO:-/proc/meminfo}") || return 1
 if [ "$memtotal_kib" -lt 1572864 ]; then
  center_gomemlimit=256MiB
  other_gomemlimit=128MiB
 elif [ "$memtotal_kib" -lt 3145728 ]; then
  center_gomemlimit=320MiB
  other_gomemlimit=160MiB
 else
  center_gomemlimit=384MiB
  other_gomemlimit=192MiB
 fi
 dsh_node_heap_mb=${WEIR_DSH_NODE_HEAP_MB:-256}
 case "$dsh_node_heap_mb" in ''|0|*[!0-9]*) echo "invalid WEIR_DSH_NODE_HEAP_MB: $dsh_node_heap_mb" >&2; return 1;; esac
}

resolve_optional_flag() {
 raw=$1
 default_val=$2
 name=$3
 case "$raw" in
  1|true|TRUE|yes|YES) printf 'true\n' ;;
  0|false|FALSE|no|NO) printf 'false\n' ;;
  auto|AUTO) printf '%s\n' "$default_val" ;;
  *) echo "invalid $name: $raw (expected 0, 1, or auto)" >&2; return 1 ;;
 esac
}

center_active_units() {
 out='weir-center.service'
 if [ "${enable_dsh:-false}" = true ]; then out="$out weir-dsh.service"; fi
 if [ "${enable_laya:-false}" = true ]; then out="$out weir-laya-helper.service"; fi
 printf '%s weir-update.path\n' "$out"
}

write_center_unit() {
 laya_dep=''
 if [ "${enable_laya:-false}" = true ]; then laya_dep=' weir-laya-helper.service'; fi
 cat > "$units_dir/weir-center.service" <<UNIT
[Unit]
Description=Weir center
After=network-online.target$laya_dep$local_after
Wants=network-online.target$laya_dep$local_after
# 开机时存储容器可能比中心晚起来：不限次数，每 5 秒重试一次，不会因为「启动太频繁」停在 failed
StartLimitIntervalSec=0
[Service]
Type=simple
User=weir-center
Group=weir-center
SupplementaryGroups=$local_groups
Environment=GOMEMLIMIT=$center_gomemlimit
Environment=WEIR_DSH_DIR=/var/lib/weir/dsh
Environment=WEIR_DSH_AGENT=systemd
$local_env
ExecStart=/opt/weir/current/weir center --config /etc/weir/center/config.json --serve
Restart=always
RestartSec=5
UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
Delegate=cpu
ReadWritePaths=/etc/weir/center /var/lib/weir/center /var/lib/weir/dsh/runtime /var/lib/weir/dsh/control /var/lib/weir/update$local_paths
[Install]
WantedBy=multi-user.target
UNIT
}

write_laya_helper_unit() {
 # 专用 Laya 辅助程序不暴露 Gate 接口；中心只能请求 root 批准档案中的固定操作。
 cat > "$units_dir/weir-laya-helper.service" <<UNIT
[Unit]
Description=Weir bounded Laya helper
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0
[Service]
Type=simple
User=root
Group=weir-center
Environment=GOMEMLIMIT=$other_gomemlimit
ExecStart=/opt/weir/current/weir laya helper
Restart=always
RestartSec=5
RuntimeDirectory=weir-laya
RuntimeDirectoryMode=0750
UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
RestrictAddressFamilies=AF_UNIX
ReadWritePaths=/run/weir-laya
[Install]
WantedBy=multi-user.target
UNIT
}

write_dsh_unit() {
 # dsh 管理进程：只能写自己的状态与家目录，中心与 Gate 的配置、数据目录对它不可见。
 cat > "$units_dir/weir-dsh.service" <<UNIT
[Unit]
Description=Weir dsh (DeepSeek Harness) agent
After=network-online.target weir-center.service
Wants=network-online.target
StartLimitIntervalSec=0
[Service]
Type=simple
User=weir-dsh
Group=weir-dsh
Environment=NODE_OPTIONS=--max-old-space-size=$dsh_node_heap_mb
ExecStart=/opt/weir/current/weir dsh agent --dir /var/lib/weir/dsh
Restart=always
RestartSec=5
UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/weir/dsh/status /var/lib/weir/dsh/state
InaccessiblePaths=-/etc/weir -/var/lib/weir/center -/var/lib/weir/gate
[Install]
WantedBy=multi-user.target
UNIT
}

write_helper_unit() {
 cat > "$units_dir/weir-helper.service" <<UNIT
[Unit]
Description=Weir bounded core helper
After=network-online.target ufw.service firewalld.service netfilter-persistent.service
StartLimitIntervalSec=0
[Service]
Group=weir-gate
Environment=GOMEMLIMIT=$other_gomemlimit
RuntimeDirectory=weir
RuntimeDirectoryMode=0750
ExecStart=/opt/weir/current/weir gate helper
Restart=always
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/run/weir /etc/weir/gate /var/lib/weir/gate /opt/weir/cores /opt/weir
ReadWritePaths=-/etc/sysctl.d
ReadWritePaths=-/run/lock/weir-install.lock
ExecStartPre=+/usr/bin/touch /run/lock/weir-install.lock
ReadWritePaths=-/run/ufw.lock
ExecStartPre=+/usr/bin/touch /run/ufw.lock
ReadWritePaths=-/run/xtables.lock -/etc/ufw -/var/lib/ufw
ExecStartPre=+/usr/bin/touch /run/xtables.lock
ReadWritePaths=-/www/server/nginx/html/.well-known/acme-challenge
ReadWritePaths=-/etc/resolv.conf -/etc/systemd/resolved.conf.d -/run/systemd/resolve
[Install]
WantedBy=multi-user.target
UNIT
}

write_gate_unit() {
 cat > "$units_dir/weir-gate.service" <<UNIT
[Unit]
Description=Weir Gate agent
After=network-online.target weir-helper.service
Requires=weir-helper.service
ConditionPathExists=/etc/weir/gate/agent.json
StartLimitIntervalSec=0
[Service]
User=weir-gate
Group=weir-gate
Environment=GOMEMLIMIT=$other_gomemlimit
ExecStart=/opt/weir/current/weir gate run --config /etc/weir/gate/agent.json
Restart=always
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
Delegate=cpu
ReadWritePaths=/var/lib/weir/gate /run/weir
[Install]
WantedBy=multi-user.target
UNIT
}

if [ "${WEIR_INSTALL_LIB_ONLY:-0}" = 1 ]; then
 return 0
fi

usage() { echo 'usage: sh install.sh standalone|center [listen] | gate | uninstall-plan | uninstall <--purge|--keep-data>' >&2; exit 2; }
action=${1:-}
case "$action" in standalone|center|gate|uninstall|uninstall-plan) ;; *) usage;; esac
if [ "$action" != uninstall-plan ]; then
 [ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
fi

base=/opt/weir
etc=/etc/weir
lib=/var/lib/weir
units_dir=/etc/systemd/system
update_id=${WEIR_UPDATE_ID:-install-$$}
case "$update_id" in ''|*[!a-zA-Z0-9._-]*) update_id=install-$$;; esac
# weir-update.service 不在这里：自更新时 install.sh 由它运行，停掉它会连带结束安装本身。
all_units="weir-center.service weir-dsh.service weir-laya-helper.service weir-gate.service weir-helper.service weir-local-pair.service weir-update.path"

read_installed_role() {
 [ -f "$etc/role" ] || return 1
 tr -d '[:space:]' < "$etc/role"
}

# 单一来源：uninstall-plan 输出与 uninstall 实际停删均遍历这一组变量。
set_uninstall_plan() {
 plan_role=$1
 plan_program="/usr/local/bin/weir /usr/local/lib/weir $base/releases $base/current $base/previous"
 plan_services=""
 plan_config="$etc/role"
 plan_data="$lib/update ${lib}-update-work"
 plan_kernels=""
 plan_logs=""
 case "$plan_role" in
  center)
   plan_program="$plan_program $base/center-laya"
   plan_services="weir-center.service weir-dsh.service weir-laya-helper.service weir-update.path weir-update.service weir-install-recover.service"
   plan_config="$plan_config $etc/center"
   plan_data="$plan_data $lib/center $lib/dsh"
   plan_kernels="$lib/center/kernels"
   plan_logs="weir-center weir-dsh weir-laya-helper weir-update"
   ;;
  gate)
   plan_services="weir-gate.service weir-helper.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service"
   plan_config="$plan_config $etc/gate"
   plan_data="$plan_data $lib/gate"
   plan_kernels="$base/cores $lib/gate/kernels"
   plan_logs="weir-gate weir-helper"
   ;;
  standalone)
   plan_program="$plan_program $base/center-laya"
   plan_services="weir-center.service weir-dsh.service weir-laya-helper.service weir-update.path weir-update.service weir-helper.service weir-local-pair.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service"
   plan_config="$plan_config $etc/center $etc/gate"
   plan_data="$plan_data $lib/center $lib/gate $lib/dsh"
   plan_kernels="$lib/center/kernels $base/cores $lib/gate/kernels"
   plan_logs="weir-center weir-helper weir-dsh weir-laya-helper weir-update"
   ;;
  *)
   return 1
   ;;
 esac
}

configure_memory_limits
dsh_default=false
if [ -f "$rollback_dir/enabled" ] && grep -qx 'weir-dsh.service' "$rollback_dir/enabled"; then dsh_default=true; fi
laya_default=false
if { [ -f "$rollback_dir/enabled" ] && grep -qx 'weir-laya-helper.service' "$rollback_dir/enabled"; } || [ -f "$base/center-laya/runtime.json" ]; then laya_default=true; fi
enable_dsh=$(resolve_optional_flag "${WEIR_ENABLE_DSH:-auto}" "$dsh_default" "WEIR_ENABLE_DSH")
enable_laya=$(resolve_optional_flag "${WEIR_ENABLE_LAYA:-auto}" "$laya_default" "WEIR_ENABLE_LAYA")
stop_units() {
 for unit in $all_units; do
  systemctl disable --now "$unit" >/dev/null 2>&1 || true
 done
}

if [ "$action" = uninstall-plan ]; then
 [ "$#" -eq 1 ] || usage
 plan_role=$(read_installed_role || true)
 set_uninstall_plan "$plan_role" || { echo "No valid installed role found at $etc/role" >&2; exit 1; }
 printf 'role=%s\n' "$plan_role"
 printf 'program=%s\n' "$plan_program"
 printf 'services=%s\n' "$plan_services"
 printf 'config=%s\n' "$plan_config"
 printf 'data=%s\n' "$plan_data"
 printf 'kernels=%s\n' "$plan_kernels"
 printf 'logs=%s\n' "$plan_logs"
 exit 0
fi

if [ "$action" = uninstall ]; then
 mode=${2:-}
 [ "$#" -eq 2 ] || usage
 case "$mode" in --purge|--keep-data) ;; *) usage;; esac
 if [ -d "$(dirname -- "$lib")" ]; then
  exec 8>"${lib}-update-work.lock"
  flock -n 8 || { echo 'Another update or installation is running' >&2; exit 1; }
 fi
 if [ -d /run/lock ]; then
  exec 9>/run/lock/weir-install.lock
  flock -n 9 || { echo 'Another installation is running' >&2; exit 1; }
 fi
 plan_role=$(read_installed_role || true)
 if ! set_uninstall_plan "$plan_role"; then
  plan_program="/usr/local/bin/weir /usr/local/lib/weir $base/releases $base/current $base/previous $base/center-laya"
  plan_services="$all_units weir-update.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service"
  plan_config="$etc"
  plan_data="$lib ${lib}-update-work"
  plan_kernels="$base/cores $lib/center/kernels $lib/gate/kernels"
 fi
 for unit in $plan_services; do
  case "$unit" in
   *@*) ;;
   weir-update.service) systemctl stop "$unit" >/dev/null 2>&1 || true ;;
   *) systemctl disable --now "$unit" >/dev/null 2>&1 || true ;;
  esac
 done
 # 同步清理可能残留的其他角色旧单元。
 for unit in $all_units weir-update.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service; do
  case " $plan_services " in *" $unit "*) ;; *)
   case "$unit" in
    *@*) ;;
    weir-update.service) systemctl stop "$unit" >/dev/null 2>&1 || true ;;
    *) systemctl disable --now "$unit" >/dev/null 2>&1 || true ;;
   esac
   ;;
  esac
 done
 for unit in $plan_services; do rm -f "$units_dir/$unit"; done
 for unit in $all_units weir-update.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service; do
  rm -f "$units_dir/$unit"
 done
 systemctl daemon-reload
 for p in $plan_program; do rm -rf "$p"; done
 rm -rf "$base/.install-pending"
 for snap in "$base"/.rollback.*; do
  [ -e "$snap" ] || [ -L "$snap" ] || continue
  rm -rf "$snap"
 done
 if [ "$mode" = --purge ]; then
  for p in $plan_config $plan_data $plan_kernels; do rm -rf "$p"; done
  rm -rf "$base" "$etc" "$lib" "${lib}-update-work.lock"
  echo 'Removed program, services, configuration, data and downloaded kernel cache. Systemd journal logs (journalctl -u weir-*) and any PostgreSQL weir schema or Redis weir:* keys are not touched.'
 else
  # 保留数据模式须保留内核缓存与数据目录，只删除程序与临时回滚目录。
  rmdir "$base" 2>/dev/null || true
  kept=''
  for p in $plan_config $plan_data $plan_kernels; do
   [ -e "$p" ] || [ -L "$p" ] || continue
   case " $kept " in *" $p "*) continue ;; esac
   kept=${kept:+$kept }$p
  done
  for p in "$base/cores" "$lib/center/kernels" "$lib/gate/kernels"; do
   [ -d "$p" ] || continue
   case " $kept " in *" $p "*) continue ;; esac
   kept=${kept:+$kept }$p
  done
  echo "Removed program and services. Kept configuration, data and downloaded kernel cache: $kept. Systemd journal logs (journalctl -u weir-*) are not touched."
 fi
 exit 0
fi

role=$action
package=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$package"
sha256sum -c SHA256SUMS >/dev/null
version=$(cat VERSION)
case "$version" in ''|.|..|*[!a-zA-Z0-9._-]*) echo 'invalid version' >&2; exit 1;; esac
[ -d /run/lock ] || mkdir -p /run/lock
exec 9>/run/lock/weir-install.lock
flock -n 9 || { echo 'Another installation is running' >&2; exit 1; }
# A killed installer cannot run its EXIT trap. Recover its durable snapshot
# before reading the role or pointers for another installation.
if [ -f "$base/.install-pending/recover.sh" ]; then
 sh "$base/.install-pending/recover.sh" --locked
fi

# 角色只能扩展到单机，不能静默缩小：已装单机时再装 gate 视为升级同一单机。
if [ -f "$etc/role" ]; then
 installed=$(cat "$etc/role")
 if [ "$installed" = standalone ]; then role=standalone; fi
 if [ "$installed" = gate ] && [ "$role" = standalone ] && { [ -e "$etc/gate/agent.json" ] || [ -L "$etc/gate/agent.json" ]; }; then
  echo "This Gate is already paired ($etc/gate/agent.json); uninstall first before installing standalone" >&2; exit 1
 fi
 if [ "$installed" != "$role" ] && [ "$role" != standalone ]; then
  echo "This machine is installed as $installed; uninstall first or install standalone" >&2; exit 1
 fi
fi
has_center=false; has_gate=false
case "$role" in standalone) has_center=true; has_gate=true;; center) has_center=true;; gate) has_gate=true;; esac
# 中心拉取内核 / 订阅源、Gate 实测 REALITY 目标都要校验 HTTPS 证书：最小化系统可能没有 CA 证书库，尽量补装。
if [ ! -s /etc/ssl/certs/ca-certificates.crt ] && [ ! -s /etc/pki/tls/certs/ca-bundle.crt ] && [ ! -s /etc/ssl/cert.pem ]; then
 if command -v apt-get >/dev/null 2>&1; then apt-get install -y ca-certificates >/dev/null 2>&1 || true
 elif command -v dnf >/dev/null 2>&1; then dnf install -y ca-certificates >/dev/null 2>&1 || true
 elif command -v apk >/dev/null 2>&1; then apk add --no-cache ca-certificates >/dev/null 2>&1 || true
 fi
 [ -s /etc/ssl/certs/ca-certificates.crt ] || [ -s /etc/pki/tls/certs/ca-bundle.crt ] || [ -s /etc/ssl/cert.pem ] ||
  echo 'warning: no system CA bundle; install ca-certificates (kernel downloads, subscription sources and REALITY probing need it)' >&2
fi
listen=${2:-127.0.0.1:19810}
port=${listen##*:}
case "$port" in ''|*[!0-9]*) echo 'invalid listen address' >&2; exit 2;; esac

# —— 程序：releases/<版本>，current 指向当前，保留上一版本用于回退 ——
for dir in /opt "$base" "$base/releases"; do
 [ ! -L "$dir" ] || { echo "Refusing symlink directory: $dir" >&2; exit 1; }
done
previous=''
read_pointer() {
 link=$(readlink "$base/$1") || return 1
 name=$(basename "$link")
 case "$name" in ''|.|..|*[!a-zA-Z0-9._+-]*) return 1;; esac
 [ "$link" = "releases/$name" ] && [ -d "$base/releases/$name" ] && [ ! -L "$base/releases/$name" ] || return 1
 printf '%s\n' "$name"
}
if [ -e "$base/current" ] || [ -L "$base/current" ]; then
 previous=$(read_pointer current) || { echo 'Invalid current release pointer' >&2; exit 1; }
fi
original_current=$previous
original_previous=''
if [ -e "$base/previous" ] || [ -L "$base/previous" ]; then
 original_previous=$(read_pointer previous) || { echo 'Invalid previous release pointer' >&2; exit 1; }
fi
if [ "$previous" = "$version" ]; then
 previous=$original_previous
fi
install -d -m 0755 "$base" "$base/releases"
[ ! -L "$base/releases/$version" ] || { echo 'Refusing symlink release' >&2; exit 1; }
install -d -m 0755 "$base/releases/$version"
# 校验清单只列包内文件，下载到同一目录的外层压缩包不属于安装内容。
while read -r digest item; do
 case "$item" in ''|/*|..|../*|*/../*|*/..|*\\*|*' '*|*//*|./*) echo 'Invalid package manifest path' >&2; exit 1;; esac
 [ "${#digest}" = 64 ] || { echo 'Invalid package digest' >&2; exit 1; }
 case "$digest" in *[!0-9a-fA-F]*) echo 'Invalid package digest' >&2; exit 1;; esac
 [ -f "$package/$item" ] && [ ! -L "$package/$item" ] && [ "$(readlink -f "$package/$item")" = "$package/$item" ] || { echo 'Invalid package file' >&2; exit 1; }
 parent=$(dirname "$base/releases/$version/$item")
 check=$parent
 while [ "$check" != "$base/releases/$version" ]; do
  [ ! -L "$check" ] || { echo 'Refusing symlink package directory' >&2; exit 1; }
  check=$(dirname "$check")
 done
 mkdir -p "$parent"
 target=$base/releases/$version/$item
 [ ! -L "$target.new" ] && [ ! -d "$target.new" ] || { echo 'Refusing unsafe package staging file' >&2; exit 1; }
 cp "$package/$item" "$target.new"
 mv -f "$target.new" "$target"
done < "$package/SHA256SUMS"
[ ! -L "$base/releases/$version/SHA256SUMS.new" ] && [ ! -d "$base/releases/$version/SHA256SUMS.new" ] || { echo 'Refusing unsafe checksum staging file' >&2; exit 1; }
cp "$package/SHA256SUMS" "$base/releases/$version/SHA256SUMS.new"
mv -f "$base/releases/$version/SHA256SUMS.new" "$base/releases/$version/SHA256SUMS"
chmod 0755 "$base/releases/$version/weir" "$base/releases/$version/install.sh"
# Keep the host service contract as well as the binary pointer. An older
# binary may not understand a newly installed unit's command or sandbox.
rollback_dir=$(mktemp -d "$base/.rollback.XXXXXX")
rollback_units="$all_units weir-update.service weir-gate-update@.service weir-laya-prepare.service weir-xray.service weir-sing-box.service"
mkdir "$rollback_dir/units"
for unit in $rollback_units; do
 if [ -e "$units_dir/$unit" ] || [ -L "$units_dir/$unit" ]; then cp -Pp "$units_dir/$unit" "$rollback_dir/units/$unit"; fi
 case "$unit" in *@.service) ;; *) if systemctl is-active --quiet "$unit" >/dev/null 2>&1; then printf '%s\n' "$unit" >> "$rollback_dir/active"; fi;; esac
 if systemctl is-enabled --quiet "$unit" >/dev/null 2>&1; then printf '%s\n' "$unit" >> "$rollback_dir/enabled"; fi
done
if [ -f "$etc/role" ]; then cp -p "$etc/role" "$rollback_dir/role"; fi
if [ -f /usr/local/lib/weir/install.sh ]; then cp -p /usr/local/lib/weir/install.sh "$rollback_dir/install.sh"; fi
printf '%s\n' "$original_current" > "$rollback_dir/current"
printf '%s\n' "$original_previous" > "$rollback_dir/previous"
cat > "$rollback_dir/recover.sh" <<'RECOVERY'
#!/bin/sh
set -eu
[ "$(id -u)" = 0 ] || exit 1
base=/opt/weir
etc=/etc/weir
units_dir=/etc/systemd/system
snapshot=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
case "$snapshot" in "$base"/.rollback.*) ;; *) echo 'Invalid installation recovery snapshot' >&2; exit 1;; esac
if [ "${1:-}" != --locked ]; then
 exec 9>/run/lock/weir-install.lock
 flock -n 9 || { echo 'Another installation is running' >&2; exit 1; }
fi
current=$(cat "$snapshot/current")
previous=$(cat "$snapshot/previous")
for name in "$current" "$previous"; do
 case "$name" in *[!a-zA-Z0-9._+-]*|.|..) echo 'Invalid recovery release' >&2; exit 1;; esac
 if [ -n "$name" ]; then [ -d "$base/releases/$name" ] && [ ! -L "$base/releases/$name" ] || exit 1; fi
done
units="weir-center.service weir-dsh.service weir-laya-helper.service weir-gate.service weir-helper.service weir-local-pair.service weir-update.path weir-update.service weir-gate-update@.service weir-laya-prepare.service weir-xray.service weir-sing-box.service"
for unit in $units; do
 case "$unit" in weir-update.service|weir-gate-update@.service) ;; *)
  if [ "${1:-}" = --boot ]; then systemctl disable "$unit" >/dev/null 2>&1 || true
  else systemctl disable --now "$unit" >/dev/null 2>&1 || true; fi;; esac
done
if [ -n "$current" ]; then ln -sfn "releases/$current" "$base/current"; else rm -f "$base/current"; fi
if [ -n "$previous" ]; then ln -sfn "releases/$previous" "$base/previous"; else rm -f "$base/previous"; fi
for unit in $units; do
 rm -f "$units_dir/$unit"
 if [ -e "$snapshot/units/$unit" ] || [ -L "$snapshot/units/$unit" ]; then cp -Pp "$snapshot/units/$unit" "$units_dir/$unit"; fi
done
if [ -f "$snapshot/role" ]; then cp -p "$snapshot/role" "$etc/role"; else rm -f "$etc/role"; fi
if [ -f "$snapshot/install.sh" ]; then cp -p "$snapshot/install.sh" /usr/local/lib/weir/install.sh; fi
systemctl daemon-reload
systemctl reset-failed weir-update.path weir-update.service >/dev/null 2>&1 || true
if [ -f "$snapshot/enabled" ]; then while read -r unit; do systemctl enable "$unit" >/dev/null 2>&1 || true; done < "$snapshot/enabled"; fi
failed=false
if [ -f "$snapshot/active" ]; then
 while read -r unit; do
  case "$unit" in weir-update.service|weir-gate-update@.service) continue;; esac
  if [ "${1:-}" = --boot ]; then systemctl --no-block restart "$unit" || failed=true
  else systemctl restart "$unit" || failed=true; fi
 done < "$snapshot/active"
fi
if [ "$failed" = true ]; then echo "Recovery failed; evidence kept at $snapshot" >&2; exit 1; fi
printf 'recovered\n' > "$snapshot/status"
rm -f "$base/.install-pending"
echo "Recovered interrupted installation; restored ${current:-no previous release}" >&2
RECOVERY
chmod 0700 "$rollback_dir/recover.sh"
cat > "$units_dir/weir-install-recover.service" <<'UNIT'
[Unit]
Description=Recover an interrupted Weir installation
After=local-fs.target
Before=weir-center.service weir-gate.service weir-helper.service weir-laya-helper.service weir-dsh.service
ConditionPathExists=/opt/weir/.install-pending/recover.sh

[Service]
Type=oneshot
ExecStart=/bin/sh /opt/weir/.install-pending/recover.sh --boot
TimeoutStartSec=120

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable weir-install-recover.service
# Publish only a complete snapshot; the root-owned link is the recovery marker.
ln -sfn "$(basename "$rollback_dir")" "$base/.install-pending"
sync
installation_complete=false
rollback() {
 trap - EXIT HUP INT TERM
 sh "$rollback_dir/recover.sh" --locked || echo "Rollback service recovery failed; host evidence kept at $rollback_dir" >&2
 echo "Startup failed; switched back to ${original_current:-no previous release}" >&2
 exit 1
}
trap '[ "$installation_complete" = true ] || rollback' EXIT
trap 'exit 1' HUP INT TERM
configure_memory_limits
dsh_default=false
if [ -f "$rollback_dir/enabled" ] && grep -qx 'weir-dsh.service' "$rollback_dir/enabled"; then dsh_default=true; fi
laya_default=false
if { [ -f "$rollback_dir/enabled" ] && grep -qx 'weir-laya-helper.service' "$rollback_dir/enabled"; } || [ -f "$base/center-laya/runtime.json" ]; then laya_default=true; fi
enable_dsh=$(resolve_optional_flag "${WEIR_ENABLE_DSH:-auto}" "$dsh_default" "WEIR_ENABLE_DSH")
enable_laya=$(resolve_optional_flag "${WEIR_ENABLE_LAYA:-auto}" "$laya_default" "WEIR_ENABLE_LAYA")
stop_units
if [ -n "$previous" ]; then ln -sfn "releases/$previous" "$base/previous"; fi
ln -sfn "releases/$version" "$base/current"
ln -sfn "$base/current/weir" /usr/local/bin/weir
install -d -m 0755 /usr/local/lib/weir
install -m 0755 "$package/install.sh" /usr/local/lib/weir/install.sh
install -d -m 0755 "$etc"
active=''

# —— 中心 ——
if [ "$has_center" = true ]; then
 id weir-center >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --shell /usr/sbin/nologin weir-center
 # dsh（DeepSeek Harness）的管理进程用独立用户：它能执行命令，所以读不到中心的配置、数据库与密钥。
 # 中心加入 weir-dsh 组，只为读取 dsh 写回的状态；dsh 只能读 control/，不能改中心下载的程序。
 id weir-dsh >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --shell /usr/sbin/nologin weir-dsh
 usermod -a -G weir-dsh weir-center
 # /var/lib/weir 由 root 持有；中心与 Gate 各自只拥有自己的子目录，互不可写。
 install -d -m 0755 "$lib"
 install -d -m 0700 -o weir-center -g weir-center "$etc/center" "$lib/center"
 install -d -m 0755 "$lib/dsh"
 install -d -m 0755 -o root -g root "$base/center-laya"
 # 自更新：中心写请求、读进度（组 weir-center 可写）；root 的 weir-update 执行，解包目录只有 root 能进。
 install -d -m 2770 -o root -g weir-center "$lib/update"
 install -d -m 0700 "${lib}-update-work"
 rmdir "$lib/update-work" >/dev/null 2>&1 || true
 install -d -m 0755 -o weir-center -g weir-center "$lib/dsh/runtime"
 install -d -m 2750 -o weir-center -g weir-dsh "$lib/dsh/control" "$lib/dsh/control/jobs"
 install -d -m 2750 -o weir-dsh -g weir-dsh "$lib/dsh/status" "$lib/dsh/status/jobs"
 install -d -m 0700 -o weir-dsh -g weir-dsh "$lib/dsh/state"
 if [ ! -f "$etc/center/config.json" ]; then
  setpriv --reuid=weir-center --regid=weir-center --init-groups \
   "$base/current/weir" center --config "$etc/center/config.json" --listen "$listen" --init >/dev/null
 fi
 # 单机角色：本机 Gate 的 Agent 在中心进程里运行（内核仍由 root 辅助程序托管），
 # 中心加入 weir-gate 组以读取设备文件、访问辅助程序套接字，并拥有 Gate 的状态目录。
 local_groups='weir-dsh'; local_env=''; local_paths=''; local_after=''
 if [ "$role" = standalone ]; then
  local_groups='weir-dsh weir-gate'
  local_env='Environment=WEIR_LOCAL_GATE=/etc/weir/gate/agent.json'
  local_paths=' /var/lib/weir/gate /run/weir'
  local_after=' weir-helper.service'
 fi
 write_center_unit
 write_laya_helper_unit
 write_dsh_unit
 # 自更新执行端：中心写入 request.json 后由 path 单元触发，以 root 运行一次。
 cat > "$units_dir/weir-update.path" <<'UNIT'
[Unit]
Description=Weir self-update request watcher
[Path]
PathExists=/var/lib/weir/update/request.json
Unit=weir-update.service
[Install]
WantedBy=multi-user.target
UNIT
 cat > "$units_dir/weir-update.service" <<'UNIT'
[Unit]
Description=Weir self-update (runs as root, downloads and verifies the release itself)
[Service]
Type=oneshot
ExecStart=/opt/weir/current/weir self-update --apply
TimeoutStartSec=30min
UMask=0027
UNIT
 active="$active $(center_active_units)"
fi

# —— Gate ——
if [ "$has_gate" = true ]; then
 id weir-gate >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --shell /usr/sbin/nologin weir-gate
 install -d -m 0750 -o root -g weir-gate "$etc/gate" "$etc/gate/cores" "$etc/gate/certs" "$base/cores"
 install -d -m 0755 "$lib"
 if [ "$role" = standalone ]; then
  install -d -m 0700 -o weir-center -g weir-center "$lib/gate"
  chown -R weir-center:weir-center "$lib/gate"
  usermod -a -G weir-gate weir-center
 else
  install -d -m 0700 -o weir-gate -g weir-gate "$lib/gate"
 fi
 # 宝塔默认站点只允许写 ACME 验证文件，不开放网站根目录或 nginx 配置。
 if [ -d /www/server/panel ] && [ -d /www/server/nginx/html ] && [ "$(readlink -f /www/server/nginx/html)" = /www/server/nginx/html ]; then
  if [ ! -L /www/server/nginx/html/.well-known ] && [ ! -L /www/server/nginx/html/.well-known/acme-challenge ]; then
   [ -d /www/server/nginx/html/.well-known ] || mkdir -m 0755 /www/server/nginx/html/.well-known
   [ -d /www/server/nginx/html/.well-known/acme-challenge ] || mkdir -m 0755 /www/server/nginx/html/.well-known/acme-challenge
  fi
 fi
 write_helper_unit
 if [ "$role" = standalone ]; then
  # 旧版单机的独立 Agent 服务：合并进中心进程后删除。
  systemctl disable --now weir-gate.service >/dev/null 2>&1 || true
  rm -f "$units_dir/weir-gate.service"
 else
  write_gate_unit
 fi
 # 内核由辅助程序作为子进程托管（降权为 weir-gate、崩溃自动重启），不再单独建 systemd 单元。
 rm -f "$units_dir/weir-xray.service" "$units_dir/weir-sing-box.service"
 active="$active weir-helper.service"
fi

# Gate upgrades execute outside the bounded core helper. Only an official
# numeric release version can be passed to this fixed root service.
if [ "$role" = gate ] || [ "$role" = standalone ]; then
 if [ "$role" = gate ]; then install -d -m 2770 -o root -g weir-gate "$lib/update"; fi
 cat > "$units_dir/weir-gate-update@.service" <<'UNIT'
[Unit]
Description=Weir Gate verified release upgrade %i
[Service]
Type=oneshot
ExecStart=/opt/weir/current/weir self-update --version %i
TimeoutStartSec=30min
UMask=0027
UNIT
 cat > "$units_dir/weir-laya-prepare.service" <<'UNIT'
[Unit]
Description=Weir Gate fixed official Laya preparation
[Service]
Type=oneshot
ExecStart=/opt/weir/current/weir laya prepare gate
TimeoutStartSec=25min
UMask=0027
UNIT
fi

# —— 单机：本机 Gate 用一次性凭证自动配对；中心只存摘要，配对成功后两边都删除 ——
if [ "$role" = standalone ] && [ ! -f "$etc/gate/agent.json" ]; then
 token=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
 printf '%s' "$token" > "$etc/gate/local-pair.token"
 chmod 0600 "$etc/gate/local-pair.token"
 printf '%s' "$token" | sha256sum | cut -d' ' -f1 > "$etc/center/local-pair.sha256"
 unset token
 chown weir-center:weir-center "$etc/center/local-pair.sha256"
 chmod 0600 "$etc/center/local-pair.sha256"
 cat > "$units_dir/weir-local-pair.service" <<UNIT
[Unit]
Description=Weir standalone local Gate pairing
After=network-online.target weir-center.service weir-helper.service
ConditionPathExists=/etc/weir/gate/local-pair.token
ConditionPathExists=!/etc/weir/gate/agent.json
[Service]
Type=oneshot
TimeoutStartSec=infinity
ExecStart=/opt/weir/current/weir gate local-pair --config /etc/weir/gate/agent.json --token-file /etc/weir/gate/local-pair.token --center http://127.0.0.1:$port
[Install]
WantedBy=multi-user.target
UNIT
fi

printf '%s\n' "$role" > "$etc/role"
chmod 0644 "$etc/role"
systemctl daemon-reload
if [ "$has_center" = true ]; then
 systemctl reset-failed weir-update.path weir-update.service >/dev/null 2>&1 || true
fi
for unit in $active; do
 systemctl enable "$unit" >/dev/null
 systemctl restart "$unit" || rollback
done
if [ "$has_center" = true ]; then
 healthy=false
 for attempt in 1 2 3 4 5 6 7 8 9 10; do
  if "$base/current/weir" center --config "$etc/center/config.json" --health-check >/dev/null 2>&1; then healthy=true; break; fi
  sleep 1
 done
 [ "$healthy" = true ] || rollback
fi
if [ "$has_gate" = true ]; then
 ready=false
 for attempt in 1 2 3 4 5; do
  if "$base/current/weir" gate helper-health >/dev/null 2>&1; then ready=true; break; fi
  sleep 1
 done
 [ "$ready" = true ] || rollback
 # 添加 VPS 的安装器还要替换身份，不能在它配对前启动旧 Agent；普通升级仍沿用原身份启动。
 if [ "$role" = gate ] && [ -f "$etc/gate/agent.json" ] && [ "${WEIR_GATE_PAIRING:-0}" != 1 ]; then systemctl enable --now weir-gate.service >/dev/null; fi
 if [ -f "$units_dir/weir-local-pair.service" ] && [ ! -f "$etc/gate/agent.json" ]; then
  systemctl enable weir-local-pair.service >/dev/null
  systemctl start --no-block weir-local-pair.service
 fi
fi

prune_releases() {
 # 安装器仍持有 weir-install.lock；这里只删除已切换且启动成功后的旧目录。
 references=$(for proc in /proc/[0-9]*; do
  for file in "$proc/exe" "$proc/cwd" "$proc"/fd/*; do readlink "$file" 2>/dev/null || true; done
  if [ -r "$proc/maps" ]; then sed -n 's/^[^/]*\(\/.*\)$/\1/p' "$proc/maps"; fi
 done)
 for proc in /proc/[0-9]*; do
  if [ -d "$proc" ] && { [ ! -r "$proc/fd" ] || [ ! -r "$proc/maps" ]; }; then
   echo "WARN release cleanup update=$update_id version=$version cannot_inspect=$(basename "$proc")" >&2
   return
  fi
 done
 removed=0; bytes=0; protected=0
 for old in "$base"/releases/*; do
  name=$(basename "$old")
  case "$name" in [0-9]*) ;; *) continue;; esac
  case "$name" in ''|.|..|*[!a-zA-Z0-9._+-]*) continue;; esac
  [ "$name" != "$version" ] && [ "$name" != "$previous" ] || continue
  if [ -L "$old" ] || [ ! -d "$old" ]; then
   echo "WARN release cleanup update=$update_id version=$version unsafe=$name" >&2
   continue
  fi
  if printf '%s\n' "$references" | awk -v p="$old" '$0 == p || $0 == p " (deleted)" || index($0, p "/") == 1 {found=1} END {exit !found}'; then protected=$((protected+1)); continue; fi
  size_line=$(du -sb "$old") || { echo "WARN release cleanup update=$update_id version=$version size_failed=$name" >&2; continue; }
  size=${size_line%%[!0-9]*}
  case "$size" in ''|*[!0-9]*) echo "WARN release cleanup update=$update_id version=$version invalid_size=$name" >&2; continue;; esac
  if rm -rf -- "$old"; then removed=$((removed+1)); bytes=$((bytes+size))
  else echo "WARN release cleanup update=$update_id version=$version remove_failed=$name" >&2; fi
 done
 echo "release cleanup update=$update_id version=$version removed=$removed bytes=$bytes protected=$protected"
}
installation_complete=true
trap - EXIT HUP INT TERM
rm -f "$base/.install-pending"
rm -rf -- "$rollback_dir"
prune_releases

echo "Installed Weir $version ($role)."
if [ "$has_center" = true ]; then
 if grep -Eq '"installed"[[:space:]]*:[[:space:]]*true' "$etc/center/config.json"; then
  echo 'Center is initialized; configuration and data were kept.'
 else
  echo 'Center is not initialized yet. Open https://<your domain> and enter this token in the setup wizard:'
  setpriv --reuid=weir-center --regid=weir-center --init-groups \
   "$base/current/weir" center --config "$etc/center/config.json" --token || true
  echo '  Expired? Run weir and choose 6; it shows a fresh token. Terminal setup: weir center --setup'
 fi
fi
if [ "$role" = standalone ]; then echo 'The local Gate pairs itself after the center is initialized.'; fi
if [ "$role" = gate ] && [ ! -f "$etc/gate/agent.json" ]; then echo 'Pair this Gate from the center (Add Gate) to finish.'; fi
