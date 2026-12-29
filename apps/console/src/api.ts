import { reportError } from "./lib/console-context";
import { awaitJob, type Job } from "./lib/jobs";
import { guideTraceId, guideRequest } from "./lib/guide-events";

const messages: Record<string, string> = {
 cf_permission_missing:"Cloudflare 令牌权限不足。",
 cf_ssl_mode_unsafe:"Cloudflare 的 SSL 模式需改为 Full 或 Full (strict)。",
 cf_waf_required:"先安装订阅路由的 WAF 跳过规则。",
 cf_waf_in_use:"主域名仍经 Cloudflare，先关闭主域名橙云。",
 cf_plan_limit:"Cloudflare 套餐的自定义规则数量已满。",
 cf_rule_not_owned:"该规则不是 Weir 创建的，未删除。",
 cf_test_record_active:"先关闭测试子域名橙云再改名。",
 cf_test_hostname_missing:"还没有填写测试子域名。",
 invalid_test_hostname:"测试子域名格式无效。",
 cf_center_access_active:"先关闭中心接入的橙云与 WAF 规则。",
 center_origin_missing:"中心尚未记录 HTTPS 公共地址。",
 invalid_gate_origin:"VPS 专用地址无效。",
 gate_origin_unreachable:"中心访问 VPS 专用地址失败。",
 edge_origin_forbidden:"该地址只接受经 Cloudflare 的访问。",
 laya_test_queue_timeout:"排队超时，VPS 未在测试预算内领取任务。规则防线继续运行。",
 laya_test_inference_timeout:"模型推理超时，请核对主机资源和预热时限后重试。",
 laya_test_service_unreachable:"Laya 服务不可达，请核对部署状态与推理位置。",
 laya_test_model_not_ready:"模型尚未就绪，请检查模型准备记录后重试。",
 laya_test_resources_insufficient:"Laya 报告资源不足，请检查主机可用资源。",
 laya_test_invalid_response:"Laya 返回了无效响应，请检查版本与模型状态。",
 laya_test_cancelled:"测试已取消，规则防线继续运行。",

 local_gate_unavailable:"本机执行端当前不能启用，请核对设备身份和安装状态。",
 local_gate_preflight_failed:"当前发布包校验或 systemd 预检未通过，请先修复安装环境。",
 local_gate_preview_expired:"本机执行端预检已过期或配置已变化，请重新预检。",
 local_gate_enable_failed:"本机执行端启用请求未受理，请核对宿主操作记录后重试。",
 local_gate_enable_failed_restored:"启用失败，原服务配置与角色已恢复，可重新预检后重试。",
 local_gate_enable_failed_recovery_incomplete:"启用失败且服务恢复未完成，请检查宿主操作记录与服务状态。",
 host_operation_busy:"已有宿主操作正在执行，请等待原操作结束。",
 host_preview_expired:"操作预览已过期，请重新预览确认。",
 laya_preparation_unavailable:"当前环境无法准备 Laya 部署权限，请检查安装器与宿主操作通道。",
 laya_operation_in_progress:"这台 VPS 已有 Laya 操作进行中，请等待其结束。",
 laya_deployment_changed:"VPS 离线或批准镜像版本已变化，请重新预览。",
 laya_approved_deployment_required:"尚未准备 Laya 部署权限，请通过固定宿主服务准备。",
 laya_capability_unavailable:"VPS 未声明此操作能力，请检查固定宿主服务及能力上报。",
 browser_test_host_required:"请填写证书对应的 VPS 域名或 IP。",
 browser_test_cert_required:"请选择测试证书。",
 browser_test_unavailable:"浏览器测试服务暂不可用，请检查 VPS 回执与服务配置。",
 browser_test_configuration_invalid:"测试服务配置无效，请检查证书、地址和 VPS 能力。",
 browser_test_not_found:"测试会话不存在或已清理。",
 browser_test_expired:"测试会话已失效，请重新开始。",
 browser_test_result_invalid:"测试结果无效，未保存。",
 laya_hosting_unavailable:"Laya 部署状态暂不可用，请查看原操作记录后重试。",
 laya_resources_insufficient:"主机可用内存或磁盘不足，无法部署固定模型。",
 laya_resources_unknown:"主机资源尚未采集，无法确认模型部署条件。",
 laya_docker_unavailable:"Docker 服务未就绪，请先准备部署权限。",
 laya_docker_install_failed:"Docker 安装失败，请检查软件源和主机网络后重试。",
 laya_docker_required:"这台主机需要先安装 Docker，当前系统不支持自动安装。",
 laya_use_center_hosting:"这是中心本机执行端，请在 AI 设置中部署中心 Laya。",
 webdav_configuration_changed:"WebDAV 配置已变化，请重新读取当前目录后再恢复。",
 task_record_unavailable:"任务记录暂不可用，实际结果未知，请刷新核对。",
 system_status_unavailable:"系统状态未能汇总，请重试并核对关联日志。",
 invalid_turnstile_settings:"请填写有效的 Site Key、Secret 和允许的站点域名。",
 human_verification_required:"请完成人机验证后重试。",
 human_verification_invalid:"人机验证已过期、已使用或与当前操作不符，请重新验证。",
 human_verification_unavailable:"人机验证暂不可用，请稍后重试。",
 diagnostic_selection_invalid:"请选择 1 至 20 个不同的有效条目。导出只能保留已预览的条目。",
 diagnostic_item_not_found:"所选条目已不存在，请取消它后重新预览。",
 diagnostic_preview_expired:"预览已过期或不属于当前管理员，请重新生成。",
 diagnostic_unavailable:"诊断包未生成或审计未写入，请重试并查看关联记录。",
 diagnostic_too_large:"所选证据超过大小上限，请减少条目后重试。",
 diagnostic_rate_limited:"预览生成过于频繁，请稍后再试。",
 observation_analysis_unavailable:"分析任务记录未保存，请重试并查看中心日志。",
 observation_analysis_busy:"已有所选观测的人工分析正在进行，请等待或取消该任务后重试。",
 dsh_pre_dispatch_timeout:"AI 后台分析在派发前超时，任务未送到 dsh（配额已退回），可稍后重试。",
 dsh_post_dispatch_timeout:"AI 后台分析在派发后超时，任务已送到 dsh 但最终结果未知。",
 invalid_logo:"请选择不超过 512 KiB、边长不超过 1024 像素的有效 PNG、JPEG 或 GIF 图片。",
 domain_candidate_not_found:"该域名已不在当前观测范围。", domain_rule_exists:"该用户已有此域名规则，请先核对原清单。", invalid_domain:"域名格式无效。", confirmation_required:"请明确确认这次操作。",
 custom_revision_conflict:"清单或分流设置已被其他操作更新，请核对最新列表后重试。",
 custom_entry_not_found:"这条规则已不存在，请刷新清单。",
 invalid_custom_entry:"规则格式无效，请检查类型和内容。",
 invalid_custom_bypass:"彻底绕过设置无效，请检查规则类型和走向。",
 duplicate_custom_entry:"清单里已经有相同规则，请直接修改已有条目。",
 invalid_custom_position:"规则顺序无效，请刷新清单后重试。",
 custom_rules_too_large:"清单内容最多 256 KB、最多 5000 条规则。",
 custom_check_failed:"内核配置检查未通过，仍使用上一份有效清单。",
 invalid_test_target:"请输入有效的网址、域名或 IP。",
 source_in_use:"这个来源仍被出口使用，请先切换或删除引用它的出口。",
 gate_offline:"这台 VPS 当前离线，请确认 Gate 服务在运行后重试。",
 gate_up_to_date:"这台 VPS 已经是中心的版本，不需要更新。",
 kernel_in_use:"这个内核版本仍在使用",
 kernel_not_cached:"这个版本还没下载齐",
 kernel_binary_not_elf:"这个文件不是 Linux 可执行文件，请确认下载的是 Linux 版内核",
 kernel_binary_architecture_mismatch:"内核文件的处理器架构和这台 VPS 不一致，请换成对应架构的版本",
 kernel_binary_digest_mismatch:"内核校验和不匹配",
 kernel_unavailable:"这个节点要用的内核还不能用",
 driver_missing:"这个内核版本没有适用的驱动",
 drivers_unavailable:"暂时读不到内核驱动列表，请稍后重试",
 driver_check_failed:"驱动检查未通过",
 driver_invalid:"驱动无效",
 driver_in_use:"驱动仍在使用",
 driver_not_found:"驱动不存在。",
 driver_not_builtin:"这不是内置驱动，没有可以恢复的内置版本。",
 revision_not_found:"没有这个历史版本。",
 job_not_running:"任务已经结束。",
 job_not_found:"中心重启过，这次任务的记录已不在。",
 job_committed:"已经开始写入，不能再取消，请等它结束。",
 job_cancelled:"已取消。",
 draft_applying:"这份草稿正在执行。",
 internal_error:"中心内部错误，请查看中心日志。",
 invalid_id:"编号无效。",
 self_update_unavailable:"不能在面板里更新",
 self_update_running:"已有一次更新正在进行。",
 self_update_rejected:"更新请求被拒绝",
 no_previous:"本机没有可切回的上一版本。",
 architecture_unavailable:"暂时拿不到这个架构的程序",
 release_unavailable:"暂时拿不到程序",
 distribution_busy:"中心正在向其他 VPS 分发程序或内核，请稍后重试",
 release_downloading:"中心正在后台准备程序包，请稍后重试",
 gate_not_found:"VPS 不存在或已撤销。",
 unknown_preset:"请选择一个协议方案。",
 cert_required:"这个节点需要证书。",
 cert_unavailable:"这台 VPS 暂时拿不到证书",
 draft_stale:"草稿依据的数据已被改动",
 draft_version_unavailable:"读不到草稿依据的数据版本，暂时无法确认，请稍后重试",
 draft_failed:"草稿执行失败",
 panel_failed:"1Panel 操作失败",
 invalid_edge_domain:"节点证书域名无效",
 cert_not_found:"证书不存在。",
 cert_in_use:"证书仍被节点使用，请先更换这些节点的证书。",
 invalid_certificate:"证书与私钥不匹配或格式无效。",
 reality_probe_failed:"VPS 没有找到合适的伪装目标。候选须能在这台 VPS 上用 DoH 解析，并支持 TLS 1.3 与 h2。也可手动填写。",
 invalid_reality_target:"伪装目标请填写域名，例如 www.microsoft.com。",
 no_free_port:"这台 VPS 没有可用端口。",
 port_in_use:"端口已被其他节点或程序占用。",
 invalid_port:"端口须在 1024–65535 之间。",
 invalid_node_settings:"节点参数无效，内核无法生成配置。",
 node_conflict:"节点保存冲突，请刷新后重试。",
 node_not_found:"节点不存在。",
 node_in_use:"该节点正被其他节点或用户的链式代理用作出口。",
 invalid_chain:"请完整填写链式代理出口",
 chain_self:"节点不能把自己当作出口。",
 chain_cycle:"链式代理形成了环路。",
 chain_exit_unavailable:"出口节点不可用。",
 chain_exit_unsupported:"该协议不能作为链式代理出口。",
 chain_exit_no_address:"出口节点所在 VPS 没有公网地址。",
 chain_probe_failed:"VPS 实测出口失败，请检查地址、端口和账号。",
 invalid_link:"这条节点链接不能作出口",
 exit_unsupported:"入口节点用的内核连不了这个出口",
 gate_no_public_host:"这台 VPS 还没有公网地址",
 invalid_public_host:"公网地址格式无效，请填 IP 或域名。",
 public_host_not_public:"这是本机或内网地址，外部连不上",
 public_host_unresolved:"域名解析不到，请检查拼写",
 public_host_lookup_failed:"暂时解析不了这个域名，请稍后重试",
 probe_unsupported:"这类出口不需要实测。",
 invalid_live_report:"实时上报格式不对。",
 chain_disabled:"管理员未开放链式代理。",
 link_window_order:"结束时间要晚于开始时间。",
 link_window_exceeds_plan:"生效时间不能超过套餐到期时间。",
 invalid_link_window:"时间格式无效。",
 subscription_not_started:"这条订阅还没到开始时间。",
 subscription_expired:"这条订阅已过结束时间。",
 subscription_disabled:"这条订阅或其所属账户已停用。",
 client_unavailable:"客户端设备服务暂时不可用，请稍后重试。",
 request_too_large:"请求内容过大。",
 invalid_hello:"客户端握手内容无效。",
 invalid_hours:"时间范围只能是 1 小时、6 小时、24 小时或 7 天。",
 provider_not_found:"这一组节点已不存在。",
 unknown_rule_category:"不认识的网站类别。",
 invalid_rule_target:"请选择直连或走 PROXY。",
 proxy_group_not_found:"这个分组已不存在，请重新加载。",
 invalid_group_name:"请检查分组名称，名称须唯一且不能与内置组重名。",
 invalid_group_members:"请选择 1 至 50 条已授权且启用的具体线路。",
 invalid_group_kind:"请选择有效的分组方式。",
 invalid_group_interval_seconds:"探测间隔须为 30 至 86400 秒。",
 invalid_group_tolerance_ms:"延迟容差须为 0 至 10000 毫秒的整数。",
 invalid_group_selector:"选择器出口配置无效，请至少选择一个有效出口。",
 policy_invalid:"用户的代理策略数据异常，请查看中心日志后重试。",
 proxy_revision_conflict:"代理设置已被其他操作更新，请刷新后重新保存。",
 candidate_revision_conflict:"候选任务已更新，请核对最新状态后重试。",
 candidate_closed:"候选任务已经结束。",
 invalid_refresh:"刷新间隔最短 30 分钟、最长 24 小时。",
 type_not_found:"没有这个类型的可用节点。",
 type_exit_failed:"有节点经这个出口连不通，没有保存。",
 type_exit_no_nodes:"这个类型没有可以加出口的节点。",
 type_exit_not_found:"这个类型还没有出口。",
 invalid_ssh_host:"SSH 地址无效。",
 invalid_ssh_port:"SSH 端口无效。",
 invalid_ssh_user:"SSH 用户名无效。",
 ssh_not_public:"只能连接公网地址的 VPS。",
 ssh_unresolved:"这个地址解析不到。",
 ssh_unreachable:"连不上这台 VPS 的 SSH 端口。",
 ssh_handshake_failed:"SSH 握手失败。",
 ssh_auth_required:"请填写登录密码或私钥。",
 invalid_ssh_key:"私钥格式无效。",
 ssh_key_passphrase_required:"这个私钥有密码保护，请填写私钥密码。",
 ssh_fingerprint_required:"请先核对主机指纹。",
 center_origin_required:"还没有记录中心的 HTTPS 地址，VPS 不知道连哪里：请先用域名打开控制台并确认中心地址。",
 chain_limit:"每个用户最多 10 条链式代理。",
 entry_not_allowed:"只能选择你可用的节点作为入口。",
 exit_not_allowed:"只能选择你可用的节点作为出口。",
 exit_not_public:"出口只能是公网地址。",
 link_limit:"每个用户最多 10 条订阅链接。",
 link_not_found:"链接不存在。",
 node_not_allowed:"只能选择你可用的节点。",
 chain_not_allowed:"只能选择你自己的链式代理。",
 invalid_email:"请输入有效的邮箱地址。",
 email_taken:"该邮箱已被使用。",
 weak_password:"密码至少 6 个字符，且不能超过 72 字节。",
 invalid_quota:"额度不能为负数。",
 invalid_expires_at:"到期时间无效。",
 unknown_node:"所选节点不存在。",
 admin_only_node_forbidden:"该节点已设为仅管理员可见，不能授权给普通用户。",
 admin_all_nodes:"管理员固定包含全部节点，不能只选部分节点。",
 cannot_disable_self:"不能停用自己的账户。",
 cannot_delete_self:"不能删除自己的账户。",
 user_not_found:"用户不存在。",
 sync_failed:"已保存，但凭据同步未完成，请刷新后核对。",
 subscription_not_found:"订阅链接无效或已停用。",
 ruleset_not_found:"规则集不存在。",
 invalid_format:"不支持的格式。",
 no_capable_gate:"没有可执行检查的 VPS",
 node_test_failed:"VPS 实测未通过。",
 node_test_prepare_failed:"实测准备失败",
 node_test_kernels_failed:"实测内核未就绪",
 node_test_certificates_failed:"实测证书准备失败",
 node_test_ports_failed:"实测端口分配失败",
 node_test_build_failed:"实测配置生成失败",
 node_test_files_failed:"实测临时文件创建失败",
 node_test_check_failed:"实测内核自检失败",
 node_test_start_failed:"实测内核启动失败",
 node_test_client_build_failed:"实测客户端配置生成失败",
 node_test_client_check_failed:"实测客户端自检失败",
 node_test_target_failed:"实测目标地址创建失败",
 node_test_connect_failed:"实测连接失败",
 node_test_download_failed:"实测下载失败",
 draft_not_found:"草稿不存在或已过期（1 小时）。",
 draft_not_passed:"草稿尚未通过实测，不能生效。",
 draft_changed:"节点参数在起草后被修改过，草稿已作废，请让 dsh 重新起草。",
 draft_unavailable:"暂时无法读取草稿，请重试。",
 draft_invalid:"草稿内容无效，已拒绝执行。",
 block_self:"这是你当前的来源地址，不能封禁自己。",
 block_unavailable:"暂时无法写入封禁，请重试。",
 block_not_found:"该封禁已不存在。",
 source_blocked:"你的来源地址已被封禁，请联系管理员。",
 event_not_found:"安全事件不存在。",
 gate_timeline_unavailable:"无法读取原执行 VPS 的本地环节记录：请确认它在线且支持时间线读取；任务不会改派到其他 VPS。",
 gate_timeline_invalid:"VPS 返回的环节记录无效，中心已拒绝使用。",
 events_unavailable:"暂时无法读取安全事件，请重试。",
 analysis_running:"已有一个事件正在由 dsh 分析，请稍候。",
 invalid_laya_url:"Laya 地址须为 HTTPS（本机回环地址除外），不能包含账号、查询参数或片段。",
 laya_unavailable:"Laya 服务不可用或响应无效，规则防线照常运行。",
 laya_verification_required:"请先停用并保存接入配置，测试通过后再启用 Laya 判断。",
 dsh_not_enabled:"尚未启用 dsh，请先在系统设置中填写 dsh 子域名并启用。",
 dsh_not_running:"dsh 没有在运行，请到系统设置查看状态。",
 dsh_not_installed:"该 dsh 版本尚未下载。",
 dsh_unsupported:"当前中心无法托管 dsh。",
 dsh_version_in_use:"正在使用的 dsh 版本不能删除，请先切换到其他版本。",
 dsh_backup_failed:"切换前备份 dsh 会话失败，版本保持不变。",
 dsh_fetch_unavailable:"暂时无法开始下载，请重试。",
 dsh_ticket_unavailable:"暂时无法打开 dsh，请重试。",
 invalid_dsh_domain:"dsh 子域名无效。",
 plugin_draft_invalid:"适配草稿没有通过校验。",
 plugin_smoke_failed:"带着适配后的插件试启动 dsh 失败，插件保持原样。",
 invalid_source_url:"订阅地址须为 http(s) 地址。",
 source_url_credentials:"订阅地址不能包含账号密码。",
 source_url_private:"订阅地址不能指向本机、内网或云元数据地址。",
 source_unresolvable:"订阅地址的域名无法解析。",
 public_address_unresolvable:"公网地址的域名无法解析。",
 invalid_user_agent:"User-Agent 只能包含可见 ASCII 字符，最长 256 个。",
 source_not_found:"订阅源不存在。",
 invalid_operators:"处理链无效。",
 invalid_settings:"设置无效，请检查缓存时间、更新间隔与规则等级。",
 invalid_template:"规则模板无效。",
 template_in_use:"该模板仍被默认设置或订阅组使用。",
 template_not_found:"模板不存在。",
 invalid_node_url:"请粘贴一条节点链接；订阅地址请添加为订阅源。",
 no_nodes_found:"没有识别出任何节点。",
 too_many_nodes:"一次最多 2000 个节点。",
 group_exists:"已有同名分组，不能直接合并。",
 value_too_long:"内容过长。",
 order_changed:"列表已变化，请刷新后重新排序。",
 profile_not_found:"订阅组不存在。",
 invalid_profile_settings:"订阅组设置包含无效字段。",
 invalid_profile_members:"订阅组成员无效：检查重复、循环、停用成员及三层深度限制。",
 profile_in_use:"此订阅组仍被其他组引用，请先移除引用。",
 invalid_pick:"挑选条件无效：倍率上限须在 0.01–100 之间，地区与关键词每项不超过 50 字。",
 unknown_profile:"所选订阅组不存在。",
 unknown_source:"所选订阅源不存在。",
 unknown_user:"所选用户不存在。",
 preview_failed:"预演失败，请稍后重试或直接保存",
 invalid_share_days:"有效期须为 1–365 天。",
 subscription_inactive:"订阅已停用或到期。",
 invalid_tag:"标签只能使用小写字母、数字、- 和 _，且不能使用系统保留名称。",
 unsupported_outbound_protocol:"不支持的出口类型。",
 invalid_outbound_address:"请填写有效的出口地址与端口。",
 invalid_outbound_credentials:"用户名或密码过长。",
 tag_conflict:"该 VPS 上已有同名出口。",
 outbound_not_found:"出口不存在。",
 outbound_in_use:"该出口仍被分流规则引用，请先修改这些规则。",
 unknown_outbound:"规则只能指向已启用的出口或 direct。",
 invalid_route_match:"域名或 IP 规则格式无效。",
 invalid_priority:"优先级须在 0–100000 之间。",
 route_not_found:"规则不存在。",
 invalid_page:"页面内容无效，请检查标题长度与主题。",
 invalid_page_card:"订阅卡片无效：请选择存在的订阅组与格式。",
 invalid_slug:"地址只能使用小写字母、数字与 -。",
 slug_taken:"该地址已被其他页面使用。",
 page_not_found:"页面不存在或未发布。",
 guestbook_not_found:"留言板未开启或留言不存在。",
 invalid_guestbook:"留言内容无效：昵称与正文不能为空且不能过长。",
 guestbook_changed:"留言或设置已被其他操作修改，请刷新后重试。",
 guestbook_full:"本页留言已达 5000 条。",
 guestbook_save_failed:"留言操作未完成，请重试。",
 guestbook_unavailable:"留言暂时不可用。",
 login_required:"请先登录后再留言。",
 rate_limited:"操作太频繁，请稍后再试。",
 not_a_backup:"不是有效的备份文件。",
 empty_backup:"备份里没有任何数据。",
 backup_too_large:"备份过大（最多 5000 个订阅 / 500 个订阅组 / 200 个模板）。",
 import_failed:"导入失败。",
 backup_preview_required:"请先解析备份并核对预览，再确认导入。",
 backup_preview_stale:"备份文件、当前数据或预览有效期已变化，请重新预览。",
 external_conversion_removed:"外部转换已移除；请明确改用内置转换后保存。",
 source_empty_rejected:"上游返回空结果，已保留上次的节点和更新时间。",
 catalog_grant_failed:"节点目录或授权已变化，请刷新后重新选择。",
 invalid_webdav_url:"WebDAV 地址须为 http(s) 目录地址，不能包含账号或查询参数。",
 invalid_webdav_settings:"WebDAV 设置无效：保留 1–100 份，间隔 1–720 小时。",
 webdav_failed:"WebDAV 请求失败。",
 invalid_backup_file:"备份文件名无效。",
 invalid_smtp_settings:"邮件服务设置无效。",
 smtp_failed:"邮件发送失败。",
 smtp_not_configured:"尚未配置邮件服务。",
 registration_disabled:"未开放自助注册。",
 invalid_email_code:"验证码无效或已过期。",
 email_code_cooldown:"请等待邮箱发送冷却结束后重试。",
 email_code_unavailable:"验证码服务暂不可用，请稍后重试。",
 email_rate_limited:"发信请求已达到限制，请稍后重试。",
 email_suffix_denied:"此邮箱后缀不允许注册，请使用符合站点要求的邮箱。",
 email_disposable:"不支持一次性邮箱，请使用长期使用的邮箱。",
 email_mx_missing:"邮箱域名没有可用的 MX 记录，无法接收邮件。",
 email_mx_unavailable:"邮箱域名的 DNS 查询失败，请稍后重试。",
 account_policy_unavailable:"账户策略暂不可用，请稍后重试。",
 account_policy_invalid:"账户策略无效，请检查配置字段和数值边界。",
 account_policy_changed:"账户策略已变化，请重新读取后再尝试。",
 invalid_plan_name:"请填写不超过 100 字节的套餐名称。",
 invalid_plan_grant:"套餐额度、天数或授权范围无效，请重新核对。",
 account_plan_changed:"套餐已被修改，请重新读取后再保存。",
 account_plan_unavailable:"套餐暂时无法保存，请稍后重试。",
 account_plan_not_available:"套餐不存在或已停用，请重新选择。",
 invalid_access_code_request:"请核对套餐、生成数量与码到期时间。",
 access_code_unavailable:"用码服务暂不可用，请稍后重试。",
 invalid_access_code:"码无效、已使用、已撤销或已过期。",
 access_code_not_revocable:"该码已使用或不存在，不能撤销。",
 access_code_cooldown:"用码尝试过多，请等待冷却结束后重试。",
 access_code_issuer_forbidden:"当前账户没有获授权的兑换码套餐。",
 access_code_issuer_daily_limit:"已达到今日兑换码发放上限。",
 redemption_disabled:"管理员未开放兑换入口。",
 redemption_unavailable:"兑换暂不可用，请稍后核对入账记录再重试。",
 registration_unavailable:"注册暂不可用，请稍后核对账户状态。",
 invalid_notify_settings:"通知设置无效。",
 invalid_daily_brief_time:"简报时间要写成 HH:MM。",
 notify_failed:"通知发送失败。",
 api_token_limit:"最多 20 个 API 令牌。",
 api_token_not_found:"令牌不存在。",
 invalid_api_token:"API 令牌无效或已撤销。",
 proxy_catalog_unavailable:"固定公开代理来源暂不可用，请稍后重试；现有配置不变。",
 proxy_catalog_confirmation_required:"请从当前目录选择并确认一项代理。",
 proxy_catalog_changed:"目录已变化，请重新读取后选择。",
 proxy_already_imported:"该公共代理已导入本设备，请在出站列表查看。",
 pool_order_changed:"池列表已变化或仍有任务执行，请重新核对完整列表。",
 invalid_pool_order:"池排序快照无效，请重新打开排序。",
 pool_refresh_limit:"单设备最多同时刷新 100 个池，请分批处理。",
 automatic_pool_requires_all_supported:"自动模式须选择全部可托管节点，请重新预览；仅选部分时先关闭自动同步。",
 outbound_order_changed:"出站列表或顺序已变化，请关闭后重新核对完整列表。",
 invalid_outbound_order:"排序快照无效，请重新打开手动出站排序。",
 outbound_inventory_changed:"已生效库存已变化，请刷新后重新选择。",
 invalid_outbound_probe:"请选择 1–50 个不同的已生效出口。",
 outbound_probe_pending:"此设备仍有 TCP 探测待完成，请等待结果。",
 pool_configuration_pending:"此设备仍有出站或路由任务待确认，请等待回执后重试。",
 invalid_pool_name:"请输入不含控制字符的出站池名称，最多 100 字节。",
 active_source_required:"请选择存在且已启用的订阅源。",
 pool_changed_or_pending:"出站池已变化或任务仍在执行，请关闭后刷新列表。",
 pool_not_found:"出站池不存在或不属于此设备。",
 pool_refresh_failed_previous_preserved:"上游刷新失败，已保留原缓存和已生效出口。",
 fresh_bounded_source_required:"请先成功刷新订阅源；出站池单次最多预览 500 个节点。",
 fresh_pool_preview_required:"预览已过期或失效，请重新预览后选择节点。",
 pool_selection_changed:"可选节点已变化，请重新预览后选择。",
 pool_member_has_routes:"仍有路由引用将被移除的节点，请先调整或删除这些路由。",
 managed_pool_member_use_pool:"此节点由订阅出站池管理，请在对应出站池调整。",
 pool_members_changed:"已生效出口发生变化，本次未应用。请重新读取出站池。",
 pool_save_failed:"出站池未确认保存，请刷新后核对。",
 pool_preview_unavailable:"预览暂时不可用，请重新预览。",

invalid_subscription_naming:"前缀或地区规则无效；请检查长度、RE2 正则与标记。",
invalid_prefix_settings:"组前缀设置包含无效或未知字段，未保存。",
subscription_naming_unavailable:"前缀与地区设置暂时不可用；未退回默认输出。",
subscription_naming_save_failed:"前缀设置未确认，请重新读取后核对。",
subscription_naming_changed:"前缀与地区设置已被修改，请取消并重新读取。",

 invalid_subscription_defaults: "默认处理链包含不支持的字段或操作，请检查后重试。",
 subscription_defaults_unavailable: "默认处理链暂时不可用，请重新读取；未退回空链。",
 subscription_defaults_save_failed: "默认处理保存未确认，请重新读取后核对。",
 subscription_defaults_changed: "默认处理已被其他操作修改，本次未保存；请取消并重新读取。",
 invalid_publication_directory: "请核对公开卡片名称和有效快照，最多 24 项。",
 publication_directory_unavailable: "公开订阅目录暂时不可用，请重试。",
 publication_directory_save_failed: "目录保存未确认，请重新读取后核对。",
 publication_directory_changed: "目录或分享快照已变化，本次未发布。请重新读取、移除旧快照并核对后重试。",
 publication_directory_limit: "分享目录超过 2000 项，请先整理后再选择；未返回部分列表。",
 invalid_publication: "请核对分享格式、1–30 天有效期和明确确认。",
 publication_unavailable: "分享状态暂时不可用，请重新读取；不能据此判断分享已撤下。",
 publication_save_failed: "分享操作未确认，请重新读取状态后核对，避免重复发布。",
 publication_changed: "分享已被其他操作修改，本次未保存。请重新读取后核对。",
 publication_output_invalid: "所选格式输出为空或超过 2 MiB，不能发布分享。",
 publication_stale_source: "订阅组包含回退旧缓存，请先成功刷新所有来源再分享。",
 profile_disabled: "请先启用订阅组，再明确发布分享。",
 share_not_found: "分享不存在、已撤下或已过期。",
  invalid_mirror: "镜像前缀须为 HTTPS 地址并以 / 结尾，不能包含账号、查询参数或重复项。",
  invalid_source: "GitHub 加速来源无效：每项须是 GitHub 直连、HTTPS 镜像前缀或一台 VPS，且不能重复。",
  probe_source_invalid: "只能测已保存的来源，或一台在线且未撤销的 VPS。",
  retention_policy_invalid: "保留策略超出允许范围，请核对各字段的单位和上下限。",
  retention_audit_days_invalid: "审计保留期须为 0（保留），或 30–3650 天。",
  retention_policy_conflict: "保留策略已被其他管理员修改，请核对最新策略。",
  retention_policy_unavailable: "无法读取保留策略，已停止清理并保留历史数据。",
  invalid_source_gate: "列表里有已撤销或不存在的 VPS，请删掉后再保存。",
  source_limit: "GitHub 加速来源须有 1–12 个。",
  http_source_required: "至少保留 GitHub 直连或一个镜像：经 VPS 中转时，VPS 也按它们去 GitHub 下载。",
  sources_changed: "GitHub 加速来源已被其他管理员修改，请重新读取后再保存。",
  github_sources_unavailable: "GitHub 加速来源暂时读不到，请重试。",
  github_sources_save_failed: "GitHub 加速来源未保存，原配置保持；请重试。",
  catalog_size_limit: "目录总大小不能超过 768 KiB；请缩小图标后重试。",
  invalid_catalog_icon: "图标须为 PNG / JPEG，最多 200 KiB、边长最多 512 像素；不接受 SVG、动画或远程图标。",
  client_catalog_unavailable: "客户端目录暂时不可用，请重试；已有订阅仍可使用。",
  catalog_save_failed: "客户端目录未保存，原配置保持；请重试。",
  catalog_changed: "目录已被其他操作修改，本次未发布。请取消并刷新页面，核对最新目录后再编辑。",
  catalog_limit: "目录最多支持 50 项客户端。",
  invalid_catalog_client: "请检查客户端名称、格式、图标和导入方式。",
  invalid_catalog_platform: "请至少选择一个支持的平台，不能重复。",
  invalid_catalog_url: "下载地址须为 HTTPS，不能包含账号、查询参数、片段或订阅令牌模板。",
  invalid_catalog_repository: "仓库请填写 owner/repo。",

  invalid_certificate_name: "请检查证书名称，最多 200 字节，不能包含控制字符。",
  invalid_certificate_cleanup: "证书历史清单无效，请刷新观测后重新确认。",
  invalid_operator_settings: "处理链包含无效或暂不支持的设置，未保存。请检查步骤参数或高级 JSON；未知字段不会被忽略。",
  pipeline_unsupported_or_invalid: "处理未完成：请检查步骤、正则、受限 DSL 和参数；不支持的字段会明确拒绝。",
  routing_order_changed: "路由列表或顺序已变化，本次没有更新。请关闭后重新打开排序，核对最新规则。",
  invalid_routing_order: "排序内容无效，请重新选择完整的路由列表。",
  dns_cleanup_not_retryable: "记录不存在、已清理或正在签发中，请刷新后确认。",
  security_policy_unavailable:
    "安全策略暂时无法读取，请稍后重试；验证要求不会自动降级。",
  database_connection_failed:
    "PostgreSQL 连接失败，请核对地址、端口、账号与权限。",
  invalid_redis_namespace_or_connection:
    "Redis 连接或命名空间校验失败，请检查专用 ACL。",
  password_required: "当前密码不正确，请重新输入。",
  second_factor_required: "请输入有效且未使用的二次验证码或恢复码。",
  challenge_expired: "二次验证已过期，请返回重新登录。",
  challenge_used: "此验证请求已使用，请重新登录。",
  email_verification_required: "请先完成邮箱验证。",
  smtp_unavailable: "邮件服务暂不可用，请联系管理员；尚未确认发送成功。",
  invalid_account: "请检查邮箱。密码至少 6 个字符，且不能超过 72 字节。",
  invalid_password: "密码至少 6 个字符，且不能超过 72 字节。",
  password_policy: "密码至少 6 个字符，且不能超过 72 字节。",
  invalid_user: "请检查邮箱、额度和密码。密码至少 6 个字符，且不能超过 72 字节。",
  password_length_12_to_72: "密码至少 6 个字符，且不能超过 72 字节。",
  strong_password_and_valid_email_required: "请检查邮箱。密码至少 6 个字符，且不能超过 72 字节。",
  invalid_verification_code: "邮箱验证码无效或已过期，请重新获取。",
  invalid_code: "验证码无效或已过期。",
  account_disabled: "此账户已停用，请联系管理员。",

  announcement_unavailable: "服务公告暂时不可用，请稍后重试。",
  announcement_save_failed: "公告未能保存，原发布内容保持不变。",
  announcement_changed: "公告已被其他管理员修改，请重新读取并核对后保存。",
  profile_order_unavailable: "订阅组顺序暂时不可用；排序最多支持 2000 组，请核对后重试。",
  profile_order_save_failed: "订阅组顺序未确认保存，请刷新核对后重试。",
  profile_order_changed: "订阅组或顺序已变化，本次未修改，请重新读取后调整。",
  invalid_profile_order: "订阅组排序必须包含完整列表，不能缺失或重复。",
  session_unavailable: "会话暂时无法读取，请重试；不将缺失显示为零。",
  auth_unavailable: "认证服务暂时不可用，请稍后重试。",
  session_revoke_unconfirmed: "撤销结果尚未确认，请刷新列表核对后重试。",
  invalid_session_query: "请检查会话搜索、范围与分页。",
  session_not_found: "此会话已过期、已被撤销或不属于此账户，请刷新。",
  invalid_session: "会话标识无效，请刷新列表。",
  session_confirmation_required: "请明确确认撤销其他会话。",
  node_groups_unavailable: "节点分组暂不可用，请重试读取。",
  node_groups_changed: "节点分组或成员已变化，本次没有修改。请重新读取后核对。",
  node_group_name_exists: "已有同名分组，请使用其他名称；本操作不会合并分组。",
  invalid_node_group: "请检查分组名称与操作；名称不能为空或包含控制字符。",
  invalid_node_group_order: "分组顺序不完整或包含重复项，请重新读取。",
  node_group_not_found: "该分组已不存在，请重新读取。",
  node_group_save_failed: "分组未能保存，原数据保持不变，请重试。",
  invalid_notice_markup: "富文本包含不支持的标签、属性或链接；只允许排版元素与 HTTPS 链接。",
  invalid_announcement: "请检查公告内容、类型与显示受众；发布时正文和受众不能为空。",
  settings_changed:
    "设置已被其他管理员修改。请取消保存，重新读取配置后核对更改。",
  settings_unavailable: "暂时无法读取设置，请重试。",
  settings_unreadable: "保存的设置读不出来（数据可能已损坏），原配置未改动，请查看中心日志。",
  settings_save_failed: "设置未能保存，原配置保持不变，请重试。",
  encode_failed: "服务端整理数据失败，没有保存任何改动；请重试，持续失败请查看中心日志。",
  invalid_laya_settings: "请检查 Laya 的 HTTPS 地址、模型名称和 API Key。",
  https_model_url_required:
    "Laya 地址必须使用 HTTPS，不能包含用户名、密码或查询参数。",
  second_factor_method_required:
    "管理员强制二次验证需要至少启用 TOTP 或通行密钥。",
  smtp_required: "启用邮箱验证前请先配置邮件服务。",
  invalid_secret_replacement: "不能同时填写新密钥并清除密钥，请选择一种操作。",
  laya_not_enabled: "Laya 尚未启用，请先保存服务配置。",
  mail_not_retryable: "邮件不处于失败状态或已达到五次尝试上限。",
  model_unavailable_rules_continue:
    "Laya 服务不可用或响应无效，基础防护规则继续运行。",

  inventory_changed_preview_again:
    "库存已变化，本次没有清理。请重新预览并确认。",
  dns_credentials_required: "请先配置可用于此域名的 DNS 凭据。",
  dns_provider_in_use_or_missing: "凭据不存在或仍被进行中的签发任务使用。",
  certificate_order_active:
    "此 Gate 已有进行中的签发任务，请等待完成后再申请。",
  invalid_dns01_order: "请检查证书名称、有效域名、联系邮箱和确认操作。",
  invalid_dns_provider: "请检查凭据名称及 32 位 Cloudflare Zone ID。",
  agent_capability_required:
    "此 Agent 尚不支持该操作，请先升级并等待新的心跳。",
  order_not_retryable: "任务不处于可重试的失败状态，或已达到三次尝试上限。",
  initialization_token_required: "初始化凭证无效或已过期：在服务器上执行 weir 选 6，获取当前可用的凭证。",
  setup_state_unavailable: "初始化状态暂时无法读取，请稍后重试。",
  invalid_credentials: "邮箱或密码不正确。",
  invalid_second_factor: "二次验证码无效或已使用。",
  mfa_enrollment_or_login_required:
    "请先在账户安全中绑定二次验证，再重新登录。",
  dependency_connection_failed: "数据服务连接失败，请检查地址、账号和权限。",
  forbidden: "你没有执行此操作的权限。",
  session_expired: "登录已过期，请重新登录。",
  existing_installation_restore_config:
    "这个存储里已有 Weir 账户，不能重新初始化：要继续用这些数据请恢复原配置文件，否则换一个空库。",
  store_connection_failed: "存储连接失败，请检查地址、账号和权限。",
  store_schema_failed: "连接成功，但建表失败，请查看中心日志（journalctl -u weir-center）。",
  already_installed: "初始化已经完成。",
  postgres_connection_failed: "PostgreSQL 连接失败。",
  redis_connection_failed: "Redis 连接失败。",
  invalid_output_template:
    "模板无效：检查策略组名称、成员引用、最后一条 FINAL 规则、DNS 地址与域名引导 IP；不支持的字段会被拒绝。",
  invalid_inventory:
    "导入失败：检查 URI、Clash YAML 或 sing-box JSON；未知字段、外部 provider 和不兼容设置不会被静默丢弃。",
  page_unavailable: "页面服务暂时不可用，请稍后重试。",
  invalid_public_page:
    "公开页字段无效，请检查路径、标题和文本长度；不能添加节点或私密字段。",
  public_slug_exists: "此公开路径已被使用，请更换。",
  output_template_invalid:
    "输出模板缺失、无效或有多个同格式模板，请检查订阅组分配。",
  format_conversion_failed:
    "当前节点、筛选结果或模板无法转换为此客户端格式，请检查协议兼容性与空策略组。",
  release_confirmation_required: "请确认后再拉取 Release。",
  release_tag_refused: "版本标签不符合 9.99.999 规则。",
  release_request_failed: "发布请求没有写入，请稍后重试。",
  uninstall_confirmation_required: "请确认后再卸载 Gate。",
  uninstall_mode_refused: "卸载范围无效。",
  uninstall_scope_confirmation_required: "移除内核或清除数据需要再次确认。",
  uninstall_request_failed: "卸载请求没有写入，请稍后重试。",
  invalid_node_role: "节点角色无效。",
  node_role_immutable: "节点创建后不能修改角色，请删除后重建。",
  relay_node_no_public_listener: "中转节点不监听公网端口或客户端协议参数。",
  relay_node_not_authorizable: "中转节点不面向客户端开放，不能分配给用户。",
  relay_requires_uot: "这台 VPS 当前能力档案不支持原生 UDP over TCP，无法作为中转节点。",
  invalid_pin_mode: "单源入口绑定模式无效。",
  invalid_pin_policy: "单源绑定策略配置冲突，请核对入口选择。",
  invalid_pinned_gate: "请选择一个有效的单源绑定入口 VPS。",
  gate_revoked: "目标入口 VPS 已被吊销，无法绑定。",
  invalid_restart_window: "重启等待窗口设置无效",
  restart_window_not_pending: "这台 VPS 没有等待低峰的变更",
  restart_window_unavailable: "暂时读不到重启等待窗口状态，请稍后重试",
  restart_window_notify_failed: "设置已保存，但没能读取 VPS 列表通知它们按新设置执行，请稍后重试保存",
  auto_optimize_conflict: "自优化设置已被其他操作修改，请刷新后重试。",
  auto_optimize_invalid: "自优化设置参数无效，请核对模式和数值范围。",
  auto_optimize_run_not_found: "未找到该自优化运行记录。",
  auto_optimize_not_revocable: "只有已执行的自优化记录才能撤销。",
  auto_optimize_revoke_failed: "撤销自优化执行失败，请查看原因并核对。",
  auto_optimize_revoke_lease_lost: "撤销耗时过长，期间已被另一次撤销接手，本次结果未写入，请刷新后查看最新状态。",
  auto_optimize_revoke_done_unsaved: "撤销已执行，但状态没写进记录，请刷新核对后再操作。",
  auto_optimize_revoke_failed_unsaved: "撤销失败，而且失败结果也没写进记录，请刷新核对后再操作。",
  invalid_response: "服务返回了无法识别的内容，请刷新后重试。",
  legacy_draft_schema_outdated: "参数 shadow_min_users 已废弃，请改用 min_users 重新生成草稿。",
  edge_candidate_required: "撤回采纳须提供 candidate_code 或 addr。",
  edge_candidate_ambiguous: "多个候选匹配同一地址或标签，请指定 candidate_code 或 port。",
  edge_unadopt_not_from_run: "只能撤回同一次自优化运行采纳的候选。",
  edge_unadopt_state_changed: "候选在采纳后状态已变化，不能自动撤回。",
  edge_last_active_protected: "入口池至少要保留一个活跃候选。",
  edge_draft_duplicate_pool: "一份草稿中同一优选入口池只能调整一次。",
  edge_node_unsupported: "节点未启用或协议不支持 Cloudflare 优选。",
  edge_node_required: "启用优选需要指定节点。",
  edge_enable_precondition_failed: "仅能为尚未启用优选的节点绑定有活跃候选的池。",
  edge_node_pool_mismatch: "节点未使用所选优选入口池。",
  edge_policy_unchanged: "草稿与入口池当前的策略相同。",
  edge_unsupported_action: "不支持的优选草稿动作。",
  invalid_edge_candidate_addr: "优选候选公网地址无效或不属于公网地址。",
  invalid_edge_pool_policy: "优选入口池策略参数无效，请核对后重试。",
  exit_pending_rebind: "原绑定入口 VPS 已删除，请先重新绑定新入口 VPS 或改为不限制。",
  exit_pinned_to_other_gate: "这个出口已锁定单源出口 IP，不能在其他入口 VPS 或控制中心使用与实测。",
  invalid_concurrency_params: "并发测试参数无效或超出当前权限上限，请检查并发级别、轮次与吞吐参数（单次硬预算 20 MiB）。",
  probe_quota_exceeded: "当前并发或批量实测任务已达上限，请等待已有任务完成后再试。",
  node_colocated_probe_unsupported: "同机节点无法从控制中心直接发起外部并发压测，请改选其他 VPS 执行。",
  agent_upgrade_required: "目标 VPS 上的 Gate 版本过旧，不支持当前实测能力，请先升级 Gate。",
  probe_gate_unavailable: "所选测试 VPS 当前离线、未就绪或已被吊销，请更换测试位置后再试。",
  probe_unavailable: "当前环境暂不支持执行外部并发压测（控制中心需 Linux amd64/arm64 架构及所需条件）。",
  no_probeable_targets: "当前范围内没有可执行实测的对象。",
  invalid_probe_location: "测试发起位置参数无效，请重新选择控制中心或在线 VPS。",
  exit_in_use_by_other_gates: "仍有其他入口 VPS 引用这个出口，请先停用或切换那些引用后再绑定。",
  exit_switch_waiting_clear: "原入口 VPS 仍在确认撤回旧配置或执行在途探测，请稍候再切换。",
  exit_pin_confirm_offline: "原入口 VPS 当前离线或已吊销，请确认旧机已停用并勾选强制切换。",
  invalid_expiry_target: "直连、拦截、内部节点与订阅源出口不单独设置到期或资产信息。",
  invalid_billing_note: "财务备注最多 200 个字符。",
  edge_unsupported_transport: "CF 优选仅支持 WS、HTTPUpgrade、gRPC 或 XHTTP + TLS 传输，请调整节点传输协议。",
  edge_pool_in_use: "这个优选池仍被节点或策略引用，请先解除引用后再删除。",
  edge_pool_too_many_entries: "优选池条目数量超过上限，请精简后再保存。",
  edge_invalid_cdn_host: "CDN 回源域名或主机名格式无效，请检查后重试。",
  edge_self_signed_forbidden: "CF 优选不能使用自签证书，请先配置受信任的域名证书。",
  port_in_use_on_gate: "该端口在此 VPS 上已被其他节点或进程占用，请更换端口。",
  not_configured: "未配置",
  cf_not_configured: "尚未配置 Cloudflare API 凭据，请先在「系统设置 → 域名与证书」完成配置。",
  cf_auth_failed: "Cloudflare 凭据校验失败，请检查 API Token 与 Zone 权限。",
  cf_in_use: "此 Cloudflare 配置仍被证书或 DNS 记录引用，请先解除引用后再修改或清除。",
  cf_dns_failed: "Cloudflare DNS 记录操作失败，请检查域名归属、权限及网络状态后重试。",
  gate_delete_confirm_name_mismatch: "输入的 VPS 名称不匹配，请完整核对后重新输入。",
  gate_tombstone_not_found: "未找到该 VPS 的删除确认记录。",
  gate_tombstone_unavailable: "暂时无法读取设备撤销确认状态，请稍后重试。",
  invalid_brand_name: "站点名称不能为空，最多 60 个字符，且不能包含控制字符。",
  invalid_support_url: "支持地址须为 http(s) 地址，不能包含账号密码。",
  invalid_brand_settings: "站点名称或支持地址无效，请检查后重试。",
  invalid_cloudflare_settings: "Cloudflare 配置无效，请检查 Zone ID、域名、子域名前缀与 API Token。",
  cloudflare_not_configured: "尚未配置 Cloudflare API 凭据，请先在「系统设置 → 域名与证书」完成配置。",
  cloudflare_managed_records_in_use: "此域名范围下仍有已托管的 VPS DNS 记录，请先清理后再修改域名或前缀。",
  cloudflare_invalid_origin_ip: "未能确认有效公网回源 IP（域名未解析到公网非 CF IP，或 VPS 尚未上报公网 IP）；请在下方手动填写源站公网 IP 或检查 VPS 公网地址设置。",
  cloudflare_failed: "Cloudflare 请求失败，请检查凭据权限、域名或网络状态。",
  gate_not_active: "这台 VPS 未处于启用状态，无法绑定 Cloudflare 托管解析。",
  edge_invalid_entry: "优选入口地址无效，请填写公网 IP 或合法域名（非私人或回环地址）。",
  edge_duplicate_entry: "优选入口列表包含重复的地址，请去重后再保存。",
  edge_invalid_entry_id: "优选入口条目标识无效，请刷新页面后重试。",
  edge_duplicate_entry_id: "优选入口条目标识重复，请刷新页面后重试。",
  edge_pool_not_found: "优选池不存在或已被删除。",
  benchmark_failed: "基准体检执行失败，请检查 VPS 网络状态后重试。",
  benchmark_invalid_result: "VPS 返回的基准体检结果格式无效。",
  gate_optimize_failed: "一键网络调优执行失败，请检查 VPS 状态与日志。",
  gate_optimize_invalid: "VPS 返回的网络调优结果格式无效。",
  gate_upgrade_required: "该 VPS 上的 Gate 版本过旧，暂不支持此能力，请先升级 Gate。",
  owner_mode_fixed: "全局策略所有者固定为全局共享模式，不能切换为跟随或独立特调。",
  purity_probe_failed: "出口 IP 纯净度探测失败，请稍后重试。",
  task_result_trim_failed: "任务结果精简处理失败，请重试。",
  edge_pool_conflict: "优选池名称冲突或配置版本已被其他操作修改，请刷新后重试。",
  edge_pool_sync_failed: "优选池变更已写入，但缓存刷新或节点配置同步未完成，请稍后刷新核对。",
  edge_invalid_port: "CF 优选仅支持非特权 HTTPS 端口：2053、2083、2087、2096、8443。",
  edge_no_free_port: "这台 VPS 的 Cloudflare HTTPS 支持端口（2053/2083/2087/2096/8443）均已被占用，请先释放端口后再开启优选。",
  edge_invalid_top_k: "单桶下发 Top-K 须为 1 至 20 之间的整数。",
  edge_invalid_explore_ratio: "灰度探索比例须为 0 至 50 之间的整数。",
  edge_invalid_min_users: "最小独立用户数须为 1 至 100 之间的整数（设为 1 可开启单用户私有自愈，AI / Laya 仍要求 k-匿名 ≥ 3）。",
  edge_invalid_min_goodput_bps: "最低吞吐门限无效，请填写非负速率（0 表示关闭）。",
  job_failed: "后台任务执行失败，请查看失败原因后重试。",
  cf_record_not_found: "该 Cloudflare DNS 托管记录已不存在或已被清理。",
  invalid_alert_rules: "提醒规则设置无效，请检查流量阈值与开关配置。",
  invalid_alert_kind: "包含不支持的提醒事件类型，请刷新后重试。",
  alert_rules_unavailable: "提醒规则暂时无法读取或保存，请稍后重试。",
  alerts_unavailable: "提醒列表暂时无法读取，请稍后重试。",
  invalid_onboarding_progress: "首配清单步骤参数无效，请刷新页面后重试。",
  onboarding_unavailable: "首配清单状态暂时无法读取或保存，请稍后重试。",
  public_layer_disabled: "该公开数据图层已被管理员关闭。",
  public_layer_not_found: "未找到对应的公开数据图层。",
  public_layer_unavailable: "公开数据图层暂不可用，请稍后重试。",
  invalid_public_layer_settings: "公开数据图层设置无效，请检查拉取方式、代拉 VPS 或 Radar Token。",

  // 资产续费、周期元信息与到期并发校验
  expiry_conflict: "当前到期时间已变化，请刷新后重试。",
  missing_renewal_cycle: "续费周期为空，请指定续费周期或目标到期日期。",
  missing_expires_at: "当前未设置到期时间，无法以到期日为基准续费。",
  invalid_provider_name: "供应商名称最多 120 个字符。",
  invalid_provider_url: "供应商网址格式无效，仅支持 http:// 或 https://。",
  invalid_renewal_cycle: "续费周期仅支持按月、按季、半年或按年。",
  invalid_renewal_amount: "续费金额须为 0 至 1000000000000 之间的最小货币单位整数。",
  invalid_renewal_currency: "不支持的续费币种。",
  invalid_renewal_pricing: "续费金额与币种必须同时填写或同时留空。",
  invalid_renew_base: "续费基准仅支持从今日起或从原到期日起。",
  invalid_target_date: "目标到期日期格式应为 YYYY-MM-DD。",
  invalid_expected_expires_at: "原到期时间校验格式无效。",
  missing_expected_expires_at: "缺少当前到期日校验值，请刷新后重试。",

  // 节点标签、反向授权与删除影响预览
  invalid_node_tags: "节点标签无效：最多 10 个标签，单个最多 32 个字符，且不能为空或包含换行符。",
  relay_node_forbidden: "中转节点不面向客户端开放，不能设置授权用户。",
  authorize_failed: "批量更新节点授权未完成，请刷新后核对结果。",
  cert_untrusted: "该协议的通用订阅需要可信证书，不能使用自签证书。",
  invalid_exit_id: "所选出口编号无效。",
  ambiguous_exit: "请勿同时指定已有出口与新建出口参数。",
  delete_preview_required: "请先预览删除影响范围，再确认删除。",
  delete_preview_stale: "影响范围已变化或删除预览已过期，请重新预览后再确认。",

  // 灰度滚动升级
  rollout_conflict: "滚动升级状态已被其他操作修改，请刷新后重试。",
  rollout_unavailable: "滚动升级状态暂时无法读取或保存，请稍后重试。",
  rollout_newer_center_active: "当前存在更高版本中心发起的滚动任务，旧版本中心只读让渡。",
  rollout_already_active: "已有进行中或未清理的滚动升级任务。",
  rollout_not_running: "当前没有正在运行的滚动升级任务。",
  rollout_not_paused: "当前滚动升级任务未处于暂停状态。",
  rollout_not_active: "当前没有进行中的滚动升级任务可终止。",
  rollout_superseded: "中心已升级，原滚动升级目标已失效。",
  rollout_mode_auto: "当前处于自动跟随模式，请先切换为手动灰度后再规划批次。",
  rollout_hard_paused: "已启用只读硬暂停（gate_updates_paused），禁止批量滚动升级操作。",
  gate_colocated: "同机部署的 VPS 随中心一起更新，不参与远程灰度。",
  invalid_batches: "更新批次无效：请检查批次划分与 VPS 选择。",
  invalid_mode: "自动更新模式无效。",
  invalid_timeout: "单批超时时间须在 30 至 3600 秒之间。",
  invalid_kernel: "不支持的内核类型。",
  invalid_version: "目标版本号无效。",

  // Telegram 快捷按钮轮询、用户批量操作、流量泄漏与搜索
  invalid_admin_tg_user_ids: "管理员 Telegram 用户 ID 无效：须为正整数，启用快捷按钮时至少填写 1 个（最多 20 个）。",
  snapshot_conflict: "用户状态已变化，请重新预览后重试。",
  invalid_snapshot: "快照编号无效",
  snapshot_not_found: "快照不存在",
  snapshot_forbidden: "无权操作这份订阅快照",
  snapshot_invalid: "快照内容已损坏，无法回退",
  type_exit_unsupported: "机场类型不支持设置统一出口",
  invalid_ids: "请选择至少一个有效用户。",
  invalid_days: "续期天数须在 1 至 36500 天之间。",
  invalid_base: "续期基准仅支持从今日起或从原到期日起。",
  batch_failed: "批量操作未能完成，请刷新后核对结果。",
  renew_failed: "续期未能保存，请刷新后核对。",
  disable_failed: "停用用户失败，请刷新后核对。",
  traffic_leak_not_found: "该已撤销凭据的流量泄漏记录已不存在。",
  invalid_traffic_settings: "流量配额设置无效，请检查额度、计费模式与重置日。",
  traffic_settings_changed: "流量配额设置已被其他操作修改，请刷新后重试。",
  traffic_sample_changed: "网卡采样已变化，请刷新后再校准。",
  traffic_save_failed: "流量配额设置未保存，请刷新后核对。",
  invalid_query: "查询条件无效，请检查筛选参数或长度限制。",

  // Cloudflare 一级域名迁移、灰云记录与 AI 持续优化 / 模型费用预算
  cf_record_conflict: "Cloudflare 侧已存在同名的未托管 DNS 记录，请先在 Cloudflare 控制台核对处理。",
  cf_migration_in_progress: "存在待迁移的旧二级域名或迁移任务正在运行，完成后再修改前缀。",
  cf_host_out_of_zone: "目标域名不属于当前已启用的 Cloudflare 托管根域名。",
  invalid_ai_optimization_settings: "持续优化参数无效：巡检间隔 10–1440 分钟，冷却 10–10080 分钟，每轮热备实测上限 0–10。",
  ai_optimization_unavailable: "持续优化设置暂时无法读取，请稍后重试。",
  invalid_ai_cost_policy: "模型费用与预算策略无效，请检查币种、单价、预算上限、每日自动次数（0–500）、冷却秒数（0–86400）及保留天数（7–365）。",
  ai_cost_policy_unavailable: "模型费用策略暂时无法读取，请稍后重试。",
  ai_usage_unavailable: "AI 用量与费用统计暂时无法读取，请稍后重试。",
  ai_budget_exceeded: "已达到 AI 费用预算或每日自动执行上限，已暂停自动调用。",
  ai_auto_cooldown: "处于自动分析冷却期内，本次自动调用已跳过。",
  laya_not_actionable: "当前状态不需要 AI 处理",

  // 多端口优选、优选源同步、批量导入与 Cloudflare Origin Rules
  invalid_edge_candidate_port: "优选候选端口无效：0 表示跟随节点原端口，或填写 1 至 65535 之间的端口号，且不要与地址内端口冲突。",
  invalid_edge_probe_limit: "批量实测数量上限须为 1 至 20 之间的整数。",
  edge_pool_has_no_enabled_nodes: "该优选池当前没有已启用的关联优选节点，无法执行批量实测。",
  probe_executor_unavailable: "所选探活执行端当前离线或不支持探测任务。",
  invalid_edge_feed_id: "优选源编号无效。",
  edge_feed_not_found: "该优选源不存在或已被删除。",
  invalid_edge_feed_name: "优选源名称不能为空，且最多 100 个字符。",
  invalid_edge_feed_url: "优选源地址无效：仅支持公网 http:// 或 https:// 地址，禁止内网、环回及内嵌凭据。",
  invalid_edge_feed_format: "不支持的优选源解析格式。",
  invalid_edge_feed_interval: "优选源同步间隔须在 5 至 10080 分钟之间。",
  invalid_edge_feed_limit: "单源单次提取上限须在 1 至 200 条之间。",
  invalid_edge_feed_prune_hours: "过期淘汰时间须在 1 至 720 小时之间。",
  invalid_fetch_gate_id: "指定抓取 VPS 不存在或未启用。",
  edge_feed_name_exists: "同一优选池内已存在同名的优选源。",
  edge_feed_changed: "同步期间优选源配置已变更，本次旧结果已丢弃，请重新同步。",
  edge_feed_sync_failed: "优选源同步失败：未能拉取或解析出有效候选，已完整保留现有候选池。",
  edge_feed_empty_result: "未解析出任何有效的公网候选地址，已跳过写入。",
  edge_feed_too_large: "优选源响应体积超过 2 MiB 上限。",
  invalid_cfst_csv_header: "未识别到有效的 CloudflareSpeedTest CSV 表头。",
  invalid_edge_feed_json: "优选源 JSON 格式无效，请检查内容语法。",
  cf_origin_rules_permission_required: "当前 Cloudflare API Token 缺少「Zone:Origin Rules:Edit」权限，请在 Cloudflare 控制台补充授权后再同步 443 回源规则。",
  cf_origin_rule_port_conflict: "同主机名下存在不同目标端口的 Origin Rule 冲突，请先处理冲突节点端口或冲突规则。",
  cf_origin_rules_sync_failed: "同步 Cloudflare Origin Rules 失败，请检查 Token 权限与网络状态后重试。",

  // 补齐 internal/center 非 Agent 错误码中文文案
  ai_profile_history_unavailable: "无法读取 AI 配置变更历史，请稍后重试。",
  ai_profile_invalid: "AI 配置内容无效，请检查字段后重试。",
  ai_profile_unavailable: "AI 配置暂不可用，请稍后重试。",
  already_enrolled: "已启用二次验证，请先停用后再重新绑定。",
  appearance_unavailable: "无法读取或保存外观偏好，请稍后重试。",
  approved_laya_deployment_unavailable: "无法读取已批准的 Laya 部署清单，请稍后重试。",
  audit_failed: "操作审计写入或导出失败，请稍后重试。",
  audit_unavailable: "审计记录暂不可用，请稍后重试。",
  browser_test_observation_invalid: "浏览器测试观测数据无效，未保存。",
  bundle_failed: "生成安装包或分发包失败，请检查构建状态与中心日志。",
  bundle_unavailable: "安装包暂不可用，请检查中心部署状态后重试。",
  cache_version_unavailable: "无法读取订阅缓存版本，请稍后重试。",
  candidate_failed: "候选出口验证失败，未切换线上配置。",
  candidate_not_found: "未找到对应的候选出口记录，请刷新后重试。",
  candidate_stale: "候选状态已变化，请刷新列表后重新操作。",
  capabilities_unavailable: "无法获取 VPS 能力清单，请确认执行端在线后重试。",
  center_public_ip_unavailable: "无法获取中心公网 IP，请检查网络或手动配置。",
  cert_failed: "证书签发或配置失败，请检查域名解析与证书状态。",
  cert_not_renewable: "当前证书不支持自动续签。",
  cert_unreadable: "无法读取证书文件内容，请检查文件权限与格式。",
  cf_domain_out_of_zone: "该域名不在当前 Cloudflare 托管区域（Zone）内。",
  cf_not_enabled: "尚未启用 Cloudflare 集成，请先完成 Cloudflare 设置。",
  chain_not_found: "链式代理不存在或已被删除，请刷新列表。",
  check_port_failed: "检查 VPS 端口占用失败，请确认执行端在线后重试。",
  client_not_found: "未找到对应的客户端条目。",
  client_release_unavailable: "无法获取客户端发布信息，请稍后重试。",
  communication_unavailable: "无法读取执行端通信状态，请稍后重试。",
  context_unavailable: "无法读取控制台上下文，请稍后重试。",
  country_data_encode_failed: "国家统计数据编码失败，请查看中心日志。",
  country_data_unavailable: "无法读取国家统计数据，请稍后重试。",
  create_candidate_failed: "创建优选候选地址失败，请检查输入与服务状态。",
  create_failed: "创建记录失败，请检查输入与服务状态。",
  decode_failed: "解析数据失败，请刷新后重试。",
  decrypt_failed: "解密保存的凭据失败，请检查中心密钥配置与日志。",
  delete_candidate_failed: "删除优选候选地址失败，请稍后重试。",
  delete_edge_feed_failed: "删除优选源失败，请稍后重试。",
  delete_edge_pool_failed: "删除优选池失败，请稍后重试。",
  delete_failed: "删除失败，请检查关联依赖与服务状态后重试。",
  defense_unavailable: "安全防护服务暂不可用，请稍后重试。",
  dependency_unavailable: "依赖服务暂不可用（如数据库或缓存），请稍后重试。",
  dismiss_failed: "忽略该记录失败，请稍后重试。",
  draft_blocked: "该草稿已被安全策略拦截，无法执行。",
  draft_retest_failed: "草稿重新校验失败，请检查目标对象状态后重试。",
  edge_candidate_not_found: "未找到对应的优选候选地址，请刷新后重试。",
  edge_candidate_unavailable: "优选候选地址当前不可用，请刷新池状态后重试。",
  edge_obs_query_failed: "读取优选观测评分失败，请稍后重试。",
  edge_pool_required: "请先选择 Cloudflare 优选池。",
  encrypt_failed: "加密保存敏感配置失败，请检查中心密钥状态。",
  exit_gate_rejected: "目标 VPS 拒绝了该落地代理配置，请检查参数与执行端日志。",
  exit_in_use: "该落地代理仍被节点或分流规则引用，请先解除引用后再删除。",
  exit_not_found: "落地代理不存在或已被删除，请刷新后重试。",
  export_failed: "导出数据失败，请检查存储状态与中心日志。",
  gate_archive_not_found: "未找到对应的 VPS 归档记录。",
  gate_delete_failed: "删除 VPS 失败，请检查关联节点与服务状态后重试。",
  gate_role_immutable: "VPS 角色创建后不可直接修改。",
  gates_unavailable: "无法读取 VPS 列表，请稍后重试。",
  get_edge_pool_failed: "读取优选池详情失败，请稍后重试。",
  group_not_found: "未找到对应的订阅分组，请刷新后重试。",
  hash_failed: "生成密码摘要失败，请稍后重试。",
  host_operation_not_found: "未找到对应的宿主操作记录。",
  https_required: "该操作要求通过 HTTPS 访问。",
  import_edge_candidates_failed: "导入优选候选地址失败，请检查内容格式。",
  inspect_failed: "检测订阅源失败，请检查地址与网络连通性。",
  inspect_store_failed: "保存订阅源检测结果失败，请稍后重试。",
  inspection_apply_failed: "应用订阅源检测结果失败，请重新检测后再保存。",
  install_failed: "初始化安装失败，请检查配置与中心日志。",
  install_unavailable: "安装服务暂不可用，请稍后重试。",
  invalid_action: "不支持的操作类型。",
  invalid_api_key: "API 密钥格式无效或已失效。",
  invalid_appearance: "外观设置参数无效，请刷新页面后重试。",
  invalid_candidate: "候选出口参数无效，请检查地址与配置。",
  invalid_candidate_state: "优选候选地址当前状态不允许该操作。",
  invalid_candidate_transition: "不支持的优选候选状态转换。",
  invalid_custom_dns: "自定义 DNS 配置无效，请检查地址格式。",
  invalid_default_gate: "默认 VPS 无效或不存在。",
  invalid_dns_mode: "不支持的 DNS 模式。",
  invalid_draft_origin: "草稿来源标识无效。",
  invalid_drawer: "AI 助手抽屉会话标识无效。",
  invalid_edge_candidate_code: "优选候选地址代号格式无效。",
  invalid_edge_pool_id: "优选池编号无效。",
  invalid_edit: "草稿编辑内容无效，请检查修改项后重试。",
  invalid_engine: "不支持的订阅处理引擎。",
  invalid_filter_exclude: "排除过滤规则格式无效，请检查正则表达式或关键字。",
  invalid_filter_include: "保留过滤规则格式无效，请检查正则表达式或关键字。",
  invalid_filter_rules: "过滤规则格式无效，请检查规则语法。",
  invalid_force_disconnect: "强制断连选项参数无效。",
  invalid_gate_id: "VPS 编号无效。",
  invalid_gate_role: "不支持的 VPS 角色。",
  invalid_kernel_pins: "内核版本锁定配置无效，请检查内核名称与版本号。",
  invalid_keys: "对象键列表无效，请刷新页面后重试。",
  invalid_kind: "不支持的类别参数。",
  invalid_laya_gate: "所选 Laya 执行 VPS 无效或不支持推理。",
  invalid_laya_operation: "不支持的 Laya 操作。",
  invalid_laya_target: "Laya 目标主机参数无效。",
  invalid_name: "名称不能为空或包含不支持的字符。",
  invalid_node_id: "节点编号无效。",
  invalid_object: "对象标识无效或格式不支持。",
  invalid_object_type: "不支持的对象类型。",
  invalid_operation: "不支持的操作。",
  invalid_origin: "来源地址（Origin）格式无效。",
  invalid_page_size: "每页数量参数无效。",
  invalid_limit: "每页数量须在 1 至 500 之间。",
  invalid_offset: "分页位置参数无效。",
  invalid_range: "时间范围参数无效。",
  invalid_refresh_hours: "刷新间隔小时数超出允许范围。",
  invalid_region_overrides: "地区分组覆写规则格式无效。",
  invalid_remark: "备注长度或内容不符合要求。",
  invalid_request: "请求参数无效，请检查输入后重试。",
  invalid_revision: "版本号参数无效。",
  invalid_route_order: "分流规则顺序无效，请刷新后重试。",
  invalid_security_settings: "安全设置参数无效，请检查配置。",
  invalid_statistics_range: "统计时间范围无效。",
  invalid_status: "状态筛选参数无效。",
  invalid_status_board: "状态看板配置无效，请检查参数后重试。",
  invalid_ticket: "访问票据无效或已过期，请重试。",
  invalid_user_role: "不支持的用户角色。",
  invite_unavailable: "当前无法生成配对邀请凭证，请稍后重试。",
  kernel_catalog_unavailable: "无法读取内核目录信息，请稍后重试。",
  kernel_diagnostic_invalid: "内核诊断参数无效。",
  kernel_not_found: "未找到对应的内核版本或文件。",
  key_generation_failed: "生成密钥失败，请稍后重试。",
  laya_attachment_expired: "Laya 连接凭证已过期，请重新探测。",
  laya_attachment_unavailable: "无法读取 Laya 连接信息，请稍后重试。",
  laya_configuration_changed: "Laya 配置已变化，请刷新页面后重新操作。",
  laya_configuration_unavailable: "无法读取 Laya 配置，请稍后重试。",
  laya_credentials_unavailable: "无法读取 Laya 凭据，请检查密钥与配置状态。",
  laya_discovery_rate_limited: "Laya 探测请求过于频繁，请稍后再试。",
  laya_discovery_unavailable: "Laya 服务探测暂不可用，请稍后重试。",
  laya_host_preview_expired: "Laya 部署预览已过期，请重新预览。",
  laya_host_preview_rate_limited: "Laya 部署预览过于频繁，请稍后再试。",
  link_failed: "关联操作失败，请检查目标对象状态后重试。",
  list_candidates_failed: "读取优选候选列表失败，请稍后重试。",
  list_edge_feeds_failed: "读取优选源列表失败，请稍后重试。",
  list_edge_pools_failed: "读取优选池列表失败，请稍后重试。",
  list_node_edge_candidates_failed: "读取节点的优选候选失败，请稍后重试。",
  list_edge_scores_failed: "读取优选评分列表失败，请稍后重试。",
  local_gate_identity_conflict: "本机执行端身份标识冲突，请核对当前设备记录。",
  method_not_allowed: "不支持的请求方法。",
  mfa_unavailable: "二次验证服务暂不可用，请稍后重试。",
  node_forbidden: "当前账号无权访问该节点。",
  node_not_owned: "该节点不属于当前操作的 VPS 或账号。",
  not_found: "请求的资源不存在。",
  object_not_found: "未找到对应的对象，可能已被删除。",
  observation_filter_invalid: "观测筛选条件无效，请检查筛选参数。",
  observations_unavailable: "观测记录暂不可用，请稍后重试。",
  ops_records_unavailable: "运维记录暂不可用，请稍后重试。",
  origin_rejected: "请求来源被拒绝，请确认通过控制台正常域名访问。",
  origin_unavailable: "无法确定中心访问地址，请先确认中心地址设置。",
  passkey_already_exists: "该通行密钥已登记，无需重复添加。",
  passkey_challenge_invalid: "通行密钥验证挑战无效或已过期，请重试。",
  passkey_configuration_invalid: "通行密钥服务配置无效，请检查中心域名与 HTTPS 设置。",
  passkey_disabled: "通行密钥登录当前未启用。",
  passkey_not_found: "未找到对应的通行密钥记录。",
  passkey_registration_failed: "通行密钥注册失败，请确认设备支持并重试。",
  passkey_unavailable: "通行密钥服务暂不可用，请稍后重试。",
  passkey_verification_failed: "通行密钥验证失败，请重试。",
  port_allocation_failed: "分配可用端口失败，请手动指定端口或检查端口范围。",
  preset_failed: "应用预设配置失败，请检查参数后重试。",
  preview_edge_pool_failed: "预览优选池失败，请稍后重试。",
  probe_busy: "已有探测任务正在运行，请等待结束后重试。",
  probe_credential_failed: "生成或读取探测凭据失败，请稍后重试。",
  probe_grant_unavailable: "无法创建临时探测授权，请稍后重试。",
  probe_in_progress: "订阅探测正在进行中，请等待完成。",
  probe_lock_failed: "获取探测任务锁失败，请稍后重试。",
  probe_queue_unavailable: "探测队列暂不可用，请稍后重试。",
  protection_action_not_found: "未找到对应的安全护栏动作记录。",
  protection_actions_unavailable: "安全护栏动作列表暂不可用，请稍后重试。",
  protection_policy_invalid: "安全护栏策略配置无效，请检查阈值与选项。",
  protection_policy_unavailable: "安全护栏策略暂不可用，请稍后重试。",
  protection_promotion_invalid: "安全护栏升级规则无效，请检查参数。",
  protection_revoke_failed: "撤销安全护栏封禁失败，请稍后重试。",
  protection_unavailable: "安全防护检查暂不可用，请稍后重试。",
  protected_host_direct: "该主机已由系统单独保护，不能设为直连。",
  invalid_protected_host: "保护域名清单包含非法主机名或 IP，请逐行检查后重试。",
  purge_failed: "彻底清理归档数据失败，请查看中心日志。",
  query_failed: "读取数据失败，请稍后重试。",
  query_timeout: "查询超时，请缩小查询范围或稍后重试。",
  rate_limit_unavailable: "限速服务暂不可用，请稍后重试。",
  release_address_private: "发布源地址指向非公网地址，已被安全策略拒绝，请检查代理或镜像配置。",
  release_asset_invalid: "发布资源信息校验未通过，已拒绝使用该响应，请稍后检查上游发布数据。",
  release_connection_failed: "连接发布源失败，请检查 VPS 网络连通性后重试。",
  release_digest_invalid: "发布资源校验和格式无效，已拒绝使用该响应。",
  release_dns_failed: "无法解析发布源域名，请检查 VPS DNS 设置后重试。",
  release_http_rejected: "发布源拒绝了本次请求，这不是临时网络故障，请检查上游状态或访问限制。",
  release_http_server_error: "发布源服务异常（HTTP 5xx），请稍后重试。",
  release_http_unauthorized: "发布源鉴权失败（HTTP 401），请检查访问凭证配置。",
  release_latest_invalid: "最新发布信息无效（可能为草稿或预发布），已拒绝使用。",
  release_not_found: "未找到对应的发布仓库或版本标签，请核对上游仓库地址。",
  release_query_failed: "查询发布版本失败，请稍后重试。",
  release_query_invalid: "发布查询参数无效，请检查请求参数或更新 Weir。",
  release_rate_limited: "GitHub API 触发限流，请稍后再试。",
  release_read_failed: "读取发布源响应中断，请稍后重试。",
  release_redirect_rejected: "发布源重定向目标被拒绝，请检查代理或镜像配置。",
  release_response_invalid: "发布源返回的数据格式无效，这不是临时网络故障，请检查代理/镜像或更新 Weir。",
  release_response_too_large: "发布源响应超出大小限制，这不是临时网络故障，不会自动重试；请减少单页拉取数量或更新 Weir。",
  release_result_invalid: "发布结果校验未通过，请检查上游发布数据或更新 Weir。",
  release_result_ownership_invalid: "发布结果归属校验未通过，已拒绝使用该响应。",
  release_result_too_large: "发布结果超出大小限制，这不是临时网络故障，不会自动重试；请更新 Weir 或手动指定版本。",
  release_timeout: "请求发布源超时，请稍后重试。",
  release_tls_failed: "发布源 TLS 校验失败，请检查 VPS 时间与证书链。",
  relay_node_no_public_probe: "中转节点不开放公网探测。",
  reset_failed: "重置失败，请稍后重试。",
  resource_not_found: "未找到对应的资源。",
  response_encoding_failed: "响应编码失败，请查看中心日志。",
  revision_conflict: "配置已被其他操作修改，请刷新后重试。",
  save_edge_feed_failed: "保存优选源失败，请检查输入与服务状态。",
  save_edge_pool_failed: "保存优选池失败，请检查输入与服务状态。",
  save_failed: "保存失败，请检查输入与服务状态后重试。",
  scout_gate_cannot_host_nodes: "侦察角色的 VPS 不能承载代理节点。",
  secret_not_found: "未找到对应的密钥或凭据记录。",
  session_directory_unavailable: "登录会话列表暂不可用，请稍后重试。",
  setup_required: "控制中心尚未完成初始化，请先完成安装向导。",
  setup_unavailable: "初始化状态暂不可用，请稍后重试。",
  source_exit_failed: "解析或应用出口来源失败，请检查出口配置。",
  source_refresh_failed: "刷新订阅源失败，请检查源地址与网络连通性。",
  sub_override_clear_failed: "配置已保存，但取消订阅快照覆盖失败，请稍后手动取消覆盖。",
  subscription_no_authorized_nodes: "当前订阅组没有已授权的可用节点。",
  subscription_no_nodes: "当前订阅没有可输出的代理节点。",
  subscription_probe_failed: "订阅探测失败，请检查节点与网络连通性。",
  subscription_run_not_found: "未找到对应的订阅执行记录。",
  subscription_unavailable: "订阅服务暂不可用，请稍后重试。",
  sync_edge_feed_failed: "同步优选源失败，请检查源地址与网络状态。",
  system_exit: "系统内置出口不可删除或修改。",
  task_activity_unavailable: "无法读取任务活动记录，请稍后重试。",
  task_cancelled: "查询任务已取消。",
  task_not_cancellable: "该任务当前状态不支持取消。",
  task_not_found: "未找到对应的任务记录。",
  task_statistics_unavailable: "无法读取任务统计信息，请稍后重试。",
  task_timeout: "任务执行超时，请稍后重试。",
  tasks_unavailable: "任务记录暂不可用，请稍后重试。",
  totp_disabled: "当前账号尚未启用二次验证。",
  transition_candidate_failed: "更新优选候选状态失败，请稍后重试。",
  unauthorized: "登录状态已失效，请重新登录。",
  update_candidate_failed: "更新优选候选信息失败，请稍后重试。",
  update_check_unavailable: "版本更新检查暂不可用，请稍后重试。",
  update_failed: "更新失败，请检查输入与服务状态后重试。",
  upstream_unavailable: "上游服务暂不可用，请稍后重试。",
  view_edge_pool_failed: "无法查看优选池状态，请稍后重试。",
  worker_policy_invalid: "执行端策略配置无效，请检查参数后重试。",
  worker_policy_unavailable: "执行端策略暂不可用，请稍后重试。",

  // 客户端通道：配对、鉴权、遥测与诊断
  invalid_device: "设备信息无效，请检查名称、平台与公钥格式。",
  signature_invalid: "设备签名校验失败，请确认设备密钥与配对码匹配。",
  pair_code_invalid: "配对码无效、已使用或已过期，请重新生成。",
  device_already_registered: "这台设备公钥已经绑定，无需重复配对。",
  client_connections_exhausted: "同时在线的客户端长轮询连接已达上限，请稍后重试。",
  telemetry_field_forbidden: "遥测上报包含禁止的字段，已拒绝写入。",
  invalid_telemetry: "遥测数据格式或范围无效，已拒绝写入。",
  telemetry_rate_limited: "遥测上报过于频繁，请稍后再试。",
  diagnose_result_invalid: "诊断结果格式无效，未保存。",
  diagnose_not_found: "未找到对应的诊断请求或已过期。",
  client_auth_missing: "缺少客户端设备签名请求头。",
  client_clock_skew: "设备时间与中心偏差超过 2 分钟，请校准系统时间。",
  client_nonce_replayed: "检测到重复的请求随机串，已拒绝。",
  client_device_revoked: "这台客户端设备已被撤销，请重新配对。",
  client_device_not_found: "客户端设备不存在或无权访问。",
  diagnose_not_allowed: "不支持的诊断操作。",
};
// 保留错误码与 HTTP 状态，调用方可按冲突码分支；toString 只返回中文文案，兼容 String(e) 的旧用法。
export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  // extra：错误里除 code / message / detail 以外的字段（如类型出口逐个节点的失败原因）
  readonly extra: Record<string, unknown>;
  constructor(
    message: string,
    code: string,
    status: number,
    extra: Record<string, unknown> = {},
  ) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
    this.extra = extra;
  }
  get conflict() {
    return this.status === 409 || this.code.endsWith("_changed");
  }
  override toString() {
    return this.message;
  }
}

