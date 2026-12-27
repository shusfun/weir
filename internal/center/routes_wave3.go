package center

import "github.com/gin-gonic/gin"

// mountWave3Routes 挂载宿主网络体检调优、基准体检、晚高峰对比、场景编排与单用户代理模式的管理接口。
func (s *Server) mountWave3Routes(admin *gin.RouterGroup) {
	admin.POST("/gates/:id/optimize-network", s.optimizeGateNetwork)
	admin.POST("/gates/:id/benchmark", s.runGateBenchmark)
	admin.GET("/gates/:id/benchmark", s.getGateBenchmark)
	admin.GET("/gates/:id/peak-compare", s.getPeakCompare)
	admin.POST("/exits/:eid/purity", s.probeExitPurity)
	admin.GET("/scenario/advisor", s.getScenarioAdvisor)
	admin.POST("/scenario/apply", s.applyScenario)
	admin.PUT("/users/:uid/proxy-mode", s.setUserProxyMode)
}
