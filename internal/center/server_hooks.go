package center

import (
	"context"
	"net"
	"runtime"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"github.com/shusfun/weir/internal/acme"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	defaultActionInline                    = 2 * time.Second
	defaultCFMigratePace                   = 1500 * time.Millisecond
	defaultCFAPIRetryBaseDelay             = 250 * time.Millisecond
	defaultDistributionRetryAfterMin       = 5
	defaultDistributionRetryAfterMax       = 10
	defaultEdgeRouteApplyWaitTimeout       = 25 * time.Second
	defaultEdgeRouteApplyPollInterval      = 200 * time.Millisecond
	defaultEdgeCandidateProbeCooldown      = 30 * time.Second
	defaultExitCenterProbeTTL              = 2 * time.Minute
	defaultTGPollerBackoff                 = 5 * time.Second
	defaultStoreRetry                      = 5 * time.Second
	defaultCFAPIRetryMaxAttempts           = 4
	defaultCFAPIRetryMaxDelay              = 4 * time.Second
	defaultDistributionRetryAfterSeconds   = 10
	defaultAssetPreparingRetryAfterSeconds = 5
	defaultDistributionWriteIdleTimeout    = 60 * time.Second
	defaultReleaseRetry                    = 10 * time.Minute
	defaultRelayPickup                     = 2 * time.Minute
	defaultRelayCheck                      = 10 * time.Second
	defaultUpdatePickup                    = 60 * time.Second
	defaultUpdateTimeout                   = selfupdate.OperationTimeout
	defaultTGLongPollTimeoutSeconds        = 30
)

// serverHooks 集中存放可按 Server 实例替换的外部依赖与可调参数，替代原先的包级 var。
// 零值安全：直接构造 &Server{} 的测试也会经由下方访问方法回落到生产默认值。
// 约定：测试须在启动后台任务或发起请求前注入；运行期不改写这些字段。
type serverHooks struct {
	externalProbeSupported     func() bool
	deployedNodeProbe          func(context.Context, nodeprobe.Options) (nodeprobe.Result, error)
	deployedProbeBinary        func(*Server, context.Context, string) (string, string, kernelconf.Driver, error)
	batchNodeProbe             func(context.Context, nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error)
	measureExitProxy           func(context.Context, nodeprobe.MeasureOptions) (nodeprobe.MeasureResult, error)
	runConcurrencyProbe        func(context.Context, nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error)
	runBatchSingleNodeProbe    func(context.Context, nodeprobe.Options) (nodeprobe.Result, error)
	subCheckBinary             func(*Server, context.Context, string) (string, string, error)
	subCheckRun                func(context.Context, string, string, string, []byte) ([]byte, error)
	netbucketAssetLookup       func(string) (contracts.NetbucketAsset, bool)
	lookupPublicHost           func(context.Context, string) ([]net.IP, error)
	cfLookupTXT                func(context.Context, string) ([]string, error)
	localInterfaceAddrs        func() ([]net.Addr, error)
	probeGateOrigin            func(context.Context, string) error
	sshDial                    func(context.Context, string, int) (net.Conn, error)
	advisorGateBenchmark       func(context.Context, int) (*contracts.GateBenchmark, error)
	advisorExitPurity          func(context.Context, int) (*contracts.ExitPurity, error)
	advisorPeakCompare         func(context.Context, int, int) (contracts.PeakCompare, error)
	advisorUserProxyMode       func(context.Context, int) (string, int, error)
	advisorGateTrafficForecast func(context.Context, int, time.Time) (gateTrafficForecast, error)
	advisorNow                 func() time.Time
	crossGateNodeTest          func(context.Context, int, int, JobRun) (nodeTestResult, error)
	aiRouteFindings            func(context.Context) ([]aiRouteFinding, error)
	faultHook                  func(site string) error
	clientEventsWaiting        func()
	subOverrideBeforeBackfill  func(uid int)
	autoOptimizeRevoke         func(context.Context, *gin.Context, *autoOptimizeRun) error
	autoOptimizePoolCounts     func(context.Context, time.Time, int) ([]poolGroupCount, error)
	briefPendingDrafts         func(context.Context) ([]*Draft, int, error)
	extraCaps                  []Capability // 只给测试注册额外的草稿能力；生产为空。

	passwordHashCost       int
	nonexistentAccountHash []byte

	actionInline                  time.Duration
	cfMigratePace                 time.Duration
	cfAPIRetryBaseDelay           time.Duration
	distributionRetryAfterRange   *[2]int
	edgeRouteApplyWaitTimeout     time.Duration
	edgeRouteApplyPollInterval    time.Duration
	edgeCandidateProbeCooldown    *time.Duration
	exitCenterProbeTTL            time.Duration
	tgPollerBackoff               time.Duration
	shutdownWaitTimeout           time.Duration
	autoOptimizeRevokeExecTimeout time.Duration
}

