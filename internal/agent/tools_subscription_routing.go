package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (r *CapabilityRegistry) execSubRoutingSave(
	ctx context.Context,
	sessionID, runID string,
	args map[string]any,
	start time.Time,
) (toolExecOutcome, error) {
	if r.subscriptionPort == nil {
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("subscription manager unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(stringArg(args, "action")))
	if action == "" {
		if hasAnyRoutingPatchKey(args) {
			action = "patch"
		} else {
			action = "save"
		}
	}
	switch action {
	case "delete":
		id := nonEmptyStr(stringArg(args, "id"), nonEmptyStr(stringArg(args, "routingProfileId"), stringArg(args, "profileId")))
		if id == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: id is required to delete routing profile")
		}
		if id == "rp_official_tiered" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: built-in official routing profile rp_official_tiered cannot be deleted")
		}
		summary := fmt.Sprintf("Delete routing profile %q", id)
		cmd := fmt.Sprintf("sub_routing_save delete id=%s", id)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_routing_save", summary, cmd, map[string]any{
			"action": "delete",
			"id":     id,
		}, map[string]any{"action": "delete", "id": id}, start)

	case "patch":
		profileID := nonEmptyStr(stringArg(args, "id"), nonEmptyStr(stringArg(args, "routingProfileId"), stringArg(args, "profileId")))
		if profileID == "" {
			profileID = "rp_official_tiered"
		}
		normPatch, patchSummaryParts, perr := r.validateAndNormalizeRoutingPatch(ctx, profileID, args)
		if perr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, perr
		}
		summary := fmt.Sprintf("Patch routing profile %q (%s)", profileID, strings.Join(patchSummaryParts, ", "))
		cmd := fmt.Sprintf("sub_routing_save patch id=%s ops=%s", profileID, strings.Join(patchSummaryParts, "+"))
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_routing_save", summary, cmd, map[string]any{
			"action": "patch",
			"id":     profileID,
			"patch":  normPatch,
		}, map[string]any{
			"action": "patch",
			"id":     profileID,
			"ops":    patchSummaryParts,
		}, start)

	case "save":
		name := stringArg(args, "name")
		id := nonEmptyStr(stringArg(args, "id"), stringArg(args, "routingProfileId"))
		if name == "" && id == "" {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: sub_routing_save requires name")
		}
		rawFinal := strings.TrimSpace(stringArg(args, "finalSlot"))
		if rawFinal == "" {
			rawFinal = "proxy"
		}
		customGroupIDs := extractPolicyGroupIDsFromAny(args["policyGroups"])
		finalSlot, ferr := normalizeRoutingSlot(rawFinal, customGroupIDs)
		if ferr != nil {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, fmt.Errorf("INVALID_ARGS: invalid finalSlot %q", rawFinal)
		}
		if l0, ok := args["l0Baseline"].(map[string]any); ok {
			if mtu := intArg(l0, "mobileMtu", 0); mtu != 0 && (mtu < 1280 || mtu > 1500) {
				return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: l0Baseline.mobileMtu must be in [1280..1500]")
			}
		}
		if tplPath := stringArg(args, "customTemplatePath"); tplPath != "" && strings.Contains(tplPath, "..") {
			return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()}, errors.New("INVALID_ARGS: customTemplatePath must not contain path traversal (..)")
		}
		profileObj := map[string]any{
			"id":                 id,
			"name":               name,
			"description":        stringArg(args, "description"),
			"finalSlot":          finalSlot,
			"customTemplatePath": stringArg(args, "customTemplatePath"),
		}
		if v, ok := args["policyGroups"]; ok {
			profileObj["policyGroups"] = v
		}
		if v, ok := args["scenarioPresets"]; ok {
			profileObj["scenarioPresets"] = v
		}
		if v, ok := args["l0Baseline"]; ok {
			profileObj["l0Baseline"] = v
		}
		if v, ok := args["l1CustomRules"]; ok {
			profileObj["l1CustomRules"] = v
		}
		if v, ok := args["l2RuleSets"]; ok {
			profileObj["l2RuleSets"] = v
		}
		summary := fmt.Sprintf("Save tiered routing profile %q (final=%s)", nonEmptyStr(name, id), finalSlot)
		cmd := fmt.Sprintf("sub_routing_save save name=%q finalSlot=%s", nonEmptyStr(name, id), finalSlot)
		return r.createManagedHITLProposal(ctx, sessionID, runID, "sub_routing_save", summary, cmd, map[string]any{
			"action":  "save",
			"profile": profileObj,
		}, map[string]any{"action": "save", "name": name, "finalSlot": finalSlot}, start)

	default:
		return toolExecOutcome{DurationMs: time.Since(start).Milliseconds()},
			fmt.Errorf("INVALID_ARGS: unsupported sub_routing_save action %q (must be patch|save|delete)", action)
	}
}

