package center

import (
	"context"
	"sort"
	"strings"
)

// auditLabels 是审计操作的中文名；没有登记的操作显示原始编码，不猜。
var auditLabels = map[string]string{
	"domain.ignore":             "修改国内域名候选",
	"exit.credentials.reveal":   "查看代理凭据",
	"subscription.profile.test": "实测订阅组节点",
	"gate.config.apply":         "VPS 配置应用结果",
	"asset.relay.open":          "开始文件兜底中转", "asset.relay.close": "关闭文件兜底中转",
	"asset.distribute":      "中心文件兜底分发",
	"defense.laya.discover": "发现已有 Laya", "defense.laya.attach": "确认接入已有 Laya",
	"laya.host.confirm": "确认中心 Laya 托管", "laya.host.result": "中心 Laya 托管结果",
	"laya.host.interrupted": "中心 Laya 托管结果未知",
	"account.plan":          "保存套餐", "account.code.issue": "生成账户码", "account.code.revoke": "撤销账户码", "account.code.redeem": "兑换套餐",
	"account.grant.sync": "同步套餐授权", "security.access-code-guessing": "用码校验拒绝",
	"account.policy.apply": "启用账户策略", "account.policy.draft": "预演账户策略",
	"diagnostic.export": "导出诊断包", "worker.timeline": "读取 VPS 环节记录", "worker.cancel": "取消 VPS 任务",
	"observation.analyze":  "分析所选观测",
	"observation.classify": "观察点判断", "observation.dispatch": "观察点调用 dsh",
	"ai.apply": "确认 dsh 草稿", "ai.discard": "放弃 dsh 草稿", "ai.draft": "dsh 提交草稿", "ai.withdraw": "dsh 撤回草稿", "ai.provider.delete": "删除旧模型配置",
	"audit.export":     "导出审计记录",
	"api_token.create": "新建 API 令牌", "api_token.delete": "删除 API 令牌",
	"auth.email": "修改邮箱", "auth.login": "登录", "auth.passkey.delete": "删除通行密钥", "auth.passkey.enroll": "添加通行密钥", "auth.password.change": "修改密码",
	"auth.register": "注册", "auth.reset": "重置密码", "auth.session.revoke": "退出登录会话", "auth.totp.disable": "关闭二次验证", "auth.totp.enroll": "开启二次验证",
	"backup.import": "导入备份", "backup.webdav": "修改 WebDAV 备份设置", "backup.webdav.restore": "从 WebDAV 恢复", "backup.webdav.run": "执行 WebDAV 备份",
	"cert.create": "添加证书", "cert.delete": "删除证书", "cert.renew": "续签证书", "certs.settings": "修改节点证书设置",
	"chain.create": "新建链式代理", "chain.delete": "删除链式代理", "chain.update": "修改链式代理",
	"client.device.diagnose": "下发客户端诊断", "client.device.pair": "配对客户端设备", "client.device.revoke": "撤销客户端设备",
	"defense.analyze": "分析安全事件", "defense.block": "封禁来源", "defense.dismiss": "忽略安全事件", "defense.laya": "修改 Laya 设置", "defense.laya.delete": "删除 Laya 设置", "defense.laya.test": "测试 Laya", "defense.unblock": "解除封禁",
	"driver.restore": "恢复驱动", "driver.rollback": "回退驱动", "driver.save": "保存驱动",
	"dsh.fetch": "下载 dsh", "dsh.open": "打开 dsh", "dsh.probe": "dsh 实测", "dsh.remove": "删除 dsh 版本", "dsh.restart": "重启 dsh", "dsh.settings": "修改 dsh 设置", "dsh.version": "切换 dsh 版本",
	"gate.invite": "生成 VPS 安装命令", "gate.kernel.restart": "重启内核", "gate.pair": "VPS 接入", "gate.panel.discover": "检测面板", "gate.panel.remove": "移除面板授权", "gate.panel.set": "设置面板授权",
	"gate.revoke": "撤销 VPS", "gate.delete": "删除 VPS", "gate.ssh_install": "SSH 安装 VPS", "gate.update": "修改 VPS", "guestbook.config": "修改留言板设置",
	"gate.restart_window.apply_now": "立即生效待重启变更", "gate.restart_window.settings": "修改重启等待窗口设置",
	"gate.state_corrupt.ack": "清除 VPS 状态损坏提示",
	"job.cancel":             "取消任务", "kernel.defaults": "修改默认内核版本", "kernel.fetch": "下载内核", "kernel.remove": "删除内核版本",
	"link.create": "新建订阅链接", "link.delete": "删除订阅链接", "link.rotate": "更换订阅地址", "link.update": "修改订阅链接",
	"node.create": "新建节点", "node.delete": "删除节点", "node.update": "修改节点", "node.test": "实测节点",
	"node.concurrency_probe": "并发压测节点", "node.batch_probe": "批量实测节点",
	"node.reach":  "自动可达性检查",
	"exit.delete": "删除出口", "exit.save": "保存出口", "exit.probe": "实测出口", "exit.concurrency_probe": "并发压测出口", "exit.batch_probe": "批量实测出口", "exit.candidate": "验证候选出口", "exit.retry": "重试候选出口", "exit.discard": "放弃候选出口", "page.delete": "删除公开页面", "page.save": "保存公开页面",
	"proxy.type_exit": "给类型加出口", "proxy.type_exit_delete": "去掉类型出口", "proxy.update": "修改代理设置", "proxy.custom_rules": "修改自定义清单",
	"proxy.group.post": "新建我的分组", "proxy.group.put": "修改我的分组", "proxy.group.delete": "删除我的分组", "proxy.denied": "拒绝越权访问代理设置", "proxy.migration.ack": "确认分流目标迁移",
	"route.delete": "删除分流规则", "route.reorder": "重排分流规则", "route.save": "保存分流规则",
	"settings.announcement": "修改全局公告", "settings.logo": "修改 Logo", "settings.notify": "修改通知设置", "settings.security": "修改安全设置", "settings.smtp": "修改邮件设置", "settings.turnstile": "修改人机验证密钥",
	"subscription.nodes.import": "导入手动节点", "subscription.profile.delete": "删除订阅组", "subscription.profile.grants": "分配订阅组", "subscription.user.groups": "调整用户的订阅组", "subscription.profile.save": "保存订阅组",
	"subscription.profile.share": "分享订阅组", "subscription.profile.unshare": "取消分享订阅组", "subscription.settings": "修改订阅默认设置", "subscription.snapshot.cancel": "取消订阅快照覆盖", "subscription.snapshot.restore": "回退订阅快照", "subscription.source.delete": "删除订阅源", "subscription.source.save": "保存订阅源",
	"system.install": "安装系统", "system.rollback": "回退版本", "system.update": "更新版本",
	"user.create": "新建用户", "user.delete": "删除用户", "user.reset_usage": "清零用量", "user.update": "修改用户", "user.admin.migrate": "迁移管理员账户",
	"config.revision":                  "变更 VPS 配置版本",
	"ai.profile.apply":                 "启用 AI 配置档案",
	"ai.profile.draft":                 "预演 AI 配置档案",
	"announcement.read":                "确认已读公告",
	"auth.session.revoke-others":       "退出其他登录会话",
	"backup.preview":                   "预览备份内容",
	"browser.test.configure":           "配置浏览器实测",
	"browser.test.create":              "新建浏览器实测",
	"center.local_gate.enable":         "启用本机 VPS",
	"center.origin.set":                "设置中心公共地址",
	"center.origin.change":             "修改中心公共地址",
	"center.gate_origin.set":           "设置 VPS 专用中心地址",
	"center.gate_origin.change":        "修改 VPS 专用中心地址",
	"center.gate_origin.clear":         "清除 VPS 专用中心地址",
	"cf.center.config":                 "修改 Cloudflare 中心接入设置",
	"cf.center.check":                  "检查 Cloudflare 中心接入权限",
	"cf.center.proxy.on":               "中心主机名开启 Cloudflare 代理",
	"cf.center.proxy.off":              "中心主机名关闭 Cloudflare 代理",
	"cf.center.waf.install":            "安装订阅路由 WAF 跳过规则",
	"cf.center.waf.uninstall":          "卸载订阅路由 WAF 跳过规则",
	"client_geo.rejected":              "拒绝客户端归属上报",
	"cloudflare.migrate":               "迁移 Cloudflare 记录",
	"defense.auto.apply":               "自动临时收紧",
	"defense.auto.revoke":              "撤销自动临时收紧",
	"defense.policy.apply":             "启用防护策略",
	"defense.promote":                  "升级防护规则",
	"defense.tighten.confirm":          "确认临时收紧",
	"driver.enable":                    "启用驱动",
	"driver.disable":                   "停用驱动",
	"dsh.cf-dns":                       "dsh 修改 Cloudflare DNS",
	"edge_candidate.create":            "添加优选 IP 候选",
	"edge_candidate.update":            "修改优选 IP 候选",
	"edge_candidate.delete":            "删除优选 IP 候选",
	"edge_candidate.import":            "导入优选 IP 候选",
	"edge_candidate.transition":        "流转优选 IP 候选状态",
	"edge_feed.create":                 "新建优选 IP 源",
	"edge_feed.update":                 "修改优选 IP 源",
	"edge_feed.delete":                 "删除优选 IP 源",
	"edge_feed.sync":                   "同步优选 IP 源",
	"edge_pool.create":                 "新建 CF 优选池",
	"edge_pool.update":                 "修改 CF 优选池",
	"edge_pool.delete":                 "删除 CF 优选池",
	"edge_pool.no_spare_alert":         "优选池备用耗尽告警",
	"edge_pool.no_spare_recovered":     "优选池备用恢复",
	"exit.renew":                       "续费出口",
	"gate.address.initialize":          "初始化 VPS 连接地址",
	"gate.archive.purge":               "清理 VPS 归档",
	"gate.cf-dns":                      "修改 VPS Cloudflare DNS",
	"gate.renew":                       "续费 VPS",
	"gate.traffic.configure":           "配置 VPS 流量重置",
	"guestbook.delete":                 "删除留言",
	"guestbook.publish":                "公开留言",
	"guestbook.hide":                   "隐藏留言",
	"guestbook.status":                 "审核留言状态",
	"guestbook.reply":                  "回复留言",
	"laya.prepare":                     "准备托管 Laya",
	"node.authorize":                   "授权节点访问",
	"node.authorize_users":             "批量授权节点用户",
	"node.catalog.select":              "选择节点目录项",
	"node.probe_rotate":                "轮换节点实测凭据",
	"node.retest":                      "重测节点",
	"notice.dismiss":                   "忽略通知",
	"notice.undismiss":                 "恢复通知",
	"ops.auto":                         "自动运维处理",
	"page.status_token.rotate":         "更换状态页令牌",
	"proxy.group.inherit":              "同步分组继承",
	"proxy.mode":                       "切换用户代理清单模式",
	"gate.optimize_network":            "一键调优 VPS 网络",
	"gate.benchmark":                   "VPS 基准体检",
	"exit.purity":                      "检测出口纯净度",
	"scenario.apply":                   "一键场景编排",
	"proxy.group.prune":                "清理失效分组成员",
	"proxy.uot.receiver-applied":       "应用 UOT 接收配置",
	"rollout.gate.mode":                "切换 VPS 发布模式",
	"rollout.gate.start":               "开始 VPS 灰度发布",
	"rollout.gate.pause":               "暂停 VPS 灰度发布",
	"rollout.gate.resume":              "恢复 VPS 灰度发布",
	"rollout.gate.abort":               "中止 VPS 灰度发布",
	"rollout.kernel.start":             "开始内核灰度发布",
	"rollout.kernel.pause":             "暂停内核灰度发布",
	"rollout.kernel.resume":            "恢复内核灰度发布",
	"rollout.kernel.abort":             "中止内核灰度发布",
	"security.disposable-email":        "拒绝一次性邮箱",
	"security.email-send-limit":        "触发邮件发送限流",
	"security.gate-pair-rejected":      "拒绝 VPS 配对",
	"security.gate-pair-role-mismatch": "VPS 配对角色不匹配",
	"security.rate-limit":              "触发请求限流",
	"security.repeated-login-failure":  "多次登录失败",
	"security.tg-callback-invalid":     "无效 Telegram 回调",
	"security.tg-callback-rejected":    "拒绝 Telegram 回调",
	"settings.ai-cost-policy":          "修改 AI 成本策略",
	"settings.ai-optimization":         "修改 AI 优化设置",
	"settings.brand":                   "修改站点品牌设置",
	"settings.client-catalog":          "修改客户端目录",
	"settings.cloudflare":              "修改 Cloudflare 设置",
	"settings.cloudflare.origin_rules": "修改 Cloudflare 回源规则",
	"settings.cloudflare.record":       "删除 Cloudflare 记录",
	"settings.force_disconnect":        "修改强制断开设置",
	"settings.github-sources":          "修改 GitHub 源设置",
	"settings.retention":               "修改数据保留策略",
	"traffic_leak.dismiss":             "忽略流量异常",
	"traffic_leak.dismiss_batch":       "批量忽略流量异常",
	"worker.policy.apply":              "启用 VPS 任务策略",
	"worker.projection.dead_letter":    "VPS 任务投影死信",
	"auto_optimize.settings":           "修改自优化设置",
	"auto_optimize.shadow":             "自优化影子记录",
	"auto_optimize.apply":              "自优化自动执行",
	"auto_optimize.rollback":           "自优化复测回退",
	"auto_optimize.blocked":            "自优化被护栏拦下",
	"auto_optimize.revoke":             "撤销自优化执行",
	"auto_optimize.unadopt":            "撤回自优化采纳的候选",
	"auto_optimize.circuit_open":       "自优化熔断",
	"auto_optimize.circuit_reset":      "复位自优化熔断",
	"auto_optimize.replenish_check":    "池补位检查",
}

