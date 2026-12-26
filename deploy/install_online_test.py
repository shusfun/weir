import hashlib
import io
import json
import os
import pathlib
import shutil
import stat
import subprocess
import tarfile
import tempfile
import textwrap
import unittest


def shell_program():
    if os.name != "nt":
        found = shutil.which("bash")
        if not found:
            raise unittest.SkipTest("bash is not installed")
        return found
    candidate = pathlib.Path(r"C:\Program Files\Git\bin\bash.exe")
    if candidate.exists():
        return str(candidate)
    found = shutil.which("bash")
    if found and "system32" not in found.lower():
        return found
    raise unittest.SkipTest("bash is not installed")


def archive(version, arch="amd64"):
    payload = io.BytesIO()
    members = {
        "install.sh": "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$INSTALL_LOG\"\n",
        "weir": "weir",
        "VERSION": version + "\n",
    }
    sums = []
    with tarfile.open(fileobj=payload, mode="w:gz") as bundle:
        encoded = {name: data.encode() for name, data in members.items()}
        for name, data in encoded.items():
            sums.append(hashlib.sha256(data).hexdigest() + "  " + name)
        text = ("\n".join(sums) + "\n").encode()
        encoded["SHA256SUMS"] = text
        for name, data in encoded.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = 0o755
            bundle.addfile(info, io.BytesIO(data))
    body = payload.getvalue()
    name = f"weir-{version}-linux-{arch}.tar.gz"
    checksum = hashlib.sha256(body).hexdigest() + "  " + name + "\n"
    return body, checksum, name