func hasAnyRoutingPatchKey(args map[string]any) bool {
	for _, k := range []string{"addRules", "removeRuleIds", "upsertGroups", "removeGroupIds", "setGroupDefault", "toggleScenarios", "dnsBaselinePatch"} {
		if v, ok := args[k]; ok && v != nil {
			return true
		}
	}
	return false
}

var builtinRoutingScenarioIDs = map[string]bool{
	"sc_remote_desktop": true,
	"sc_wechat_meeting": true,
	"sc_cn_mirrors":     true,
	"sc_claude":         true,
	"sc_ai_split":       true,
	"sc_dev_dl":         true,
	"sc_cn_base":        true,
}

func defaultOfficialPolicyGroups() []map[string]any {
	return []map[string]any{
		{"id": "proxy", "name": "日常", "nameEn": "Daily", "description": "普通海外网站默认兜底出口", "descriptionEn": "Default outbound for general global sites", "role": "proxy"},
		{"id": "strict", "name": "Claude", "nameEn": "Claude", "description": "严选独立出口防风控，禁止外部机场订阅混入", "descriptionEn": "Dedicated anti-risk exit; external subscriptions blocked", "role": "strict", "strictNoExternalSub": true},
		{"id": "quality", "name": "AI", "nameEn": "AI", "description": "ChatGPT / Gemini / Cursor 等主流 AI 平台", "descriptionEn": "ChatGPT / Gemini / Cursor & mainstream AI services", "role": "quality"},
		{"id": "download", "name": "下载", "nameEn": "Download", "description": "GitHub / Docker / 模型权重与大体积下载", "descriptionEn": "GitHub / Docker / model weights & bulk downloads", "role": "download"},
		{"id": "relay", "name": "中转", "nameEn": "Relay", "description": "为静态住宅与链式节点提供共用加密前置跳板", "descriptionEn": "Shared encrypted transit hop for static residential & chained nodes", "role": "relay"},
	}
}