export function isConflict(e: unknown) {
  return e instanceof ApiError && e.conflict;
}

export function isTransient(e: unknown) {
  if (e instanceof ApiError) {
    if (e.extra?.retryable === false) return false;
    if (e.status === 0) return true;
    if (e.status === 502 || e.status === 503) {
      return e.code === "upstream_unavailable" || e.extra?.retryable === true;
    }
    return false;
  }
  return e instanceof TypeError || e instanceof DOMException && (e.name === "NetworkError" || e.name === "AbortError");
}

// 表单错误：错误码能对应到字段的标在该字段下方（<Form errors> 按 name 分发），其余显示在表单底部。
export type FormError<K extends string> = { field?: K; message: string };
export function formError<K extends string>(e: unknown, fields: Partial<Record<string, K>>): FormError<K> {
  return { field: e instanceof ApiError ? fields[e.code] : undefined, message: e instanceof Error ? e.message : String(e) };
}
// FormError → <Form errors>
export function fieldErrors<K extends string>(e: FormError<K> | null | undefined): Partial<Record<K, string>> | undefined {
  return e?.field ? ({ [e.field]: e.message } as Partial<Record<K, string>>) : undefined;
}
// 重新验证身份（当前密码 + 二次验证码）的错误码 → 字段
export const reauthFields = {
  password_required: "password",
  second_factor_required: "code",
  invalid_second_factor: "code",
  invalid_code: "code",
} as const;

