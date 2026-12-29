package center

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/kerneldriver"
)

// 驱动管理：列表、详情与历史、保存（新增或覆盖内置）、停用、恢复内置、退回。每次保存新增一个版本。
// 保存前检查：严格解析与展开 → 为每个方案生成样例配置并用对应版本内核检查 → 改的是在用驱动时在一台 VPS 上实测。
// 规则见 design.html「版本与驱动管理」。

func (s *Server) driverRoutes(admin *gin.RouterGroup) {
	admin.GET("/drivers", s.listDrivers)
	admin.GET("/drivers/:name", s.getDriver)
	admin.POST("/drivers/check", s.checkDriverHandler)
	admin.PUT("/drivers/:name", s.saveDriverHandler)
	admin.POST("/drivers/:name/disable", s.toggleDriver(true))
	admin.POST("/drivers/:name/enable", s.toggleDriver(false))
	admin.POST("/drivers/:name/restore", s.restoreDriver)
	admin.POST("/drivers/:name/rollback", s.rollbackDriver)
}

// driverUse 是用到某驱动的内核版本与 VPS。
type driverUse struct {
	Versions []string  `json:"versions"`
	Gates    []string  `json:"gates"`
	GateRefs []gateRef `json:"gate_refs"`
}

func (s *Server) driverUsage(ctx context.Context, d kernels.Drivers) map[string]driverUse {
	out := map[string]driverUse{}
	pick := func(kernel, version string) string {
		if drv, _, err := d.Select(kernel, version); err == nil {
			return drv.Name
		}
		return ""
	}
	catalogFailed := false
	for _, kernel := range kernelconf.Kernels {
		versions, err := s.kernelVersions(ctx, kernel)
		if err != nil {
			catalogFailed = true
			s.tasks.note("kernel-catalog", err)
			continue
		}
		for _, v := range versions {
			if n := pick(kernel, v); n != "" {
				u := out[n]
				u.Versions = append(u.Versions, v)
				out[n] = u
			}
		}
	}
	if !catalogFailed {
		s.tasks.note("kernel-catalog", nil)
	}
	gates, _ := s.Store.Ent.Gate.Query().All(ctx)
	for _, g := range gates {
		for kernel, v := range g.KernelsRunning {
			if n := pick(kernel, v); n != "" {
				u := out[n]
				u.Gates = append(u.Gates, g.Name)
				u.GateRefs = append(u.GateRefs, gateRef{g.ID, g.Name})
				out[n] = u
			}
		}
	}
	return out
}

func (s *Server) listDrivers(c *gin.Context) {
	ctx := c.Request.Context()
	d, err := s.drivers(ctx)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	usage := s.driverUsage(ctx, d)
	list := d.List()
	items := make([]gin.H, 0, len(list))
	for _, e := range list {
		u := usage[e.Name]
		items = append(items, gin.H{"name": e.Name, "kernel": e.Kernel, "min_version": e.MinVersion, "max_version": e.MaxVersion, "extends": e.Extends,
			"source": e.Source, "disabled": e.Disabled, "error": e.Error, "versions": nonNil(u.Versions), "gates": nonNil(u.Gates), "gate_refs": nonNilRefs(u.GateRefs)})
	}
	c.JSON(200, gin.H{"drivers": items})
}

