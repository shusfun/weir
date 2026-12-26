package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/shusfun/weir/internal/selfupdate"
)

type selfUpdateOptions struct {
	apply     bool
	rollback  bool
	reinstall bool
	version   string
}

func parseSelfUpdateArgs(args []string) (selfUpdateOptions, int) {
	fs := flag.NewFlagSet("self-update", flag.ContinueOnError)
	apply := fs.Bool("apply", false, "执行中心写入的更新请求")
	version := fs.String("version", "", "更新到指定版本（不带 v）")
	rollback := fs.Bool("rollback", false, "切回本机保留的上一版本")
	reinstall := fs.Bool("reinstall", false, "允许重新安装与当前相同的正式版本")
	if err := fs.Parse(args); err != nil {
		return selfUpdateOptions{}, 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "不支持的位置参数")
		fs.Usage()
		return selfUpdateOptions{}, 2
	}
	ver := strings.TrimPrefix(strings.TrimSpace(*version), "v")
	if *apply && (*rollback || *version != "" || *reinstall) {
		fmt.Fprintln(os.Stderr, "--apply 不能与 --version / --rollback / --reinstall 同时使用")
		return selfUpdateOptions{}, 2
	}
	if !*apply {
		if *rollback && *version != "" {
			fmt.Fprintln(os.Stderr, "--rollback 与 --version 不能同时使用")
			return selfUpdateOptions{}, 2
		}
		if *rollback && *reinstall {
			fmt.Fprintln(os.Stderr, "--rollback 与 --reinstall 不能同时使用")
			return selfUpdateOptions{}, 2
		}
		if !*rollback && ver == "" {
			fs.Usage()
			return selfUpdateOptions{}, 2
		}
	}
	return selfUpdateOptions{
		apply:     *apply,
		rollback:  *rollback,
		reinstall: *reinstall,
		version:   ver,
	}, 0
}

func runSelfUpdateApply(ctx context.Context, apply func(context.Context) error, retryInterval time.Duration, logf func(string)) error {
	if apply == nil {
		return errors.New("缺少 apply 执行函数")
	}
	announced := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := apply(ctx)
		if err == nil || !errors.Is(err, selfupdate.ErrBusy) {
			return err
		}
		if !announced {
			if logf != nil {
				logf("等待另一个自更新或宿主操作释放锁...")
			}
			announced = true
		}
		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// runSelfUpdate：--apply 执行中心写入的请求（weir-update.service 调用）；
// --version X / --rollback 由 root 在终端直接发起，进度同样写进 status.json，面板里能看到。
func runSelfUpdate(args []string) int {
	opts, code := parseSelfUpdateArgs(args)
	if code != 0 {
		return code
	}
	if os.Geteuid() != 0 {
		return fatal(fmt.Errorf("需要 root"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	var err error
	if opts.apply {
		err = runSelfUpdateApply(ctx, selfupdate.Apply, 2*time.Second, func(line string) { fmt.Println(line) })
	} else {
		req := selfupdate.Request{Action: "update", Version: opts.version}
		if opts.rollback {
			req = selfupdate.Request{Action: "rollback"}
		}
		err = selfupdate.RunDirect(ctx, req, selfupdate.DirectOptions{
			AllowSameVersion: opts.reinstall,
			OnLog:            func(line string) { fmt.Println(line) },
		})
	}
	if err != nil {
		return fatal(err)
	}
	if st, ok := selfupdate.ReadStatus(); ok {
		fmt.Printf("%s：%s → %s，%s\n", st.Action, st.From, st.Version, st.State)
	}
	return 0
}