func defaultOfficialScenarios() []map[string]any {
	return []map[string]any{
		{
			"id": "sc_remote_desktop", "name": "远程桌面强制直连 (ToDesk / 向日葵 / RustDesk)", "nameEn": "Remote Desktop Direct (ToDesk / Sunlogin / RustDesk)",
			"enabled": true, "slot": "direct",
			"domains":             []string{"todesk.com", "oray.com", "oray.net", "sunlogin.oray.com", "rustdesk.com"},
			"processNames":        []string{"ToDesk.exe", "ToDesk_Service.exe", "SunloginClient.exe", "rustdesk.exe"},
			"sniffExcludeDomains": []string{"todesk.com", "oray.com", "oray.net", "rustdesk.com"},
		},
		{
			"id": "sc_wechat_meeting", "name": "国内即时通讯与会议直连 (微信 / 腾讯会议 / 飞书)", "nameEn": "Domestic IM & Conferencing Direct (WeChat / Tencent Meeting / Feishu)",
			"enabled": true, "slot": "direct",
			"domains":             []string{"weixin.qq.com", "wechat.com", "qpic.cn", "wemeet.qq.com", "meeting.tencent.com", "feishu.cn", "larksuite.com", "push.apple.com"},
			"processNames":        []string{"Weixin.exe", "WeChat.exe", "wemeetapp.exe", "Feishu.exe"},
			"sniffExcludeDomains": []string{"weixin.qq.com", "wechat.com", "wemeet.qq.com", "feishu.cn", "push.apple.com", "telegram.org", "t.me"},
		},
		{
			"id": "sc_cn_mirrors", "name": "国内开发镜像源直连 (npmmirror / 清华 TUNA / 中科大)", "nameEn": "Domestic Dev Mirrors Direct (npmmirror / TUNA / USTC)",
			"enabled": true, "slot": "direct",
			"domains": []string{"registry.npmmirror.com", "npmmirror.com", "mirrors.tuna.tsinghua.edu.cn", "mirrors.ustc.edu.cn", "mirrors.aliyun.com", "rsproxy.cn", "pub.flutter-io.cn", "storage.flutter-io.cn", "goproxy.cn"},
		},
		{
			"id": "sc_claude", "name": "Claude 独立防风控通道", "nameEn": "Claude Dedicated Anti-Risk Channel",
			"enabled": true, "slot": "strict",
			"domains":             []string{"claude.ai", "anthropic.com", "claude.com", "claudeusercontent.com"},
			"processNames":        []string{"claude.exe", "Claude.exe"},
			"ruleSetTags":         []string{"geosite-anthropic"},
			"sniffExcludeDomains": []string{"claude.ai", "anthropic.com", "claudeusercontent.com"},
		},
		{
			"id": "sc_ai_split", "name": "主流 AI 自动剥离模型大文件下载", "nameEn": "Mainstream AI with Model Weight Split",
			"enabled": true, "slot": "quality",
			"domains":            []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com", "gemini.google.com", "aistudio.google.com", "generativelanguage.googleapis.com", "cursor.sh", "cursor.com", "cursorapi.com", "perplexity.ai", "x.ai", "grok.com", "huggingface.co"},
			"ruleSetTags":        []string{"geosite-openai", "geosite-google-gemini"},
			"excludeRuleSetTags": []string{"scene-download"},
		},
		{
			"id": "sc_dev_dl", "name": "代码仓库与大体积下载 (GitHub / Docker / HF 权重 / Steam)", "nameEn": "Code Registries & Bulk Downloads (GitHub / Docker / HF Weights / Steam)",
			"enabled": true, "slot": "download",
			"domains":     []string{"hf.co", "cdn-lfs.huggingface.co", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "ghcr.io", "registry-1.docker.io", "production.cloudflare.docker.com", "files.pythonhosted.org", "pypi.org", "registry.npmjs.org", "static.crates.io", "crates.io", "steamcontent.com", "steampipe.akamaized.net"},
			"ruleSetTags": []string{"geosite-github", "geosite-docker", "geosite-python", "geosite-npm"},
		},
		{
			"id": "sc_cn_base", "name": "中国大陆域名与 IP 库兜底直连", "nameEn": "Mainland China Geosite & GeoIP Direct",
			"enabled": true, "slot": "direct",
			"ruleSetTags": []string{"geosite-cn", "geoip-cn"},
		},
	}
}

func extractPolicyGroupIDsFromAny(raw any) map[string]string {
	out := map[string]string{}
	for _, g := range toMapSlice(raw) {
		role := strings.ToLower(strings.TrimSpace(stringArg(g, "role")))
		if role == "relay" {
			continue
		}
		gid := nonEmptyStr(stringArg(g, "id"), stringArg(g, "name"))
		if gid == "" {
			continue
		}
		canonical := gid
		switch role {
		case "strict", "quality", "proxy", "download":
			if strings.EqualFold(gid, role) {
				canonical = role
			}
		}
		out[strings.ToLower(gid)] = canonical
		if name := stringArg(g, "name"); name != "" {
			out[strings.ToLower(name)] = canonical
		}
		if nameEN := stringArg(g, "nameEn"); nameEN != "" {
			out[strings.ToLower(nameEN)] = canonical
		}
	}
	return out
}