func nonNilRefs(s []gateRef) []gateRef {
	if s == nil {
		return []gateRef{}
	}
	return s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// driverHistory 是某名称的保存记录（新到旧）。
func (s *Server) driverHistory(ctx context.Context, name string) ([]*ent.KernelDriver, error) {
	return s.Store.Ent.KernelDriver.Query().Where(kerneldriver.NameEQ(name)).Order(ent.Desc(kerneldriver.FieldRevision)).Limit(50).All(ctx)
}

func (s *Server) getDriver(c *gin.Context) {
	ctx := c.Request.Context()
	name := c.Param("name")
	d, err := s.drivers(ctx)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	var entry *kernels.Entry
	for _, e := range d.List() {
		if e.Name == name {
			e := e
			entry = &e
		}
	}
	if entry == nil {
		failure(c, 404, "driver_not_found")
		return
	}
	_, full, rerr := d.Resolve(name)
	rows, _ := s.driverHistory(ctx, name)
	history := []gin.H{}
	for i, r := range rows {
		prev := ""
		if i+1 < len(rows) {
			prev = rows[i+1].Text
		} else if b, ok := kernels.Builtin()[name]; ok {
			prev = b
		}
		cur := r.Text
		if cur == "" {
			cur = kernels.Builtin()[name]
		}
		history = append(history, gin.H{"revision": r.Revision, "disabled": r.Disabled, "note": r.Note, "source": r.Source, "at": r.CreatedAt,
			"restored": r.Text == "", "diff": diffLines(prev, cur)})
	}
	out := gin.H{"driver": entry, "resolved": full, "history": history, "builtin": kernels.Builtin()[name]}
	if rerr != nil {
		out["resolve_error"] = rerr.Error()
	}
	out["usage"] = s.driverUsage(ctx, d)[name]
	c.JSON(200, out)
}

// DriverCheck 是保存前检查的结果。State：passed / failed / unknown（中心没有这个内核或不是 Linux，只做了生成检查）。
type DriverCheck struct {
	Name    string           `json:"name"`
	Kernel  string           `json:"kernel"`
	State   string           `json:"state"`
	Error   string           `json:"error,omitempty"`
	Version string           `json:"version,omitempty"` // 检查用的内核版本
	Samples []DriverSample   `json:"samples"`
	Live    *DriverLiveCheck `json:"live,omitempty"`
	Diff    []diffLine       `json:"diff,omitempty"`
}

// DriverSample 是一个方案的样例检查。
type DriverSample struct {
	Preset string `json:"preset"`
	State  string `json:"state"`
	Log    string `json:"log,omitempty"`
}

// DriverLiveCheck 是在 VPS 上的实测：改的是在用驱动时，找一台运行着它覆盖的内核版本、有启用节点的 VPS。
type DriverLiveCheck struct {
	State string `json:"state"` // passed / failed / skipped
	Gate  string `json:"gate,omitempty"`
	Node  string `json:"node,omitempty"`
	Error string `json:"error,omitempty"`
}

func (s *Server) checkDriverHandler(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
		Text string `json:"text"`
		Live bool   `json:"live"`
	}
	if !bind(c, &req) {
		return
	}
	check, err := s.checkDriver(c.Request.Context(), req.Name, req.Text, req.Live)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"check": check})
}

// saveDriverVersion 新增一个保存版本并让 Gate 重新编译配置。
func (s *Server) saveDriverVersion(ctx context.Context, name, kernel, text string, disabled bool, note, source string, actor int) (int, error) {
	if len(text) > 256<<10 {
		return 0, errors.New("驱动太大")
	}
	rev := 1
	if last, err := s.Store.Ent.KernelDriver.Query().Where(kerneldriver.NameEQ(name)).Order(ent.Desc(kerneldriver.FieldRevision)).First(ctx); err == nil {
		rev = last.Revision + 1
	}
	_, err := s.Store.Ent.KernelDriver.Create().SetName(name).SetKernel(kernel).SetRevision(rev).SetText(text).SetDisabled(disabled).
		SetNote(trimTo(note, 500)).SetSource(source).SetActor(actor).Save(ctx)
	if err != nil {
		return 0, err
	}
	s.dropDriverCache()
	if ids, err := s.Store.Ent.Gate.Query().IDs(ctx); err == nil {
		_ = s.bumpGates(ctx, ids)
	}
	return rev, nil
}