// 没有中心错误码的 5xx：反代或开发代理那一层的错误，说清楚是哪一层、操作可能处在什么状态。
function upstreamMessage(status: number) {
  if (status === 504)
    return "反代等中心的回应超时了（nginx 默认 60 秒），中心可能还在执行这次操作；请刷新后核对结果，不要直接重试。";
  if (status === 502) return "反代连不上中心（HTTP 502）：中心可能正在重启，请稍后重试。";
  return `服务暂时不可用（HTTP ${status}），请稍后重试。`;
}

// 本地文案与服务端说明合在一起；一方已经包含另一方时只保留较完整的那段，不拼成「A（A，……）」
function joinMessage(base: string, detail: string) {
  if (!detail) return base;
  const core = base.replace(/[。.]$/, "");
  if (detail.includes(core)) return detail;
  if (base.includes(detail)) return base;
  return `${core}：${detail}`;
}

// errorFrom 把中心的错误响应换成 ApiError（同步返回与后台任务的结果共用）。
export function errorMessage(code: string): string {
  return messages[code] ?? `操作失败（${code}），请检查输入与服务状态后重试。`;
}

// 把接口正文或历史字段里直接保存的错误码（如 source_url_private）翻译成中文文案；已是自然语言或未收录时原样返回。
export function translateErrorCode(raw: string): string {
  const key = raw.trim();
  if (!key) return raw;
  return Object.prototype.hasOwnProperty.call(messages, key) ? messages[key] : raw;
}

