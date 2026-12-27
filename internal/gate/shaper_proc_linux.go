//go:build linux

package gate

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
)

// shaperCredential 让准入器以 account（weir-gate）身份运行：它只监听 1024 以上的回环端口，
// 不保留任何能力。辅助程序以 root 运行时强制降权，查不到账号就拒绝启动，绝不以 root 跑数据面；
// 非 root（开发与测试）时沿用当前身份。辅助程序退出时由它关闭子进程；异常退出时 systemd 按 cgroup 一并结束。
func shaperCredential(cmd *exec.Cmd, account string) error {
	if os.Geteuid() != 0 {
		log.Printf("exit shaper runs as the current non-root uid %d", os.Geteuid())
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return nil
	}
	if account == "" {
		return fmt.Errorf("refusing to run the exit shaper as root: no service account configured")
	}
	u, err := user.Lookup(account)
	if err != nil {
		return fmt.Errorf("refusing to run the exit shaper as root: account %q not found: %w", account, err)
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return fmt.Errorf("account %q has invalid uid %q", account, u.Uid)
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return fmt.Errorf("account %q has invalid gid %q", account, u.Gid)
	}
	if uid == 0 {
		return fmt.Errorf("refusing to run the exit shaper as root: account %q is uid 0", account)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)},
		Setpgid:    true,
	}
	return nil
}
