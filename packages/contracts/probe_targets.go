package contracts

import (
	"errors"
	"fmt"
	"strings"
)

// 压测与连通探测的外部靶点只认这里写死的白名单：用户不能提交 URL，执行端也不跟随跨主机跳转。
const (
	ProbeCDNCloudflare = "cloudflare"
	ProbeCDNOVH        = "ovh"

	ProbeCDNCloudflareDownloadURL = "https://speed.cloudflare.com/__down?bytes=%d"
	ProbeCDNCloudflareTraceURL    = "https://www.cloudflare.com/cdn-cgi/trace"
	// OVH 测速文件固定 10 MiB，按 Range 截取前 N 字节。
	ProbeCDNOVHDownloadURL = "https://proof.ovh.net/files/10Mb.dat"
	ProbeCDNOVHFileBytes   = 10 << 20

	ProbeStageConcurrency = "concurrency"
	ProbeStageThroughput  = "throughput"
	ProbeStageBoth        = "both"

	MinThroughputBytes          = 1 << 20
	DefaultThroughputBytes      = 5 << 20
	MaxThroughputBytes          = 10 << 20
	DefaultThroughputConns      = 2
	MaxThroughputConns          = 4
	DefaultThroughputByteBudget = int64(20 << 20)
	MaxThroughputByteBudget     = int64(32 << 20)

	ThroughputStatusOK      = "ok"
	ThroughputStatusFailed  = "failed"
	ThroughputStatusSkipped = "skipped"
)

var probeCDNHosts = map[string]bool{
	"speed.cloudflare.com": true,
	"www.cloudflare.com":   true,
	"proof.ovh.net":        true,
}

// DefaultProbeCDNTargets 是吞吐段的默认靶点顺序：Cloudflare 失败时回退 OVH。
func DefaultProbeCDNTargets() []string { return []string{ProbeCDNCloudflare, ProbeCDNOVH} }

// ValidProbeCDN 判断吞吐段靶点键是否在白名单里。
func ValidProbeCDN(key string) bool { return key == ProbeCDNCloudflare || key == ProbeCDNOVH }

// AllowedProbeCDNHost 判断主机名（不含端口）是否属于压测白名单，跳转校验与执行端双拦都用它。
func AllowedProbeCDNHost(host string) bool {
	return probeCDNHosts[strings.ToLower(host)]
}

// ResolveProbeCDNTarget 把白名单键与单连接字节数换成下载地址、Range 头和主机名。
func ResolveProbeCDNTarget(key string, bytes int) (url string, rangeHeader string, host string, ok bool) {
	if bytes < 1 || bytes > MaxThroughputBytes {
		return "", "", "", false
	}
	switch key {
	case ProbeCDNCloudflare:
		return fmt.Sprintf(ProbeCDNCloudflareDownloadURL, bytes), "", "speed.cloudflare.com", true
	case ProbeCDNOVH:
		if bytes > ProbeCDNOVHFileBytes {
			return "", "", "", false
		}
		return ProbeCDNOVHDownloadURL, fmt.Sprintf("bytes=0-%d", bytes-1), "proof.ovh.net", true
	}
	return "", "", "", false
}

// ProbeStagePlan 是并发压测分段与吞吐预算的唯一解析结果；中心与执行端都经 ResolveProbeStagePlan 得到它。
type ProbeStagePlan struct {
	Stage           string
	ThroughputBytes int
	ThroughputConns int
	ByteBudget      int64
	CDNTargets      []string
}

func (p ProbeStagePlan) RunsConcurrency() bool {
	return p.Stage == ProbeStageConcurrency || p.Stage == ProbeStageBoth
}

func (p ProbeStagePlan) RunsThroughput() bool {
	return p.Stage == ProbeStageThroughput || p.Stage == ProbeStageBoth
}