let unauthorizedHandler: ((err: ApiError) => void) | null = null;
let unauthorizedFired = false;

export function setUnauthorizedHandler(fn: ((err: ApiError) => void) | null) {
  unauthorizedHandler = fn;
  if (!fn) unauthorizedFired = false;
}

export function resetUnauthorizedGuard() {
  unauthorizedFired = false;
}

function isAuthBypassPath(path: string): boolean {
  const clean = path.split("?")[0];
  return (
    clean.startsWith("/auth/") ||
    clean.startsWith("/setup/") ||
    clean === "/public" ||
    clean.startsWith("/pages/") ||
    clean === "/brand" ||
    clean === "/logo" ||
    clean === "/ip"
  );
}

export function errorFrom(path: string, status: number, data: any): ApiError {
  if (status >= 500 && (!data?.error?.code || (data.error.code === "upstream_unavailable" && !data?.error?.detail))) return new ApiError(upstreamMessage(status), "upstream_unavailable", status);
  const code = String(data?.error?.code ?? "http_" + status);
  const base = errorMessage(code);
  const message = joinMessage(base, data?.error?.detail ? String(data.error.detail) : "");
  // 页面感知：dsh 能看到最近一次失败提示（上报 / 轮询本身的失败不算）。
  if (!path.startsWith("/admin/dsh/context") && !path.startsWith("/admin/dsh/navigation")) reportError(code, message);
  const { code: _c, message: _m, detail: _d, ...extra } = (data?.error ?? {}) as Record<string, unknown>;
  const err = new ApiError(message, code, status, extra);
  if (status === 401 && !isAuthBypassPath(path) && !unauthorizedFired && unauthorizedHandler) {
    unauthorizedFired = true;
    unauthorizedHandler(err);
  }
  return err;
}

