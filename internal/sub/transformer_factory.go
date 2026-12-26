package sub

import (
	"errors"
	"strings"

	js "github.com/shusfun/weir/internal/sub/jscompat"
	"github.com/shusfun/weir/internal/subout"
)

// 移植自 builtin-egern-generator.js 与 transformer-factory.js

// GenerateBuiltinEgernConfig 对应 generateBuiltinEgernConfig：以内置极简模板渲染 Egern 配置。
func GenerateBuiltinEgernConfig(nodeList string, options *js.Object) (string, error) {
	if options == nil {
		options = js.NewObject()
	}
	tpl := GetBuiltinTemplate("clash_weir_minimal")
	if tpl == nil {
		tpl = GetBuiltinTemplate("clash_acl4ssr_lite")
	}
	if tpl == nil || tpl.Content == "" {
		return "", errors.New("No builtin template available for Egern")
	}
	return RenderEgernFromIniTemplate(tpl.Content, js.Obj(
		"nodeList", nodeList,
		"fileName", js.Or(options.Get("fileName"), "Weir"),
		"targetFormat", "egern",
		"ruleLevel", js.Or(options.Get("ruleLevel"), "std"),
		"interval", js.Or(options.Get("interval"), 86400.0),
		"managedConfigUrl", js.Or(options.Get("managedConfigUrl"), ""),
		"skipCertVerify", options.Get("skipCertVerify"),
		"enableUdp", options.Get("enableUdp"),
		"enableTfo", options.Get("enableTfo"),
		"addFlagEmoji", options.Get("addFlagEmoji"),
	))
}

// TransformBuiltinSubscription 对应 transformBuiltinSubscription：按目标格式选择内置生成器。
// 不支持的目标返回 ok=false（对应 null）；sing-box 与 egern 返回兼容告警列表。
func TransformBuiltinSubscription(nodeList string, targetFormat string, options *js.Object) (string, []subout.RuleImpact, bool, error) {
	normalized := js.ToLower(targetFormat)
	key := normalized
	if strings.HasPrefix(normalized, "surge&ver=") {
		key = "surge"
	}
	switch key {
	case "clash":
		return GenerateBuiltinClashConfig(nodeList, options), nil, true, nil
	case "surge":
		return GenerateBuiltinSurgeConfig(nodeList, options), nil, true, nil
	case "loon":
		return GenerateBuiltinLoonConfig(nodeList, options), nil, true, nil
	case "quanx":
		return GenerateBuiltinQuanxConfig(nodeList, options), nil, true, nil
	case "singbox", "sing-box":
		out, warnings := GenerateBuiltinSingboxConfig(nodeList, options)
		return out, warnings, true, nil
	case "egern":
		out, err := GenerateBuiltinEgernConfig(nodeList, options)
		if err != nil {
			return out, nil, true, err
		}
		return out, subout.EgernNodeListWarnings(cleanControlChars(nodeList)), true, nil
	}
	return "", nil, false, nil
}