func (s *Server) saveDriverHandler(c *gin.Context) {
	var req struct {
		Text string `json:"text"`
		Note string `json:"note"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	name := c.Param("name")
	if got := kernelconf.RawField(req.Text, "name"); got != name {
		failDetail(c, 400, "driver_invalid", fmt.Sprintf("驱动里写的名称是 %q，与 %s 不一致", got, name), nil)
		return
	}
	inUse, err := s.driverInUse(ctx, name)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	check, err := s.checkDriver(ctx, name, req.Text, inUse)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	if check.State == "failed" {
		c.AbortWithStatusJSON(422, gin.H{"error": gin.H{"code": "driver_check_failed", "message": check.Error}, "check": check})
		return
	}
	rev, err := s.saveDriverVersion(ctx, name, check.Kernel, req.Text, false, req.Note, "admin", c.GetInt("user_id"))
	if err != nil {
		failDetail(c, 500, "save_failed", err.Error(), nil)
		return
	}
	s.audit(c, "driver.save", fmt.Sprintf("%s #%d", name, rev), "ok")
	c.JSON(200, gin.H{"revision": rev, "check": check})
}

// driverInUse：有已下载的内核版本或运行中的 VPS 用到它。
func (s *Server) driverInUse(ctx context.Context, name string) (bool, error) {
	drvSet, err := s.drivers(ctx)
	if err != nil {
		return false, err
	}
	u := s.driverUsage(ctx, drvSet)[name]
	return len(u.Versions)+len(u.Gates) > 0, nil
}

func (s *Server) toggleDriver(disable bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		name := c.Param("name")
		d, err := s.drivers(ctx)
		if err != nil {
			failInternal(c, 503, "drivers_unavailable", err)
			return
		}
		text, ok := d.Saved[name]
		if _, builtin := kernels.Builtin()[name]; !ok && !builtin {
			failure(c, 404, "driver_not_found")
			return
		}
		kernel := ""
		if drv, _, err := d.Resolve(name); err == nil {
			kernel = drv.Kernel
		}
		if disable && len(s.driverUsage(ctx, d)[name].Gates) > 0 {
			failDetail(c, 409, "driver_in_use", "仍有 VPS 正在用这个驱动，先换内核版本或改用其他驱动", nil)
			return
		}
		rev, err := s.saveDriverVersion(ctx, name, kernel, text.Text, disable, "", "admin", c.GetInt("user_id"))
		if err != nil {
			failInternal(c, 500, "save_failed", err)
			return
		}
		action := "driver.enable"
		if disable {
			action = "driver.disable"
		}
		s.audit(c, action, fmt.Sprintf("%s #%d", name, rev), "ok")
		c.JSON(200, gin.H{"revision": rev})
	}
}

// restoreDriver 恢复内置版本（只对内置驱动）。
func (s *Server) restoreDriver(c *gin.Context) {
	ctx := c.Request.Context()
	name := c.Param("name")
	if _, ok := kernels.Builtin()[name]; !ok {
		failDetail(c, 404, "driver_not_builtin", "这不是内置驱动，没有可以恢复的内置版本", nil)
		return
	}
	drv, _, err := kernels.Drivers{}.Resolve(name)
	if err != nil {
		failDetail(c, 500, "driver_invalid", err.Error(), nil)
		return
	}
	rev, err := s.saveDriverVersion(ctx, name, drv.Kernel, "", false, "恢复内置", "admin", c.GetInt("user_id"))
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "driver.restore", fmt.Sprintf("%s #%d", name, rev), "ok")
	c.JSON(200, gin.H{"revision": rev})
}

// rollbackDriver 把某个历史版本的原文作为新版本保存（同样先检查）。
func (s *Server) rollbackDriver(c *gin.Context) {
	var req struct {
		Revision int `json:"revision"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	name := c.Param("name")
	row, err := s.Store.Ent.KernelDriver.Query().Where(kerneldriver.NameEQ(name), kerneldriver.RevisionEQ(req.Revision)).Only(ctx)
	if err != nil {
		failure(c, 404, "revision_not_found")
		return
	}
	text := row.Text
	if text == "" {
		text = kernels.Builtin()[name]
	}
	inUse, err := s.driverInUse(ctx, name)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	check, err := s.checkDriver(ctx, name, text, inUse)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	if check.State == "failed" {
		c.AbortWithStatusJSON(422, gin.H{"error": gin.H{"code": "driver_check_failed", "message": check.Error}, "check": check})
		return
	}
	rev, err := s.saveDriverVersion(ctx, name, check.Kernel, row.Text, row.Disabled, fmt.Sprintf("退回到 #%d", req.Revision), "admin", c.GetInt("user_id"))
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "driver.rollback", fmt.Sprintf("%s #%d → #%d", name, req.Revision, rev), "ok")
	c.JSON(200, gin.H{"revision": rev, "check": check})
}

// gateOnline：90 秒内有心跳（与 VPS 列表一致）。
func gateOnline(g *ent.Gate) bool {
	return g.LastSeenAt != nil && time.Since(*g.LastSeenAt) < gateOnlineTTL
}