// ResolveProbeStagePlan 校验并补齐分段参数：零值取默认，越界或非白名单靶点报错。
// 只跑并发段时不预留吞吐字节（ByteBudget 为 0），批量巡检据此不烧按量代理流量。
func ResolveProbeStagePlan(stage string, bytes, conns int, budget int64, cdns []string) (ProbeStagePlan, error) {
	invalid := errors.New("invalid_probe_stage_plan")
	if stage == "" {
		stage = ProbeStageBoth
	}
	if stage != ProbeStageConcurrency && stage != ProbeStageThroughput && stage != ProbeStageBoth {
		return ProbeStagePlan{}, invalid
	}
	if bytes != 0 && (bytes < MinThroughputBytes || bytes > MaxThroughputBytes) {
		return ProbeStagePlan{}, invalid
	}
	if conns < 0 || conns > MaxThroughputConns || budget < 0 || budget > MaxThroughputByteBudget || len(cdns) > 2 {
		return ProbeStagePlan{}, invalid
	}
	seen := map[string]bool{}
	for _, k := range cdns {
		if !ValidProbeCDN(k) || seen[k] {
			return ProbeStagePlan{}, invalid
		}
		seen[k] = true
	}
	p := ProbeStagePlan{Stage: stage}
	if !p.RunsThroughput() {
		return p, nil
	}
	p.ThroughputBytes, p.ThroughputConns, p.ByteBudget = bytes, conns, budget
	if p.ThroughputBytes == 0 {
		p.ThroughputBytes = DefaultThroughputBytes
	}
	if p.ThroughputConns == 0 {
		p.ThroughputConns = DefaultThroughputConns
	}
	if p.ByteBudget == 0 {
		p.ByteBudget = DefaultThroughputByteBudget
	}
	p.CDNTargets = append([]string(nil), cdns...)
	if len(p.CDNTargets) == 0 {
		p.CDNTargets = DefaultProbeCDNTargets()
	}
	return p, nil
}

// AI 连通真值探针：三家固定端点，无凭据单请求，读 4 KiB 内响应按状态码与正文分类。
const (
	AIProviderOpenAI    = "openai"
	AIProviderAnthropic = "anthropic"
	AIProviderGoogle    = "google"

	AIProbeOpenAIURL    = "https://api.openai.com/v1/models"
	AIProbeAnthropicURL = "https://api.anthropic.com/v1/models"
	AIProbeGeminiURL    = "https://generativelanguage.googleapis.com/v1beta/models?key=weir_probe"
	AIProbeMaxBodyBytes = 4096

	AIProbeReachable   = "reachable"
	AIProbeGeoBlocked  = "geo_blocked"
	AIProbeCFChallenge = "cf_challenge"
	AIProbeUnreachable = "unreachable"
	AIProbeUnknown     = "unknown"
)

// AIProbeProviders 是固定探测顺序。
func AIProbeProviders() []string {
	return []string{AIProviderOpenAI, AIProviderAnthropic, AIProviderGoogle}
}

// AIProbeURL 返回服务商的固定探测地址；非白名单服务商返回 false。
func AIProbeURL(provider string) (string, bool) {
	switch provider {
	case AIProviderOpenAI:
		return AIProbeOpenAIURL, true
	case AIProviderAnthropic:
		return AIProbeAnthropicURL, true
	case AIProviderGoogle:
		return AIProbeGeminiURL, true
	}
	return "", false
}

// ValidAIProbeStatus 校验 AI 连通状态枚举。
func ValidAIProbeStatus(s string) bool {
	switch s {
	case AIProbeReachable, AIProbeGeoBlocked, AIProbeCFChallenge, AIProbeUnreachable, AIProbeUnknown:
		return true
	}
	return false
}

// AIProbeOK 把连通状态映射为 ExitPurity 的布尔字段：未测或未知返回 nil，页面显示「未知」。
func AIProbeOK(status string) *bool {
	var v bool
	switch status {
	case AIProbeReachable:
		v = true
	case AIProbeGeoBlocked, AIProbeCFChallenge, AIProbeUnreachable:
		v = false
	default:
		return nil
	}
	return &v
}