func normalizeRoutingSlot(raw string, customGroups map[string]string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, ",\r\n\x00") {
		return "", fmt.Errorf("INVALID_ARGS: invalid routing target slot %q", raw)
	}
	low := strings.ToLower(s)
	switch low {
	case "strict", "claude":
		return "strict", nil
	case "quality", "ai":
		return "quality", nil
	case "proxy", "daily", "日常":
		return "proxy", nil
	case "download", "下载":
		return "download", nil
	case "direct", "直连", "本机直连":
		return "direct", nil
	case "block", "reject", "拦截":
		return "block", nil
	}
	if customGroups != nil {
		if resolved, ok := customGroups[low]; ok && resolved != "" {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("INVALID_ARGS: unknown routing target slot/group %q", raw)
}

func normalizeRoutingMatchType(raw string) (string, error) {
	mt := strings.ToLower(strings.TrimSpace(raw))
	switch mt {
	case "domain", "domain_suffix", "domain_keyword", "ip_cidr", "geosite", "geoip", "process_name", "process_path":
		return mt, nil
	default:
		return "", fmt.Errorf("INVALID_ARGS: unsupported routing rule matchType %q", raw)
	}
}

func (r *CapabilityRegistry) validateAndNormalizeRoutingPatch(
	ctx context.Context,
	profileID string,
	args map[string]any,
) (map[string]any, []string, error) {
	knownGroups := extractPolicyGroupIDsFromAny(defaultOfficialPolicyGroups())
	knownScenarios := map[string]bool{}
	for k := range builtinRoutingScenarioIDs {
		knownScenarios[k] = true
	}

	if r.subscriptionPort != nil {
		if ov, oerr := r.subscriptionPort.GetOverview(ctx); oerr == nil {
			if existing := findRoutingProfileInOverview(ov, profileID); existing != nil {
				for k, v := range extractPolicyGroupIDsFromAny(existing["policyGroups"]) {
					knownGroups[k] = v
				}
				for _, sc := range extractMapSlice(existing, "scenarioPresets") {
					if sid := stringArg(sc, "id"); sid != "" {
						knownScenarios[sid] = true
					}
				}
			}
		}
	}

	patchOut := map[string]any{}
	var ops []string

	// 1. upsertGroups (processed first so addRules / setGroupDefault / finalSlot in the same patch can target newly added groups!)
	if rawUpsert, has := args["upsertGroups"]; has && rawUpsert != nil {
		groupMaps := toMapSlice(rawUpsert)
		if len(groupMaps) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: upsertGroups must be a non-empty array of group objects")
		}
		cleanGroups := make([]map[string]any, 0, len(groupMaps))
		for idx, gm := range groupMaps {
			name := strings.TrimSpace(stringArg(gm, "name"))
			gid := strings.TrimSpace(nonEmptyStr(stringArg(gm, "id"), name))
			if gid == "" || strings.ContainsAny(gid, ",\r\n\x00") {
				return nil, nil, fmt.Errorf("INVALID_ARGS: upsertGroups[%d] requires a valid id or name", idx)
			}
			if name == "" {
				name = gid
			}
			role := strings.ToLower(strings.TrimSpace(stringArg(gm, "role")))
			if role == "" {
				role = "custom"
			}
			switch role {
			case "strict", "quality", "proxy", "download", "custom", "relay":
			default:
				return nil, nil, fmt.Errorf("INVALID_ARGS: upsertGroups[%d] unsupported role %q", idx, role)
			}
			cg := map[string]any{
				"id":                  gid,
				"name":                name,
				"nameEn":              strings.TrimSpace(stringArg(gm, "nameEn")),
				"description":         strings.TrimSpace(stringArg(gm, "description")),
				"descriptionEn":       strings.TrimSpace(stringArg(gm, "descriptionEn")),
				"role":                role,
				"defaultNodeId":       strings.TrimSpace(nonEmptyStr(stringArg(gm, "defaultNodeId"), stringArg(gm, "nodeId"))),
				"strictNoExternalSub": boolArg(gm, "strictNoExternalSub"),
			}
			cleanGroups = append(cleanGroups, cg)
			if role != "relay" {
				knownGroups[strings.ToLower(gid)] = gid
				knownGroups[strings.ToLower(name)] = gid
				if nen := stringArg(cg, "nameEn"); nen != "" {
					knownGroups[strings.ToLower(nen)] = gid
				}
			}
		}
		patchOut["upsertGroups"] = cleanGroups
		ops = append(ops, fmt.Sprintf("upsertGroups(%d)", len(cleanGroups)))
	}

	// 2. removeGroupIds
	if rmGroups := stringSliceArg(args, "removeGroupIds"); len(rmGroups) > 0 {
		for _, gid := range rmGroups {
			switch strings.ToLower(strings.TrimSpace(gid)) {
			case "proxy", "strict", "quality", "download", "relay", "日常", "claude", "ai", "下载", "中转":
				return nil, nil, fmt.Errorf("INVALID_ARGS: built-in policy group %q cannot be removed", gid)
			}
		}
		patchOut["removeGroupIds"] = rmGroups
		ops = append(ops, fmt.Sprintf("removeGroupIds(%d)", len(rmGroups)))
	}

	// 3. setGroupDefault (map {"Claude": "node-1"} OR array [{"groupId": "Claude", "defaultNodeId": "node-1"}])
	if rawSetDef, has := args["setGroupDefault"]; has && rawSetDef != nil {
		defMap := map[string]string{}
		switch tv := rawSetDef.(type) {
		case map[string]any:
			for k, v := range tv {
				gk := strings.TrimSpace(k)
				if gk != "" {
					defMap[gk] = strings.TrimSpace(fmt.Sprint(v))
				}
			}
		default:
			for _, item := range toMapSlice(rawSetDef) {
				gk := nonEmptyStr(stringArg(item, "groupId"), nonEmptyStr(stringArg(item, "id"), stringArg(item, "group")))
				nv := nonEmptyStr(stringArg(item, "defaultNodeId"), stringArg(item, "nodeId"))
				if gk != "" {
					defMap[gk] = nv
				}
			}
		}
		if len(defMap) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: setGroupDefault cannot be empty")
		}
		patchOut["setGroupDefault"] = defMap
		ops = append(ops, fmt.Sprintf("setGroupDefault(%d)", len(defMap)))
	}

	// 4. addRules
	if rawAddRules, has := args["addRules"]; has && rawAddRules != nil {
		ruleMaps := toMapSlice(rawAddRules)
		if len(ruleMaps) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: addRules must be a non-empty array of rule objects")
		}
		cleanRules := make([]map[string]any, 0, len(ruleMaps))
		for idx, rm := range ruleMaps {
			mt, mterr := normalizeRoutingMatchType(stringArg(rm, "matchType"))
			if mterr != nil {
				return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d]: %v", idx, mterr)
			}
			vals := stringSliceArg(rm, "values")
			if len(vals) == 0 {
				if singleVal := strings.TrimSpace(stringArg(rm, "value")); singleVal != "" {
					vals = []string{singleVal}
				}
			}
			cleanVals := make([]string, 0, len(vals))
			for _, v := range vals {
				cv := strings.TrimSpace(v)
				if cv == "" {
					continue
				}
				if strings.ContainsAny(cv, ",\r\n\x00") {
					return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d] value %q cannot contain commas or control characters", idx, cv)
				}
				cleanVals = append(cleanVals, cv)
			}
			if len(cleanVals) == 0 {
				return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d] requires non-empty values", idx)
			}
			rawSlot := nonEmptyStr(stringArg(rm, "slot"), nonEmptyStr(stringArg(rm, "target"), stringArg(rm, "group")))
			slot, serr := normalizeRoutingSlot(rawSlot, knownGroups)
			if serr != nil {
				return nil, nil, fmt.Errorf("INVALID_ARGS: addRules[%d]: %v", idx, serr)
			}
			enabled := true
			if _, hasEn := rm["enabled"]; hasEn {
				enabled = boolArg(rm, "enabled")
			}
			rid := strings.TrimSpace(stringArg(rm, "id"))
			if rid == "" {
				rid = "r1_" + uuid.NewString()[:8]
			}
			cleanRules = append(cleanRules, map[string]any{
				"id":        rid,
				"enabled":   enabled,
				"matchType": mt,
				"values":    cleanVals,
				"slot":      slot,
				"comment":   strings.TrimSpace(stringArg(rm, "comment")),
			})
		}
		patchOut["addRules"] = cleanRules
		ops = append(ops, fmt.Sprintf("addRules(%d)", len(cleanRules)))
	}

	// 5. removeRuleIds
	if rmRules := stringSliceArg(args, "removeRuleIds"); len(rmRules) > 0 {
		patchOut["removeRuleIds"] = rmRules
		ops = append(ops, fmt.Sprintf("removeRuleIds(%d)", len(rmRules)))
	}

	// 6. toggleScenarios (map {"sc_remote_desktop": true} OR array [{"id": "sc_remote_desktop", "enabled": true}])
	if rawScen, has := args["toggleScenarios"]; has && rawScen != nil {
		scenMap := map[string]bool{}
		switch tv := rawScen.(type) {
		case map[string]any:
			for k, v := range tv {
				sk := strings.TrimSpace(k)
				if sk == "" {
					continue
				}
				if !knownScenarios[sk] {
					return nil, nil, fmt.Errorf("INVALID_ARGS: unknown scenario preset id %q", sk)
				}
				b, ok := v.(bool)
				if !ok {
					b = strings.EqualFold(strings.TrimSpace(fmt.Sprint(v)), "true")
				}
				scenMap[sk] = b
			}
		default:
			for _, item := range toMapSlice(rawScen) {
				sk := strings.TrimSpace(stringArg(item, "id"))
				if sk == "" || !knownScenarios[sk] {
					return nil, nil, fmt.Errorf("INVALID_ARGS: unknown scenario preset id %q", sk)
				}
				scenMap[sk] = boolArg(item, "enabled")
			}
		}
		if len(scenMap) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: toggleScenarios cannot be empty")
		}
		patchOut["toggleScenarios"] = scenMap
		ops = append(ops, fmt.Sprintf("toggleScenarios(%d)", len(scenMap)))
	}

	// 7. dnsBaselinePatch
	if rawDNS, has := args["dnsBaselinePatch"]; has && rawDNS != nil {
		dnsMap, ok := rawDNS.(map[string]any)
		if !ok || len(dnsMap) == 0 {
			return nil, nil, errors.New("INVALID_ARGS: dnsBaselinePatch must be a non-empty object")
		}
		cleanDNS := map[string]any{}
		for k, v := range dnsMap {
			switch k {
			case "enableFakeIp", "ecsEvaluate", "predefinedNoErrorAaaa", "rejectQuic", "ruleSetBootstrapDirect",
				"dnsSplitBySlot", "blockAAAA", "blockHttpsSvcb":
				b, ok := v.(bool)
				if !ok {
					return nil, nil, fmt.Errorf("INVALID_ARGS: dnsBaselinePatch.%s must be a boolean", k)
				}
				cleanDNS[k] = b
			case "mobileMtu":
				mtu := intArg(dnsMap, "mobileMtu", 0)
				if mtu < 1280 || mtu > 1500 {
					return nil, nil, errors.New("INVALID_ARGS: dnsBaselinePatch.mobileMtu must be in [1280..1500]")
				}
				cleanDNS["mobileMtu"] = mtu
			default:
				return nil, nil, fmt.Errorf("INVALID_ARGS: unsupported dnsBaselinePatch key %q", k)
			}
		}
		patchOut["dnsBaselinePatch"] = cleanDNS
		ops = append(ops, fmt.Sprintf("dnsBaselinePatch(%d)", len(cleanDNS)))
	}

	// 8. Optional finalSlot / name / description
	if rawFinal := strings.TrimSpace(stringArg(args, "finalSlot")); rawFinal != "" {
		fs, ferr := normalizeRoutingSlot(rawFinal, knownGroups)
		if ferr != nil {
			return nil, nil, ferr
		}
		patchOut["finalSlot"] = fs
		ops = append(ops, "finalSlot="+fs)
	}
	if name := strings.TrimSpace(stringArg(args, "name")); name != "" {
		patchOut["name"] = name
		ops = append(ops, "name")
	}
	if _, hasDesc := args["description"]; hasDesc {
		patchOut["description"] = strings.TrimSpace(stringArg(args, "description"))
		ops = append(ops, "description")
	}

	if len(ops) == 0 {
		return nil, nil, errors.New("INVALID_ARGS: sub_routing_save(action=patch) requires at least one patch operation (addRules, removeRuleIds, upsertGroups, removeGroupIds, setGroupDefault, toggleScenarios, dnsBaselinePatch, or finalSlot)")
	}
	return patchOut, ops, nil
}