// clause：把错误说明嵌进一句话时用（去掉末尾的句号，由外面的句子收尾）
export const clause = (e: unknown) => (e instanceof Error ? e.message : String(e)).replace(/[。.！!]+$/, "");

// ApiOptions：token 是初始化凭证；onJob 收到转成后台任务的操作（等待行据此显示步骤、日志与取消）。
export type ApiOptions = { token?: string; onJob?: (j: Job) => void; traceId?: string; download?: boolean; passkeyToken?: string; signal?: AbortSignal };

const traceHex = (bytes: number) => Array.from(crypto.getRandomValues(new Uint8Array(bytes)), (v) => v.toString(16).padStart(2, "0")).join("");

// 可能超过反代时限的操作在中心转成后台任务（返回 202 和 kind 为 action 的任务）：这里等它结束，
// 把任务的结果当作原本的响应返回或抛出，调用方与同步返回时一样处理。其他 202（下载、SSH 安装）原样返回。
async function settle(path: string, first: Job, onJob?: (j: Job) => void) {
  onJob?.(first);
  const j = await awaitJob(first, onJob);
  const res = (j.result ?? {}) as { status?: number; body?: any };
  if (j.status === "cancelled") throw new ApiError(j.error || "已取消。", "job_cancelled", 409);
  if (!res.status) throw new ApiError(j.error || "操作没有完成。", "internal_error", 500);
  if (res.status >= 400) throw errorFrom(path, res.status, res.body);
  if (j.status === "failed") {
    const body = res.body && typeof res.body === "object" ? (res.body as Record<string, any>) : null;
    const reasons: string[] = [];
    const pushReason = (v: unknown) => {
      if (typeof v !== "string") return;
      const trimmed = v.trim();
      if (trimmed && !reasons.includes(trimmed)) reasons.push(trimmed);
    };
    const edgeResults =
      body?.edge_results && typeof body.edge_results === "object"
        ? (body.edge_results as Record<string, any>)
        : body?.test?.edge_results && typeof body.test.edge_results === "object"
          ? (body.test.edge_results as Record<string, any>)
          : null;
    if (edgeResults) {
      for (const item of Object.values(edgeResults)) {
        if (item && typeof item === "object" && item.status === "failed") {
          pushReason(item.why || item.tcp?.why || item.udp?.why);
        }
      }
    }
    if (body?.test && typeof body.test === "object" && body.test.status === "failed") {
      pushReason(body.test.why || body.test.tcp?.why || body.test.udp?.why);
    }
    if (reasons.length === 0) {
      pushReason(body?.probe_why);
      pushReason(body?.why);
    }
    const detail = reasons.join("；");
    const base = (j.error || "操作没有完成。").replace(/\n+/g, "；").trim();
    const message = detail ? joinMessage(base, detail) : base;
    if (!path.startsWith("/admin/dsh/context") && !path.startsWith("/admin/dsh/navigation")) {
      reportError("job_failed", message);
    }
    const extra: Record<string, unknown> = {
      job_id: j.id,
      job_status: j.status,
      ...(j.error ? { job_error: j.error } : {}),
      ...(detail ? { probe_why: detail } : {}),
      ...(body ? { body } : {}),
    };
    throw new ApiError(message, "job_failed", res.status, extra);
  }
  return res.body ?? null;
}