func defaultExternalProbeSupported() bool {
	return runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

func defaultDeployedProbeBinary(s *Server, ctx context.Context, kernel string) (string, string, kernelconf.Driver, error) {
	bin, version, err := defaultSubCheckBinary(s, ctx, kernel)
	if err != nil {
		return "", "", kernelconf.Driver{}, err
	}
	drvSet, err := s.drivers(ctx)
	if err != nil {
		return "", "", kernelconf.Driver{}, err
	}
	d, _, err := drvSet.Select(kernel, version)
	return bin, version, d, err
}

func defaultLookupPublicHost(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

func defaultACMEDirectory(v NodeCertSettings) string {
	if v.Staging {
		return acme.LetsEncryptStaging
	}
	return acme.LetsEncrypt
}

func defaultSSHDial(ctx context.Context, host string, port int) (net.Conn, error) {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errSSHUnresolved
	}
	for _, ip := range ips {
		if !publicAddr(ip) {
			return nil, errSSHNotPublic
		}
	}
	return (&net.Dialer{Timeout: sshDialTimeout}).DialContext(ctx, "tcp", net.JoinHostPort(ips[0].String(), strconv.Itoa(port)))
}

func (s *Server) externalProbeSupportedFn() func() bool {
	if s != nil && s.hooks.externalProbeSupported != nil {
		return s.hooks.externalProbeSupported
	}
	return defaultExternalProbeSupported
}

func (s *Server) deployedNodeProbeFn() func(context.Context, nodeprobe.Options) (nodeprobe.Result, error) {
	if s != nil && s.hooks.deployedNodeProbe != nil {
		return s.hooks.deployedNodeProbe
	}
	return nodeprobe.Run
}

func (s *Server) deployedProbeBinaryFn() func(*Server, context.Context, string) (string, string, kernelconf.Driver, error) {
	if s != nil && s.hooks.deployedProbeBinary != nil {
		return s.hooks.deployedProbeBinary
	}
	return defaultDeployedProbeBinary
}

func (s *Server) batchNodeProbeFn() func(context.Context, nodeprobe.BatchOptions) (map[string]nodeprobe.Check, error) {
	if s != nil && s.hooks.batchNodeProbe != nil {
		return s.hooks.batchNodeProbe
	}
	return nodeprobe.Batch
}

func (s *Server) measureExitProxyFn() func(context.Context, nodeprobe.MeasureOptions) (nodeprobe.MeasureResult, error) {
	if s != nil && s.hooks.measureExitProxy != nil {
		return s.hooks.measureExitProxy
	}
	return nodeprobe.Measure
}

func (s *Server) runConcurrencyProbeFn() func(context.Context, nodeprobe.ConcurrencyOptions) (contracts.ConcurrencyProbeResult, error) {
	if s != nil && s.hooks.runConcurrencyProbe != nil {
		return s.hooks.runConcurrencyProbe
	}
	return nodeprobe.RunConcurrency
}

func (s *Server) runBatchSingleNodeProbeFn() func(context.Context, nodeprobe.Options) (nodeprobe.Result, error) {
	if s != nil && s.hooks.runBatchSingleNodeProbe != nil {
		return s.hooks.runBatchSingleNodeProbe
	}
	return nodeprobe.Run
}

func (s *Server) subCheckBinaryFn() func(*Server, context.Context, string) (string, string, error) {
	if s != nil && s.hooks.subCheckBinary != nil {
		return s.hooks.subCheckBinary
	}
	return defaultSubCheckBinary
}

func (s *Server) usingDefaultSubCheckBinary() bool {
	return s == nil || s.hooks.subCheckBinary == nil
}

func (s *Server) subCheckRunFn() func(context.Context, string, string, string, []byte) ([]byte, error) {
	if s != nil && s.hooks.subCheckRun != nil {
		return s.hooks.subCheckRun
	}
	return runSubCheck
}

func (s *Server) netbucketAssetLookupFn() func(string) (contracts.NetbucketAsset, bool) {
	if s != nil && s.hooks.netbucketAssetLookup != nil {
		return s.hooks.netbucketAssetLookup
	}
	return contracts.NetbucketAssetFor
}

func (s *Server) lookupPublicHostFn() func(context.Context, string) ([]net.IP, error) {
	if s != nil && s.hooks.lookupPublicHost != nil {
		return s.hooks.lookupPublicHost
	}
	return defaultLookupPublicHost
}

func (s *Server) cfLookupTXTFn() func(context.Context, string) ([]string, error) {
	if s != nil && s.hooks.cfLookupTXT != nil {
		return s.hooks.cfLookupTXT
	}
	return net.DefaultResolver.LookupTXT
}

func (s *Server) localInterfaceAddrsFn() func() ([]net.Addr, error) {
	if s != nil && s.hooks.localInterfaceAddrs != nil {
		return s.hooks.localInterfaceAddrs
	}
	return net.InterfaceAddrs
}

func (s *Server) probeGateOriginFn() func(context.Context, string) error {
	if s != nil && s.hooks.probeGateOrigin != nil {
		return s.hooks.probeGateOrigin
	}
	return defaultProbeGateOrigin
}

func (s *Server) sshDialFn() func(context.Context, string, int) (net.Conn, error) {
	if s != nil && s.hooks.sshDial != nil {
		return s.hooks.sshDial
	}
	return defaultSSHDial
}

func (s *Server) acmeDirectoryURL(v NodeCertSettings) string {
	if s != nil {
		if fn := s.acmeDir.Load(); fn != nil && *fn != nil {
			return (*fn)(v)
		}
	}
	return defaultACMEDirectory(v)
}

func (s *Server) passwordHashCostValue() int {
	if s != nil && s.hooks.passwordHashCost > 0 {
		return s.hooks.passwordHashCost
	}
	return bcrypt.DefaultCost
}

func (s *Server) nonexistentAccountHashBytes() []byte {
	if s != nil && len(s.hooks.nonexistentAccountHash) > 0 {
		return s.hooks.nonexistentAccountHash
	}
	return defaultNonexistentAccountHash
}

func (s *Server) checkFault(site string) error {
	if s != nil && s.hooks.faultHook != nil {
		return s.hooks.faultHook(site)
	}
	return nil
}

func (s *Server) actionInlineDuration() time.Duration {
	if s != nil && s.hooks.actionInline > 0 {
		return s.hooks.actionInline
	}
	return defaultActionInline
}

func (s *Server) cfMigratePaceDuration() time.Duration {
	if s != nil && s.hooks.cfMigratePace > 0 {
		return s.hooks.cfMigratePace
	}
	return defaultCFMigratePace
}

func (s *Server) cfAPIRetryBaseDelayDuration() time.Duration {
	if s != nil && s.hooks.cfAPIRetryBaseDelay > 0 {
		return s.hooks.cfAPIRetryBaseDelay
	}
	return defaultCFAPIRetryBaseDelay
}

func (s *Server) distributionRetryAfterBounds() (int, int) {
	if s != nil && s.hooks.distributionRetryAfterRange != nil {
		return s.hooks.distributionRetryAfterRange[0], s.hooks.distributionRetryAfterRange[1]
	}
	return defaultDistributionRetryAfterMin, defaultDistributionRetryAfterMax
}

func (s *Server) edgeRouteApplyWaitTimeoutDuration() time.Duration {
	if s != nil && s.hooks.edgeRouteApplyWaitTimeout > 0 {
		return s.hooks.edgeRouteApplyWaitTimeout
	}
	return defaultEdgeRouteApplyWaitTimeout
}

func (s *Server) edgeRouteApplyPollIntervalDuration() time.Duration {
	if s != nil && s.hooks.edgeRouteApplyPollInterval > 0 {
		return s.hooks.edgeRouteApplyPollInterval
	}
	return defaultEdgeRouteApplyPollInterval
}

func (s *Server) edgeCandidateProbeCooldownDuration() time.Duration {
	if s != nil && s.hooks.edgeCandidateProbeCooldown != nil {
		return *s.hooks.edgeCandidateProbeCooldown
	}
	return defaultEdgeCandidateProbeCooldown
}

func (s *Server) exitCenterProbeTTLDuration() time.Duration {
	if s != nil && s.hooks.exitCenterProbeTTL > 0 {
		return s.hooks.exitCenterProbeTTL
	}
	return defaultExitCenterProbeTTL
}

func (s *Server) tgPollerBackoffDuration() time.Duration {
	if s != nil && s.hooks.tgPollerBackoff > 0 {
		return s.hooks.tgPollerBackoff
	}
	return defaultTGPollerBackoff
}

func (s *Server) shutdownWaitTimeoutDuration() time.Duration {
	if s != nil && s.hooks.shutdownWaitTimeout > 0 {
		return s.hooks.shutdownWaitTimeout
	}
	return 5 * time.Second
}

func (s *Server) autoOptimizeRevokeExecTimeoutDuration() time.Duration {
	if s != nil && s.hooks.autoOptimizeRevokeExecTimeout > 0 {
		return s.hooks.autoOptimizeRevokeExecTimeout
	}
	return autoOptimizeRevokeExecTimeout
}

func (s *Server) autoOptimizeRevokeFn() func(context.Context, *gin.Context, *autoOptimizeRun) error {
	if s != nil && s.hooks.autoOptimizeRevoke != nil {
		return s.hooks.autoOptimizeRevoke
	}
	return s.revokeAutoOptimizeRun
}

func (s *Server) autoOptimizePoolCountsFn() func(context.Context, time.Time, int) ([]poolGroupCount, error) {
	if s != nil && s.hooks.autoOptimizePoolCounts != nil {
		return s.hooks.autoOptimizePoolCounts
	}
	return s.poolGroupCounts
}

func (s *Server) briefPendingDraftsFn() func(context.Context) ([]*Draft, int, error) {
	if s != nil && s.hooks.briefPendingDrafts != nil {
		return s.hooks.briefPendingDrafts
	}
	return s.pendingDrafts
}

func (s *Server) advisorNowUTC() time.Time {
	if s != nil && s.hooks.advisorNow != nil {
		return s.hooks.advisorNow().UTC()
	}
	return time.Now().UTC()
}
