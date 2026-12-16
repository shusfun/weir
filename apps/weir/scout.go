package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/packages/contracts"
)

func runScout(args []string) int {
	command := "run"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	p := gate.DefaultScoutPaths()
	f := flag.NewFlagSet("scout "+command, flag.ExitOnError)
	f.StringVar(&p.Config, "config", p.Config, "scout device configuration file")
	f.StringVar(&p.Data, "data", p.Data, "scout data directory")
	center := f.String("center", "", "center origin, e.g. https://sub.example.com")
	token := f.String("token", "", "one-time pairing token")
	name := f.String("name", "", "scout device name (default: hostname)")
	caFile := f.String("ca-file", "", "optional CA certificate for a center with a private certificate")
	replace := f.Bool("replace", false, "pair: replace existing identity and reset scout state")
	domains := f.String("domains", "", "comma-separated domains for local edge discovery")
	ips := f.String("ips", "", "comma-separated candidate IPs for local edge discovery")
	targetsFile := f.String("targets-file", "", "JSON file containing contracts.EdgeMeasureTask for local measurement")
	concurrency := f.Int("concurrency", 0, "probe concurrency limit")
	timeoutMS := f.Int("timeout", 0, "per-target probe timeout in milliseconds")
	daemon := f.Bool("daemon", false, "run as a continuous scout daemon")
	_ = f.Parse(args)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	var err error
	switch command {
	case "pair":
		err = gate.PairWithRole(ctx, p, *center, *token, *name, *caFile, contracts.GateRoleScout, *replace)
	case "run":
		if *domains != "" || *ips != "" || *targetsFile != "" {
			err = runLocalScoutProbe(ctx, p, *domains, *ips, *targetsFile, *concurrency, *timeoutMS)
		} else if *daemon {
			err = runScoutAgent(ctx, p)
		} else {
			err = runScoutOnce(ctx, p)
		}
	case "agent":
		err = runScoutAgent(ctx, p)
	case "version":
		fmt.Println(buildinfo.GateVersionLine())
	default:
		err = fmt.Errorf("unknown scout command %q", command)
	}
	if err != nil {
		return fatal(err)
	}
	return 0
}

func runScoutOnce(ctx context.Context, p gate.Paths) error {
	role, err := gate.LoadRole(p.Config)
	if err != nil {
		return err
	}
	if role != contracts.GateRoleScout {
		return fmt.Errorf("device config role is %q, expected %q", role, contracts.GateRoleScout)
	}
	a, err := gate.NewAgent(p)
	if err != nil {
		return err
	}
	err = a.RunScoutOnce(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func runScoutAgent(ctx context.Context, p gate.Paths) error {
	role, err := gate.LoadRole(p.Config)
	if err != nil {
		return err
	}
	if role != contracts.GateRoleScout {
		return fmt.Errorf("device config role is %q, expected %q", role, contracts.GateRoleScout)
	}
	a, err := gate.NewAgent(p)
	if err != nil {
		return err
	}
	err = a.Run(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func runLocalScoutProbe(ctx context.Context, p gate.Paths, domainsRaw, ipsRaw, targetsFile string, concurrency, timeoutMS int) error {
	var cache *netbucket.VIndexCache
	if strings.TrimSpace(p.Data) != "" {
		cache = netbucket.OpenDir(filepath.Join(p.Data, "netbucket"))
		defer func() { _ = cache.Close() }()
	}
	opts := gate.ScoutOptions{BucketCache: cache}
	out := map[string]any{}

	domainList := splitNonEmptyCSV(domainsRaw)
	ipList := splitNonEmptyCSV(ipsRaw)
	if len(domainList) > 0 || len(ipList) > 0 {
		res, err := gate.RunEdgeDiscover(ctx, contracts.EdgeDiscoverTask{
			Domains:     domainList,
			IPs:         ipList,
			Concurrency: concurrency,
			TimeoutMS:   timeoutMS,
		}, opts)
		if err != nil {
			return err
		}
		out["discover"] = res
	}
	if strings.TrimSpace(targetsFile) != "" {
		raw, err := os.ReadFile(targetsFile)
		if err != nil {
			return err
		}
		var task contracts.EdgeMeasureTask
		if err := contracts.DecodeStrict(raw, &task, contracts.MaxTaskPayload); err != nil {
			return err
		}
		if concurrency > 0 && task.Concurrency == 0 {
			task.Concurrency = concurrency
		}
		if timeoutMS > 0 && task.TimeoutMS == 0 {
			task.TimeoutMS = timeoutMS
		}
		res, err := gate.RunEdgeMeasure(ctx, task, opts)
		if err != nil {
			return err
		}
		out["measure"] = res
	}
	if len(out) == 0 {
		return errors.New("no probe targets specified")
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func splitNonEmptyCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