func auditActionLabel(code string) string {
	if v, ok := auditLabels[code]; ok {
		return v
	}
	return code
}

func auditActionsMatching(q string) []string {
	var out []string
	for code, label := range auditLabels {
		if strings.Contains(label, q) {
			out = append(out, code)
		}
	}
	sort.Strings(out)
	return out
}

// auditActorName 是操作者的邮箱；账户已删除时写明。actors 是这一页的缓存。
func (s *Server) auditActorName(ctx context.Context, id int, actors map[int]string) string {
	if id == 0 {
		return ""
	}
	if v, ok := actors[id]; ok {
		return v
	}
	name := "账户 #" + itoa(id) + "（已删除）"
	if u, err := s.Store.Ent.User.Get(ctx, id); err == nil {
		name = firstNonEmpty(u.Email, u.Name)
	}
	actors[id] = name
	return name
}

var auditObjectNames = map[string]string{"gate": "VPS", "node": "节点", "user": "用户", "link": "链接", "chain": "链式代理", "driver": "驱动", "kernel": "内核版本",
	"source": "订阅源", "profile": "订阅组", "page": "公开页面", "cert": "证书", "audit": "审计记录", "exit": "出口", "route": "分流规则", "proxy_group": "我的分组", "account_plan": "套餐", "access_code": "账户码", "client_device": "客户端设备"}

// auditTargetName 把「类型:编号」换成对象名称；对象已删除或不是这种格式时说明 / 原样返回。
func (s *Server) auditTargetName(ctx context.Context, target string) string {
	typ, key, ok := strings.Cut(target, ":")
	label, known := auditObjectNames[typ]
	if !ok || !known {
		return target
	}
	if ref, found, err := s.resolveObject(ctx, typ, key); err != nil {
		return label + " #" + key + "（暂时无法查询）"
	} else if found && ref.Name != "" {
		return label + " " + ref.Name
	}
	return label + " #" + key + "（已删除或不可查）"
}