class OnlineInstallTests(unittest.TestCase):
    def setUp(self):
        self.root = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.root, True)
        self.body, self.checksum, self.name = archive("0.2.0")
        (self.root / self.name).write_bytes(self.body)
        (self.root / "checksums.txt").write_text(self.checksum, encoding="utf-8")
        (self.root / "latest.json").write_text('{"tag_name":"v0.2.0"}', encoding="utf-8")
        curl = self.root / "curl"
        curl.write_text(textwrap.dedent("""\
            #!/bin/sh
            out=""
            dump=""
            prev=""
            url=""
            for arg in "$@"; do
              if [ "$prev" = "-o" ]; then out=$arg; fi
              if [ "$prev" = "-D" ]; then dump=$arg; fi
              case "$arg" in
                https://*) url=$arg ;;
              esac
              prev=$arg
            done
            printf '%s\\n' "$url" >> "$CURL_LOG"
            printf '%s\\n' "$*" >> "$CURL_ARGV"
            if [ -n "$dump" ]; then : > "$dump"; fi
            # 模拟加速镜像：https://<mirror>/https://github.com/...
            case "$url" in
              https://*/https://github.com/*/weir-*-linux-*.tar.gz)
                mirror=${url#https://}; mirror=${mirror%%/*}
                case ",${DEAD_MIRRORS:-}," in *",$mirror,"*) exit 7 ;; esac
                case ",${BAD_MIRRORS:-}," in *",$mirror,"*) printf 'tampered' > "$out"; printf '200'; exit 0 ;; esac
                cp "$CURL_FIXTURE"/weir-*-linux-*.tar.gz "$out"
                printf '200'
                exit 0 ;;
            esac
            # 模拟直连附件过慢：首次直连压缩包按速度下限中止（curl 退出码 28）
            case "$url" in
              https://github.com/*/releases/download/*/weir-*-linux-*.tar.gz)
                if [ -n "${DIRECT_SLOW:-}" ] && [ ! -e "$DIRECT_SLOW" ]; then : > "$DIRECT_SLOW"; exit 28; fi ;;
            esac
            # 模拟下载挂起，供中断清理测试使用
            case "$url" in
              https://release-assets.githubusercontent.com/asset/weir-*)
                if [ -n "${HANG_MARK:-}" ]; then echo $$ > "$HANG_MARK.tmp"; mv "$HANG_MARK.tmp" "$HANG_MARK"; exec sleep 30; fi ;;
            esac
            # 模拟 GitHub 附件 302 到带签名查询串的存储地址
            case "$url" in
              https://github.com/*/releases/download/*)
                file=${url##*/}
                printf 'HTTP/1.1 302 Found\\r\\nLocation: https://release-assets.githubusercontent.com/asset/%s?sp=r&sig=abc%%3D\\r\\n\\r\\n' "$file" > "$dump"
                printf '302'
                exit 0 ;;
            esac
            case "$url" in
              */releases/latest) cp "$CURL_FIXTURE/latest.json" "$out" ;;
              *'/releases?per_page=20') cp "$CURL_FIXTURE/latest.json" "$out" ;;
              */asset/checksums.txt\\?*) cp "$CURL_FIXTURE/checksums.txt" "$out" ;;
              */asset/weir-*-linux-*.tar.gz\\?*) cp "$CURL_FIXTURE"/weir-*-linux-*.tar.gz "$out" ;;
              *) printf 'unexpected\\n' >> "$CURL_LOG"; exit 1 ;;
            esac
            printf '200'
            """), encoding="utf-8")
        curl.chmod(curl.stat().st_mode | stat.S_IEXEC)
        self.install_log = self.root / "install.log"
        self.env = os.environ.copy()
        self.env.update({
            "PATH": self.root.as_posix() + ":" + self.env.get("PATH", ""),
            "CURL_LOG": (self.root / "curl.log").as_posix(),
            "CURL_ARGV": (self.root / "curl-argv.log").as_posix(),
            "CURL_FIXTURE": self.root.as_posix(),
            "INSTALL_LOG": self.install_log.as_posix(),
            "WEIR_NONINTERACTIVE": "1",
            "WEIR_ALLOW_NON_ROOT": "1",
            "WEIR_GITHUB_TOKEN": "sentinel-token-value",
            "WEIR_CURL": (self.root / "curl").as_posix(),
            "TMPDIR": self.root.as_posix(),
            "WEIR_ARCH": "x86_64",
            "WEIR_ROLE_FILE": (self.root / "missing-role").as_posix(),
            "WEIR_CENTER_CONFIG": (self.root / "missing-center-config.json").as_posix(),
            "WEIR_GATE_CONFIG": (self.root / "missing-gate-agent.json").as_posix(),
            "WEIR_VERSION_FILE": (self.root / "missing-version").as_posix(),
        })

    def run_script(self, *args, tty=None):
        env = self.env.copy()
        if tty is not None:
            path = self.root / "tty"
            path.write_text(tty, encoding="utf-8", newline="\n")
            env["WEIR_DEV_TTY"] = path.as_posix()
            env.pop("WEIR_NONINTERACTIVE", None)
        return subprocess.run([shell_program(), str(pathlib.Path(__file__).resolve().parent / "install-online.sh"), *args], text=True, encoding="utf-8", errors="replace", capture_output=True, env=env)

    def test_checksum_match_runs_package_installer(self):
        completed = self.run_script("center", "127.0.0.1:19810")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        recorded = self.install_log.read_text(encoding="utf-8")
        self.assertIn("center 127.0.0.1:19810", recorded)
        self.assertNotIn("sentinel-token-value", completed.stdout + completed.stderr)
        self.assertNotIn("sentinel-token-value", (self.root / "curl-argv.log").read_text(encoding="utf-8"))

    def test_arm64_host_downloads_arm64_package(self):
        body, checksum, name = archive("0.2.0", "arm64")
        (self.root / self.name).unlink()
        (self.root / name).write_bytes(body)
        (self.root / "checksums.txt").write_text(checksum, encoding="utf-8")
        self.env["WEIR_ARCH"] = "aarch64"
        completed = self.run_script("gate")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        urls = (self.root / "curl.log").read_text(encoding="utf-8")
        self.assertIn("weir-0.2.0-linux-arm64.tar.gz", urls)
        self.assertNotIn("linux-amd64", urls)

    def test_unsupported_arch_refused(self):
        self.env["WEIR_ARCH"] = "riscv64"
        completed = self.run_script("gate")
        self.assertNotEqual(completed.returncode, 0)
        self.assertIn("不支持的处理器架构", completed.stderr)
        self.assertFalse(self.install_log.exists())

    def test_release_asset_redirect_to_signed_url(self):
        completed = self.run_script("gate")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        urls = (self.root / "curl.log").read_text(encoding="utf-8")
        self.assertIn("https://release-assets.githubusercontent.com/asset/checksums.txt?sp=r&sig=abc%3D", urls)
        self.assertNotIn("sig=abc", completed.stdout + completed.stderr)
        # 令牌配置不得转发到签名存储主机
        for line in (self.root / "curl-argv.log").read_text(encoding="utf-8").splitlines():
            # 每次下载都必须带卡住检测，避免无限等待
            self.assertIn("--speed-limit", line)
            self.assertIn("--speed-time", line)
            if "release-assets.githubusercontent.com" in line:
                self.assertNotIn("--config", line)
            elif "api.github.com" in line:
                self.assertIn("--config", line)

    def test_query_rejected_outside_signed_hosts(self):
        (self.root / "latest.json").write_text('{"tag_name":"v0.2.0"}', encoding="utf-8")
        curl = self.root / "curl"
        curl.write_text("#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in -D) d=1 ;; *) [ -n \"$d\" ] && { printf 'Location: https://github.com/x?y=1\\r\\n' > \"$a\"; d=; } ;; esac; done\nprintf '302'\n", encoding="utf-8")
        completed = self.run_script("gate")
        self.assertNotEqual(completed.returncode, 0)
        self.assertIn("下载地址被拒绝", completed.stderr)
        self.assertFalse(self.install_log.exists())

    def test_list_versions_allows_fixed_page_query(self):
        completed = self.run_script("list-versions")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("v0.2.0", completed.stdout)

    def test_interactive_prompts_reach_terminal(self):
        completed = self.run_script(tty="1\n1\n\n\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("请输入选项 [1]: ", completed.stderr)
        self.assertIn("监听地址 [127.0.0.1]: ", completed.stderr)
        argv = (self.root / "curl-argv.log").read_text(encoding="utf-8").splitlines()
        self.assertTrue(any("--progress-bar" in line and "release-assets" in line for line in argv))
        self.assertFalse(any("--progress-bar" in line and "api.github.com" in line for line in argv))
        # 交互安装默认单机角色
        self.assertIn("standalone 127.0.0.1:19810", self.install_log.read_text(encoding="utf-8"))

    def test_slow_direct_switches_to_mirror(self):
        self.env["DIRECT_SLOW"] = (self.root / "direct-slow").as_posix()
        self.env["DEAD_MIRRORS"] = "gh-proxy.com"
        self.env["BAD_MIRRORS"] = "ghfast.top"
        completed = self.run_script("gate")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertTrue(self.install_log.exists())
        urls = (self.root / "curl.log").read_text(encoding="utf-8")
        # 不可用与校验不一致的镜像依次跳过，第三个镜像成功后不再尝试后续镜像
        self.assertIn("https://gh-proxy.com/https://github.com/", urls)
        self.assertIn("https://ghfast.top/https://github.com/", urls)
        self.assertIn("https://ghproxy.net/https://github.com/", urls)
        self.assertNotIn("gh.llkk.cc", urls)
        self.assertIn("校验不一致", completed.stdout)
        # 校验和只从 GitHub 获取，令牌不发给镜像
        for line in (self.root / "curl-argv.log").read_text(encoding="utf-8").splitlines():
            if "https://ghproxy.net/" in line or "https://ghfast.top/" in line:
                self.assertNotIn("--config", line)
                self.assertNotIn("checksums.txt", line)

    def test_all_mirrors_fail_falls_back_to_direct(self):
        self.env["DIRECT_SLOW"] = (self.root / "direct-slow").as_posix()
        self.env["DEAD_MIRRORS"] = "gh-proxy.com,ghfast.top,ghproxy.net,gh.llkk.cc"
        completed = self.run_script("gate")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("继续直连", completed.stdout)
        self.assertTrue(self.install_log.exists())

    def test_tampered_archive_from_every_source_does_not_install(self):
        self.env["DIRECT_SLOW"] = (self.root / "direct-slow").as_posix()
        self.env["BAD_MIRRORS"] = "gh-proxy.com,ghfast.top,ghproxy.net,gh.llkk.cc"
        (self.root / self.name).write_bytes(b"tampered")
        completed = self.run_script("gate")
        self.assertNotEqual(completed.returncode, 0)
        self.assertFalse(self.install_log.exists())

    def test_mirrors_off_skips_mirrors(self):
        self.env["DIRECT_SLOW"] = (self.root / "direct-slow").as_posix()
        self.env["WEIR_GITHUB_MIRRORS"] = "off"
        completed = self.run_script("gate")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        urls = (self.root / "curl.log").read_text(encoding="utf-8")
        self.assertNotIn("/https://github.com/", urls)

    def test_invalid_mirror_rejected_before_download(self):
        self.env["WEIR_GITHUB_MIRRORS"] = "evil.example/path?x=1"
        completed = self.run_script("gate")
        self.assertNotEqual(completed.returncode, 0)
        self.assertIn("WEIR_GITHUB_MIRRORS", completed.stderr)
        self.assertFalse((self.root / "curl.log").exists())

    def test_terminate_during_download_removes_workdir(self):
        mark = (self.root / "hang.pid").as_posix()
        script = (pathlib.Path(__file__).resolve().parent / "install-online.sh").as_posix()
        wrapper = textwrap.dedent(f"""\
            HANG_MARK='{mark}' "$BASH" '{script}' gate >/dev/null 2>&1 &
            pid=$!
            for i in $(seq 1 100); do [ -s '{mark}' ] && break; sleep 0.1; done
            kill -TERM "$pid"
            kill -TERM "$(cat '{mark}')" 2>/dev/null
            wait "$pid"
            echo "status=$?"
            """)
        completed = subprocess.run([shell_program(), "-c", wrapper], text=True, encoding="utf-8", errors="replace", capture_output=True, env=self.env, timeout=60)
        self.assertIn("status=143", completed.stdout, completed.stderr)
        self.assertEqual(list(self.root.glob("weir-install-*")), [])
        self.assertFalse(self.install_log.exists())

    def test_non_local_listen_warns_plain_http(self):
        completed = self.run_script("center", "0.0.0.0:19810")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("明文 HTTP", completed.stdout)
        self.assertIn("center 0.0.0.0:19810", self.install_log.read_text(encoding="utf-8"))

    def test_bad_checksum_does_not_install(self):
        (self.root / "checksums.txt").write_text("0" * 64 + "  " + self.name + "\n", encoding="utf-8")
        completed = self.run_script("gate")
        self.assertNotEqual(completed.returncode, 0)
        self.assertFalse(self.install_log.exists())

    def test_bad_version_does_not_download(self):
        completed = self.run_script("--version", "0.2.0-rc1", "center")
        self.assertNotEqual(completed.returncode, 0)
        self.assertFalse((self.root / "curl.log").exists())

    def installed(self, role="gate", version=None, listen=None, raw_config=None, gate_config=None, plan_output=None, kept_output=None, plan_exit=0):
        # 模拟已安装：角色文件 + 本机保存的 install.sh（支持 uninstall-plan 与记录被调用参数）
        role_file = self.root / "role"
        role_file.write_text(role + "\n", encoding="utf-8")
        default_plans = {
            "center": (
                "role=center\n"
                "program=/usr/local/bin/weir /usr/local/lib/weir /opt/weir/releases /opt/weir/current /opt/weir/previous /opt/weir/center-laya\n"
                "services=weir-center.service weir-dsh.service weir-laya-helper.service weir-update.path weir-update.service weir-install-recover.service\n"
                "config=/etc/weir/role /etc/weir/center\n"
                "data=/var/lib/weir/update /var/lib/weir-update-work /var/lib/weir/center /var/lib/weir/dsh\n"
                "kernels=/var/lib/weir/center/kernels\n"
                "logs=weir-center weir-dsh weir-laya-helper weir-update\n"
            ),
            "gate": (
                "role=gate\n"
                "program=/usr/local/bin/weir /usr/local/lib/weir /opt/weir/releases /opt/weir/current /opt/weir/previous\n"
                "services=weir-gate.service weir-helper.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service\n"
                "config=/etc/weir/role /etc/weir/gate\n"
                "data=/var/lib/weir/update /var/lib/weir-update-work /var/lib/weir/gate\n"
                "kernels=/opt/weir/cores /var/lib/weir/gate/kernels\n"
                "logs=weir-gate weir-helper\n"
            ),
            "standalone": (
                "role=standalone\n"
                "program=/usr/local/bin/weir /usr/local/lib/weir /opt/weir/releases /opt/weir/current /opt/weir/previous /opt/weir/center-laya\n"
                "services=weir-center.service weir-dsh.service weir-laya-helper.service weir-update.path weir-update.service weir-helper.service weir-local-pair.service weir-gate-update@.service weir-laya-prepare.service weir-install-recover.service\n"
                "config=/etc/weir/role /etc/weir/center /etc/weir/gate\n"
                "data=/var/lib/weir/update /var/lib/weir-update-work /var/lib/weir/center /var/lib/weir/gate /var/lib/weir/dsh\n"
                "kernels=/var/lib/weir/center/kernels /opt/weir/cores /var/lib/weir/gate/kernels\n"
                "logs=weir-center weir-helper weir-dsh weir-laya-helper weir-update\n"
            ),
        }
        plan_file = self.root / "uninstall-plan.txt"
        plan_file.write_text(plan_output if plan_output is not None else default_plans.get(role, default_plans["gate"]), encoding="utf-8")
        kept_text = kept_output if kept_output is not None else "Removed program and services. Kept configuration, data and downloaded kernel cache: /etc/weir/role /var/lib/weir/kept-stub. Systemd journal logs (journalctl -u weir-*) are not touched."
        installer = self.root / "local-install.sh"
        installer.write_text(
            "#!/bin/sh\n"
            "if [ \"$1\" = \"uninstall-plan\" ]; then\n"
            f"  [ {plan_exit} -eq 0 ] || {{ echo 'plan failed' >&2; exit {plan_exit}; }}\n"
            f"  cat '{plan_file.as_posix()}'\n"
            "  exit 0\n"
            "fi\n"
            "printf '%s\\n' \"$*\" >> \"$INSTALL_LOG\"\n"
            "if [ \"$1\" = \"uninstall\" ] && [ \"$2\" = \"--keep-data\" ]; then\n"
            f"  printf '%s\\n' '{kept_text}'\n"
            "fi\n",
            encoding="utf-8",
        )
        installer.chmod(installer.stat().st_mode | stat.S_IEXEC)
        self.env["WEIR_ROLE_FILE"] = role_file.as_posix()
        self.env["WEIR_LOCAL_INSTALLER"] = installer.as_posix()
        if version is not None:
            version_file = self.root / "VERSION"
            version_file.write_text(version + "\n", encoding="utf-8")
            self.env["WEIR_VERSION_FILE"] = version_file.as_posix()
        if raw_config is not None or listen is not None:
            cfg_file = self.root / "center-config.json"
            body = raw_config if raw_config is not None else json.dumps({"installed": True, "listen": listen})
            cfg_file.write_text(body, encoding="utf-8")
            self.env["WEIR_CENTER_CONFIG"] = cfg_file.as_posix()
        if gate_config is not None:
            gate_file = self.root / "gate-agent.json"
            gate_file.write_text(gate_config, encoding="utf-8")
            self.env["WEIR_GATE_CONFIG"] = gate_file.as_posix()

    def test_existing_standalone_and_center_noninteractive_upgrade_preserves_listen(self):
        for role in ("standalone", "center"):
            with self.subTest(role=role):
                self.install_log.unlink(missing_ok=True)
                curl_log = self.root / "curl.log"
                curl_log.unlink(missing_ok=True)
                self.installed(
                    role=role,
                    version="0.1.38",
                    raw_config='{"installed":true,"listen":"127.0.0.1:22341","encryption_key":"abc:def"}',
                )
                completed = self.run_script()
                self.assertEqual(completed.returncode, 0, completed.stderr)
                self.assertIn(f"{role} 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))
                self.assertIn("v0.1.38 -> v0.2.0", completed.stdout)
                latest_hits = [u for u in curl_log.read_text(encoding="utf-8").splitlines() if u.endswith("/releases/latest")]
                self.assertEqual(len(latest_hits), 1)

    def test_existing_gate_noninteractive_upgrade(self):
        self.installed(role="gate", version="0.1.38")
        completed = self.run_script()
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").splitlines(), ["gate"])
        self.assertIn("v0.1.38 -> v0.2.0", completed.stdout)

    def test_existing_standalone_interactive_menu(self):
        for choice in ("1", ""):
            with self.subTest(choice=repr(choice)):
                self.install_log.unlink(missing_ok=True)
                self.installed(role="standalone", version="0.1.38", listen="127.0.0.1:22341")
                completed = self.run_script(tty=f"1\n{choice}\n")
                self.assertEqual(completed.returncode, 0, completed.stderr)
                self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))
                self.assertNotIn("选择安装角色", completed.stdout)
                self.assertNotIn("监听地址", completed.stderr)

        self.install_log.unlink(missing_ok=True)
        (self.root / "curl.log").unlink(missing_ok=True)
        self.installed(role="standalone", version="0.1.38", listen="127.0.0.1:22341")
        completed = self.run_script(tty="1\n2\n1\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--keep-data"])
        self.assertFalse((self.root / "curl.log").exists())

        self.install_log.unlink(missing_ok=True)
        (self.root / "curl.log").unlink(missing_ok=True)
        completed = self.run_script(tty="1\n0\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("已退出", completed.stdout)
        self.assertFalse(self.install_log.exists())
        self.assertFalse((self.root / "curl.log").exists())

        self.install_log.unlink(missing_ok=True)
        (self.root / "curl.log").unlink(missing_ok=True)
        completed = self.run_script(tty="1\n9\n0\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("无效选项", completed.stderr)
        self.assertIn("已退出", completed.stdout)
        self.assertFalse(self.install_log.exists())
        self.assertFalse((self.root / "curl.log").exists())

        self.install_log.unlink(missing_ok=True)
        (self.root / "curl.log").unlink(missing_ok=True)
        completed = self.run_script("-v", "0.2.0", tty="1\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertNotIn("升级到最新正式版", completed.stdout)
        self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))
        self.assertNotIn("/releases/latest", (self.root / "curl.log").read_text(encoding="utf-8"))

    def test_same_version_reinstall_prompts_and_noninteractive_repairs(self):
        self.installed(role="standalone", version="0.2.0", listen="127.0.0.1:22341")

        cancelled = self.run_script(tty="1\n1\nn\n")
        self.assertEqual(cancelled.returncode, 0, cancelled.stderr)
        self.assertIn("已经是这个版本", cancelled.stdout)
        self.assertIn("确认重新安装以修复服务？ [y/N] ", cancelled.stderr)
        self.assertIn("已取消重新安装", cancelled.stdout)
        self.assertFalse(self.install_log.exists())

        confirmed = self.run_script(tty="1\n1\ny\n")
        self.assertEqual(confirmed.returncode, 0, confirmed.stderr)
        self.assertIn("正在重新安装以修复服务", confirmed.stdout)
        self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))

        self.install_log.unlink(missing_ok=True)
        noninteractive = self.run_script()
        self.assertEqual(noninteractive.returncode, 0, noninteractive.stderr)
        self.assertIn("已经是这个版本", noninteractive.stdout)
        self.assertIn("正在重新安装以修复服务", noninteractive.stdout)
        self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))

    def test_role_expansion_and_conflict(self):
        self.installed(role="center", version="0.2.0", listen="127.0.0.1:22341")
        expanded = self.run_script("standalone")
        self.assertEqual(expanded.returncode, 0, expanded.stderr)
        self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))

        self.install_log.unlink(missing_ok=True)
        expanded_tty = self.run_script("standalone", tty="1\n")
        self.assertEqual(expanded_tty.returncode, 0, expanded_tty.stderr)
        self.assertNotIn("升级到最新正式版", expanded_tty.stdout)
        self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))

        self.install_log.unlink(missing_ok=True)
        (self.root / "curl.log").unlink(missing_ok=True)
        rejected = self.run_script("gate")
        self.assertNotEqual(rejected.returncode, 0)
        self.assertIn("standalone", rejected.stderr)
        self.assertFalse(self.install_log.exists())
        self.assertFalse((self.root / "curl.log").exists())

        self.installed(role="standalone", version="0.1.38", listen="127.0.0.1:22341")
        kept = self.run_script("gate")
        self.assertEqual(kept.returncode, 0, kept.stderr)
        self.assertIn("standalone 127.0.0.1:22341", self.install_log.read_text(encoding="utf-8"))

    def test_paired_gate_cannot_expand_to_standalone_but_unpaired_gate_can(self):
        self.installed(role="gate", version="0.1.38", gate_config='{"gate_id":"g1"}\n')
        rejected = self.run_script("standalone")
        self.assertNotEqual(rejected.returncode, 0)
        self.assertIn("已有配对身份", rejected.stderr)
        self.assertFalse(self.install_log.exists())
        self.assertFalse((self.root / "curl.log").exists())

        gate_file = self.root / "gate-agent.json"
        if os.name == "posix":
            gate_file.unlink()
            gate_file.symlink_to(self.root / "missing-agent-target")
            rejected_link = self.run_script("standalone")
            self.assertNotEqual(rejected_link.returncode, 0)
            self.assertIn("已有配对身份", rejected_link.stderr)
            self.assertFalse(self.install_log.exists())
            self.assertFalse((self.root / "curl.log").exists())

        gate_file.unlink()
        expanded = self.run_script("standalone")
        self.assertEqual(expanded.returncode, 0, expanded.stderr)
        self.assertIn("standalone 127.0.0.1:19810", self.install_log.read_text(encoding="utf-8"))

    def test_invalid_center_config_falls_back_to_default_listen(self):
        bad_configs = [
            "{broken json",
            '{"installed":true}',
            '{"listen":"127.0.0.1:0"}',
            '{"listen":"127.0.0.1:99999"}',
            '{"listen":"127.0.0.1:abc"}',
            '{"listen":":22341"}',
            '{"listen":"22341"}',
        ]
        for raw in bad_configs:
            with self.subTest(raw=raw):
                self.install_log.unlink(missing_ok=True)
                self.installed(role="center", version="0.1.38", raw_config=raw)
                completed = self.run_script()
                self.assertEqual(completed.returncode, 0, completed.stderr)
                self.assertIn("center 127.0.0.1:19810", self.install_log.read_text(encoding="utf-8"))

    def test_uninstall_not_installed(self):
        completed = self.run_script("uninstall", "--purge")
        self.assertNotEqual(completed.returncode, 0)
        self.assertIn("尚未安装", completed.stderr)

    def test_yes_flag_rejected_as_unknown_option(self):
        self.installed("gate")
        for args in (("uninstall", "-y"), ("uninstall", "--yes"), ("-y",)):
            with self.subTest(args=args):
                self.install_log.unlink(missing_ok=True)
                completed = self.run_script(*args)
                self.assertNotEqual(completed.returncode, 0)
                self.assertIn("未知参数", completed.stderr)
                self.assertFalse(self.install_log.exists())

    def test_uninstall_without_confirmation_does_not_run(self):
        self.installed()
        completed = self.run_script("uninstall")
        self.assertNotEqual(completed.returncode, 0)
        self.assertIn("没有终端", completed.stderr)
        self.assertIn("--purge", completed.stderr)
        self.assertIn("--keep-data", completed.stderr)
        self.assertFalse(self.install_log.exists())

    def test_interactive_cancel_does_not_uninstall(self):
        self.installed()
        completed = self.run_script("uninstall", tty="1\n0\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertIn("卸载已取消", completed.stdout + completed.stderr)
        self.assertFalse(self.install_log.exists())

    def test_interactive_retain_keeps_data(self):
        self.installed("standalone")
        completed = self.run_script("uninstall", tty="1\n1\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--keep-data"])

    def test_noninteractive_purge(self):
        self.installed()
        completed = self.run_script("uninstall", "--purge")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--purge"])

    def test_noninteractive_uninstall_requires_explicit_mode(self):
        self.installed("gate")
        for args in (("uninstall",), ("uninstall", "--purge", "--keep-data")):
            with self.subTest(args=args):
                self.install_log.unlink(missing_ok=True)
                completed = self.run_script(*args)
                self.assertNotEqual(completed.returncode, 0)
                combined = completed.stdout + completed.stderr
                self.assertIn("--purge", combined)
                self.assertIn("--keep-data", combined)
                self.assertFalse(self.install_log.exists())

    def test_noninteractive_uninstall_keep_data_and_purge_flags(self):
        self.installed("standalone", kept_output="Removed program and services. Kept configuration, data and downloaded kernel cache: /sentinel/kept-path. Systemd journal logs (journalctl -u weir-*) are not touched.")
        kept = self.run_script("uninstall", "--keep-data")
        self.assertEqual(kept.returncode, 0, kept.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--keep-data"])
        self.assertIn("/sentinel/kept-path", kept.stdout)
        self.assertNotIn("/var/lib/weir/center/kernels", kept.stdout)

        self.install_log.unlink()
        purged = self.run_script("uninstall", "--purge")
        self.assertEqual(purged.returncode, 0, purged.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--purge"])
        self.assertIn("内核缓存", purged.stdout)

    def test_interactive_uninstall_displays_paths_from_install_sh_plan(self):
        sentinel_plan = (
            "role=gate\n"
            "program=/opt/sentinel-prog /opt/sentinel-bin\n"
            "services=weir-sentinel.service\n"
            "config=/etc/sentinel-cfg\n"
            "data=/var/lib/sentinel-data\n"
            "kernels=/opt/sentinel-kernels\n"
            "logs=weir-sentinel\n"
        )
        self.installed("gate", plan_output=sentinel_plan)
        completed = self.run_script("uninstall", tty="1\n0\n")
        self.assertEqual(completed.returncode, 0, completed.stderr)
        for token in ("/opt/sentinel-prog", "/opt/sentinel-bin", "weir-sentinel.service", "/etc/sentinel-cfg", "/var/lib/sentinel-data", "/opt/sentinel-kernels", "journalctl -u weir-sentinel"):
            self.assertIn(token, completed.stdout)
        for old_path in ("weir-gate.service", "/opt/weir/cores", "/etc/weir/gate"):
            self.assertNotIn(old_path, completed.stdout)
        self.assertFalse(self.install_log.exists())

        self.installed("gate", plan_exit=1)
        failed = self.run_script("uninstall", tty="1\n1\n")
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("无法读取卸载清单", failed.stderr)
        self.assertFalse(self.install_log.exists())

    def test_interactive_uninstall_choice_lists_role_items_and_requires_choice(self):
        self.installed("gate", kept_output="Removed program and services. Kept configuration, data and downloaded kernel cache: /etc/weir/gate /opt/weir/cores. Systemd journal logs (journalctl -u weir-*) are not touched.")
        gate_res = self.run_script("uninstall", tty="1\n\n1\n")
        self.assertEqual(gate_res.returncode, 0, gate_res.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--keep-data"])
        for token in ("仅卸载程序，保留数据（可重装恢复）", "全部删除", "weir-gate.service", "/etc/weir/gate", "/var/lib/weir/gate", "/opt/weir/cores", "journalctl"):
            self.assertIn(token, gate_res.stdout)
        for center_only in ("weir-center.service", "/var/lib/weir/center", "weir-dsh.service"):
            self.assertNotIn(center_only, gate_res.stdout)
        self.assertIn("无效选项", gate_res.stderr)
        self.assertIn("/opt/weir/cores", gate_res.stdout)

        self.install_log.unlink()
        self.installed("center")
        center_res = self.run_script("uninstall", tty="1\n2\n")
        self.assertEqual(center_res.returncode, 0, center_res.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--purge"])
        for token in ("weir-center.service", "/var/lib/weir/center", "/var/lib/weir/center/kernels"):
            self.assertIn(token, center_res.stdout)
        for gate_only in ("weir-gate.service", "/opt/weir/cores"):
            self.assertNotIn(gate_only, center_res.stdout)

        self.install_log.unlink()
        self.installed("standalone")
        standalone_res = self.run_script("uninstall", tty="1\n0\n")
        self.assertEqual(standalone_res.returncode, 0, standalone_res.stderr)
        self.assertFalse(self.install_log.exists())
        for token in ("weir-center.service", "weir-helper.service", "/var/lib/weir/center/kernels", "/opt/weir/cores"):
            self.assertIn(token, standalone_res.stdout)

    def test_interactive_uninstall_english_messages(self):
        self.installed("gate", kept_output="Removed program and services. Kept configuration, data and downloaded kernel cache: /opt/weir/cores. Systemd journal logs (journalctl -u weir-*) are not touched.")
        kept = self.run_script("uninstall", tty="2\n1\n")
        self.assertEqual(kept.returncode, 0, kept.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--keep-data"])
        for token in ("Uninstall program only, keep data", "Delete everything", "/opt/weir/cores", "kernel cache", "journalctl"):
            self.assertIn(token, kept.stdout)

        self.install_log.unlink()
        purged = self.run_script("uninstall", tty="2\n2\n")
        self.assertEqual(purged.returncode, 0, purged.stderr)
        self.assertEqual(self.install_log.read_text(encoding="utf-8").split(), ["uninstall", "--purge"])
        self.assertIn("kernel cache", purged.stdout.lower())

if __name__ == "__main__":
    unittest.main()