func (m *Manager) applyApprovedRoutingPatch(ctx context.Context, profileID string, patch map[string]any) (map[string]any, error) {
	if patch == nil {
		return nil, fmt.Errorf("%w: missing routing patch payload", ErrInvalidInput)
	}
	var overview map[string]any
	if ov, err := m.subscriptionPort.GetOverview(ctx); err == nil {
		overview = ov
	}

	var base map[string]any
	if overview != nil {
		if found := findRoutingProfileInOverview(overview, profileID); found != nil {
			base = deepCloneMap(found)
		}
	}
	if base == nil {
		base = map[string]any{
			"id":        profileID,
			"name":      ternaryStr(profileID == "rp_official_tiered", "官方四层分流", profileID),
			"finalSlot": "proxy",
			"l0Baseline": map[string]any{
				"mobileMtu":      1400,
				"dnsSplitBySlot": true,
				"blockAAAA":      true,
				"blockHttpsSvcb": true,
			},
			"l1CustomRules": []map[string]any{},
			"l2RuleSets":    []map[string]any{},
		}
	}
	if stringArg(base, "id") == "" {
		base["id"] = profileID
	}
	if stringArg(base, "name") == "" {
		base["name"] = ternaryStr(profileID == "rp_official_tiered", "官方四层分流", profileID)
	}
	if stringArg(base, "finalSlot") == "" {
		base["finalSlot"] = "proxy"
	}

	// Resolve node names -> node IDs from overview for ergonomic setGroupDefault / upsertGroups
	resolveNodeRef := func(rawRef string) string {
		clean := strings.TrimSpace(rawRef)
		if clean == "" || strings.EqualFold(clean, "none") || strings.EqualFold(clean, "__none__") || strings.EqualFold(clean, "auto") {
			return ""
		}
		if overview == nil {
			return clean
		}
		nodes := extractMapSlice(overview, "nodes")
		for _, n := range nodes {
			if stringArg(n, "id") == clean {
				return clean
			}
		}
		for _, n := range nodes {
			if strings.EqualFold(stringArg(n, "name"), clean) {
				return stringArg(n, "id")
			}
		}
		return clean
	}

	// 1. Policy groups: upsertGroups / removeGroupIds / setGroupDefault
	_, hasUpsertG := patch["upsertGroups"]
	_, hasRmG := patch["removeGroupIds"]
	_, hasSetDef := patch["setGroupDefault"]
	if hasUpsertG || hasRmG || hasSetDef {
		groups := extractMapSlice(base, "policyGroups")
		if len(groups) == 0 {
			groups = defaultOfficialPolicyGroups()
		}
		if rmIDs := stringSliceArg(patch, "removeGroupIds"); len(rmIDs) > 0 {
			rmSet := map[string]bool{}
			for _, id := range rmIDs {
				rmSet[strings.ToLower(strings.TrimSpace(id))] = true
			}
			filtered := make([]map[string]any, 0, len(groups))
			for _, g := range groups {
				if rmSet[strings.ToLower(stringArg(g, "id"))] || rmSet[strings.ToLower(stringArg(g, "name"))] {
					continue
				}
				filtered = append(filtered, g)
			}
			groups = filtered
		}
		for _, ug := range extractMapSlice(patch, "upsertGroups") {
			ugCopy := cloneStringAnyMap(ug)
			if defNode := stringArg(ugCopy, "defaultNodeId"); defNode != "" {
				ugCopy["defaultNodeId"] = resolveNodeRef(defNode)
			}
			ugID := strings.ToLower(stringArg(ugCopy, "id"))
			ugName := strings.ToLower(stringArg(ugCopy, "name"))
			replaced := false
			for i, eg := range groups {
				if (ugID != "" && strings.ToLower(stringArg(eg, "id")) == ugID) ||
					(ugName != "" && strings.ToLower(stringArg(eg, "name")) == ugName) {
					groups[i] = ugCopy
					replaced = true
					break
				}
			}
			if !replaced {
				// Insert custom groups right before "relay" ("中转") if present so Relay stays cleanly at the end
				relayIdx := -1
				for i, eg := range groups {
					if strings.EqualFold(stringArg(eg, "role"), "relay") || strings.EqualFold(stringArg(eg, "id"), "relay") {
						relayIdx = i
						break
					}
				}
				if relayIdx >= 0 {
					groups = append(groups[:relayIdx], append([]map[string]any{ugCopy}, groups[relayIdx:]...)...)
				} else {
					groups = append(groups, ugCopy)
				}
			}
		}
		if defRaw, ok := patch["setGroupDefault"].(map[string]any); ok {
			for gKey, nVal := range defRaw {
				lowKey := strings.ToLower(strings.TrimSpace(gKey))
				resolvedNode := resolveNodeRef(fmt.Sprint(nVal))
				for i, eg := range groups {
					if strings.ToLower(stringArg(eg, "id")) == lowKey ||
						strings.ToLower(stringArg(eg, "role")) == lowKey ||
						strings.ToLower(stringArg(eg, "name")) == lowKey ||
						strings.ToLower(stringArg(eg, "nameEn")) == lowKey {
						groups[i]["defaultNodeId"] = resolvedNode
					}
				}
			}
		}
		base["policyGroups"] = groups
	}

	// 2. L1 custom priority rules: removeRuleIds / addRules (non-destructive merge!)
	_, hasRmRules := patch["removeRuleIds"]
	_, hasAddRules := patch["addRules"]
	if hasRmRules || hasAddRules {
		rules := extractMapSlice(base, "l1CustomRules")
		if rmIDs := stringSliceArg(patch, "removeRuleIds"); len(rmIDs) > 0 {
			rmSet := map[string]bool{}
			for _, id := range rmIDs {
				rmSet[strings.TrimSpace(id)] = true
			}
			filtered := make([]map[string]any, 0, len(rules))
			for _, r := range rules {
				if rmSet[stringArg(r, "id")] {
					continue
				}
				filtered = append(filtered, r)
			}
			rules = filtered
		}
		for _, ar := range extractMapSlice(patch, "addRules") {
			arCopy := cloneStringAnyMap(ar)
			rid := stringArg(arCopy, "id")
			mt := stringArg(arCopy, "matchType")
			slot := stringArg(arCopy, "slot")
			valsKey := strings.Join(stringSliceArg(arCopy, "values"), "|")

			replaced := false
			for i, er := range rules {
				if rid != "" && stringArg(er, "id") == rid {
					rules[i] = arCopy
					replaced = true
					break
				}
				if stringArg(er, "matchType") == mt &&
					stringArg(er, "slot") == slot &&
					strings.Join(stringSliceArg(er, "values"), "|") == valsKey {
					rules[i] = arCopy
					replaced = true
					break
				}
			}
			if !replaced {
				rules = append(rules, arCopy)
			}
		}
		base["l1CustomRules"] = rules
	}

	// 3. Scenario presets: toggleScenarios
	if rawScen, ok := patch["toggleScenarios"].(map[string]any); ok && len(rawScen) > 0 {
		scenarios := extractMapSlice(base, "scenarioPresets")
		if len(scenarios) == 0 {
			scenarios = defaultOfficialScenarios()
		}
		for sid, rawEn := range rawScen {
			en, isBool := rawEn.(bool)
			if !isBool {
				en = strings.EqualFold(strings.TrimSpace(fmt.Sprint(rawEn)), "true")
			}
			for i, sc := range scenarios {
				if strings.EqualFold(stringArg(sc, "id"), strings.TrimSpace(sid)) {
					scenarios[i]["enabled"] = en
				}
			}
		}
		base["scenarioPresets"] = scenarios
	}

	// 4. DNS & IP resolution baseline patch: dnsBaselinePatch
	if dnsPatch, ok := patch["dnsBaselinePatch"].(map[string]any); ok && len(dnsPatch) > 0 {
		l0, _ := base["l0Baseline"].(map[string]any)
		if l0 == nil {
			l0 = map[string]any{"mobileMtu": 1400}
		} else {
			l0 = cloneStringAnyMap(l0)
		}
		for k, v := range dnsPatch {
			l0[k] = v
		}
		base["l0Baseline"] = l0
	}

	// 5. Optional scalar updates
	if fs := stringArg(patch, "finalSlot"); fs != "" {
		base["finalSlot"] = fs
	}
	if nm := stringArg(patch, "name"); nm != "" {
		base["name"] = nm
	}
	if _, hasDesc := patch["description"]; hasDesc {
		base["description"] = stringArg(patch, "description")
	}

	return m.subscriptionPort.SaveRoutingProfile(ctx, base)
}

func findRoutingProfileInOverview(ov map[string]any, profileID string) map[string]any {
	cleanID := strings.TrimSpace(profileID)
	if cleanID == "" || ov == nil {
		return nil
	}
	for _, rp := range extractMapSlice(ov, "routingProfiles") {
		if stringArg(rp, "id") == cleanID {
			return rp
		}
	}
	return nil
}
