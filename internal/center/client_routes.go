package center

import "github.com/gin-gonic/gin"

func (s *Server) clientRoutes(r *gin.Engine, auth *gin.RouterGroup) {
	pub := r.Group("/api/v1/client")
	pub.POST("/pair", s.clientPair)
	device := r.Group("/api/v1/client", s.clientDeviceAuth)
	s.clientConfigRoutes(device)          // BE2：hello、events
	s.clientTelemetryRoutes(device, auth) // BE3：telemetry、quality
	s.clientDiagnoseRoutes(device, auth)  // BE3
	auth.POST("/me/client-devices/pair-codes", s.createClientPairCode)
	auth.GET("/me/client-devices", s.listClientDevices)
	auth.GET("/me/client-devices/:id", s.getClientDevice)
	auth.DELETE("/me/client-devices/:id", s.revokeClientDevice)
}