export async function api(
  path: string,
  method = "GET",
  body?: unknown,
  opts?: string | ApiOptions,
) {
  const { token, onJob, traceId, download, passkeyToken, signal } = typeof opts === "string" ? { token: opts } : (opts ?? {});
  const operationTrace = traceId ?? guideTraceId() ?? traceHex(16);
  let res: Response;
  try {
    res = await fetch("/api/v1" + path, {
      method,
      credentials: "same-origin",
      signal,
      headers: {
        "Content-Type": "application/json",
        traceparent: `00-${operationTrace}-${traceHex(8)}-01`,
        ...(token ? { Authorization: "Bearer " + token } : {}),
        ...(passkeyToken ? { "X-Passkey-Token": passkeyToken } : {}),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    if (signal?.aborted) throw signal.reason ?? new DOMException("请求已取消", "AbortError");
    guideRequest(operationTrace, path, method, 0);
    throw new ApiError("无法连接控制中心，请检查网络后重试。", "network_unreachable", 0);
  }
  if (res.ok && download && res.headers.get("content-type")?.startsWith("application/zip")) {
    try {
      const blob = await res.blob();
      guideRequest(operationTrace, path, method, res.status);
      return blob;
    } catch {
      if (signal?.aborted) throw signal.reason ?? new DOMException("请求已取消", "AbortError");
      guideRequest(operationTrace, path, method, 0);
      throw new ApiError("读取诊断包时连接中断，请重试导出。", "network_interrupted", 0);
    }
  }
  let text: string;
  try { text = await res.text(); }
  catch {
    if (signal?.aborted) throw signal.reason ?? new DOMException("请求已取消", "AbortError");
    guideRequest(operationTrace, path, method, 0);
    throw new ApiError("读取中心响应时连接中断，请恢复后核对操作结果。", "network_interrupted", 0);
  }
  let data: any = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      guideRequest(operationTrace, path, method, res.ok ? 0 : res.status);
      // 反代错误页等非 JSON 响应：不把 SyntaxError 暴露给用户
      if (res.ok) throw new ApiError(errorMessage("invalid_response"), "invalid_response", res.status);
      throw new ApiError(upstreamMessage(res.status), "upstream_unavailable", res.status);
    }
  }
  if (!res.ok) { guideRequest(operationTrace, path, method, res.status); throw errorFrom(path, res.status, data); }
  if (res.status === 202 && data?.job?.kind === "action") {
    guideRequest(operationTrace, path, method, 202);
    try {
      const result = await settle(path, data.job as Job, onJob);
      guideRequest(operationTrace, path, method, result?.pending ? 202 : 200);
      return result;
    } catch (error) {
      guideRequest(operationTrace, path, method, error instanceof ApiError ? error.status : 0);
      throw error;
    }
  }
  guideRequest(operationTrace, path, method, data?.pending ? 202 : res.status);
  if (res.status === 202 && data?.job && operationTrace === guideTraceId()) {
    void awaitJob(data.job as Job).then(job => guideRequest(operationTrace, path, method, job.status === "done" ? 200 : 409), () => guideRequest(operationTrace, path, method, 0));
  }
  return data;
}
