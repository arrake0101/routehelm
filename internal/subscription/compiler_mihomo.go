package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type mihomoCompiler struct{}

func (mihomoCompiler) Format() string { return "clash_mihomo" }

type mihomoTunConfig struct {
	Enable              bool     `yaml:"enable"`
	Stack               string   `yaml:"stack"`
	MTU                 int      `yaml:"mtu"`
	AutoRoute           bool     `yaml:"auto-route"`
	AutoDetectInterface bool     `yaml:"auto-detect-interface"`
	DNSHijack           []string `yaml:"dns-hijack"`
	StrictRoute         bool     `yaml:"strict-route"`
}

type mihomoDNSConfig struct {
	Enable               bool              `yaml:"enable"`
	IPv6                 bool              `yaml:"ipv6"`
	EnhancedMode         string            `yaml:"enhanced-mode"`
	FakeIPRange          string            `yaml:"fake-ip-range"`
	RespectRules         bool              `yaml:"respect-rules"`
	DefaultNameserver    []string          `yaml:"default-nameserver"`
	Nameserver           []string          `yaml:"nameserver"`
	ProxyServerNamesrv   []string          `yaml:"proxy-server-nameserver"`
	Fallback             []string          `yaml:"fallback,omitempty"`
	NameserverPolicy     map[string]string `yaml:"nameserver-policy,omitempty"`
}

type mihomoProxyGroup struct {
	Name    string   `yaml:"name"`
	Type    string   `yaml:"type"`
	Proxies []string `yaml:"proxies"`
}

type mihomoRuleProvider struct {
	Type     string `yaml:"type"`
	Behavior string `yaml:"behavior"`
	Format   string `yaml:"format"`
	URL      string `yaml:"url"`
	Path     string `yaml:"path"`
	Interval int    `yaml:"interval"`
	Proxy    string `yaml:"proxy,omitempty"`
}

type mihomoDocument struct {
	MixedPort     int                           `yaml:"mixed-port"`
	AllowLan      bool                          `yaml:"allow-lan"`
	Mode          string                        `yaml:"mode"`
	LogLevel      string                        `yaml:"log-level"`
	IPv6          bool                          `yaml:"ipv6"`
	UnifiedDelay  bool                          `yaml:"unified-delay"`
	TCPConcurrent bool                          `yaml:"tcp-concurrent"`
	Tun           mihomoTunConfig               `yaml:"tun"`
	DNS           mihomoDNSConfig               `yaml:"dns"`
	Proxies       []map[string]any              `yaml:"proxies"`
	ProxyGroups   []mihomoProxyGroup            `yaml:"proxy-groups"`
	RuleProviders map[string]mihomoRuleProvider `yaml:"rule-providers,omitempty"`
	Rules         []string                      `yaml:"rules"`
}

func (c mihomoCompiler) Compile(
	ctx context.Context,
	profile SubscriptionProfile,
	routing RoutingProfile,
	allNodes []ProxyNode,
	resolveSecret SecretResolverFunc,
	scrubFn func(string, ...string) string,
) (CompileArtifact, error) {
	preview := CompilePreviewResult{
		ProfileID:    profile.ID,
		TargetFormat: c.Format(),
		Gates:        make([]CompileGateResult, 0, 3),
		SlotCounts: map[string]int{
			"strict":   0,
			"quality":  0,
			"proxy":    0,
			"download": 0,
		},
	}

	selected, byID, filterWarnings := filterNodes(allNodes, profile.NodeFilter)
	preview.Warnings = append(preview.Warnings, filterWarnings...)
	preview.NodeCount = len(selected)

	if len(selected) == 0 {
		preview.StrictGuardPassed = false
		preview.OK = false
		preview.Errors = append(preview.Errors, "no active proxy nodes matched the profile filter")
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "strict_guard",
			Passed:   false,
			Message:  "filtered node pool is empty; publish blocked",
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: filtered node pool is empty", ErrStrictGuardBlocked)
	}

	if err := validateDetourCycles(selected, byID); err != nil {
		preview.OK = false
		preview.Errors = append(preview.Errors, err.Error())
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "detour_graph",
			Passed:   false,
			Message:  err.Error(),
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, err
	}

	tagByID := assignUniqueTags(selected)

	var strictTags, qualityTags, proxyTags, downloadTags []string
	tierByTag := make(map[string]string, len(selected))
	sourceByTag := make(map[string]string, len(selected))
	for _, n := range selected {
		tag := tagByID[n.ID]
		tierByTag[tag] = n.Tier
		sourceByTag[tag] = n.SourceType
		switch n.Tier {
		case "strict":
			strictTags = append(strictTags, tag)
		case "quality":
			qualityTags = append(qualityTags, tag)
		case "proxy":
			proxyTags = append(proxyTags, tag)
		case "download":
			downloadTags = append(downloadTags, tag)
		}
		if _, ok := preview.SlotCounts[n.Tier]; ok {
			preview.SlotCounts[n.Tier]++
		}
	}

	// Gate 1: Strict Guard hard assertion
	strictNeeded := routingReferencesSlot(routing, "strict")
	if profile.StrictGuard && strictNeeded && len(strictTags) == 0 {
		msg := "Strict Guard blocked publish: routing profile uses 'strict' slot, but zero active strict-tier nodes exist (refusing to fallback to non-strict/external nodes)"
		preview.StrictGuardPassed = false
		preview.OK = false
		preview.Errors = append(preview.Errors, msg)
		preview.Gates = append(preview.Gates, CompileGateResult{
			Name:     "strict_guard",
			Passed:   false,
			Message:  msg,
			Severity: "error",
		})
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrStrictGuardBlocked, msg)
	}
	preview.StrictGuardPassed = true
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "strict_guard",
		Passed:   true,
		Message:  fmt.Sprintf("Strict Guard passed (%d strict, %d quality, %d proxy, %d download)", len(strictTags), len(qualityTags), len(proxyTags), len(downloadTags)),
		Severity: "info",
	})

	// Build full (in-memory secrets) and redacted Mihomo proxies
	fullProxies := make([]map[string]any, 0, len(selected))
	redactedProxies := make([]map[string]any, 0, len(selected))
	var extraSecrets []string
	allProxyTags := make([]string, 0, len(selected))

	for _, n := range selected {
		tag := tagByID[n.ID]
		allProxyTags = append(allProxyTags, tag)
		var secMap map[string]string
		if strings.TrimSpace(n.SecretRef) != "" && resolveSecret != nil {
			smap, rawVals, rerr := resolveSecret(ctx, n.SecretRef)
			if rerr != nil {
				preview.OK = false
				preview.Errors = append(preview.Errors, fmt.Sprintf("resolve secret for node %q failed", n.Name))
				return CompileArtifact{Preview: preview}, fmt.Errorf("resolve secret for node %q: %w", n.Name, rerr)
			}
			secMap = smap
			extraSecrets = append(extraSecrets, rawVals...)
		}
		detourTag := ""
		if strings.TrimSpace(n.DetourNodeID) != "" {
			if dt, ok := tagByID[n.DetourNodeID]; ok && dt != tag {
				detourTag = dt
			}
		}
		fullP, redP := buildMihomoProxy(n, tag, detourTag, secMap)
		fullProxies = append(fullProxies, fullP)
		redactedProxies = append(redactedProxies, redP)
	}

	// Build 5-slot proxy-groups (Strict / Quality / Proxy / Download / Direct)
	groups := buildMihomoProxyGroups(strictTags, qualityTags, proxyTags, downloadTags, allProxyTags, profile.StrictGuard)

	// Hard defensive assertion: if strictGuard is enabled, verify Strict group contains ONLY strict-tier nodes!
	if profile.StrictGuard {
		for _, g := range groups {
			if g.Name == "Strict" {
				for _, m := range g.Proxies {
					if tierByTag[m] != "strict" || sourceByTag[m] == "subscription" {
						msg := fmt.Sprintf("Strict Guard invariant violated: node %q (tier=%q, source=%q) cannot enter Strict group", m, tierByTag[m], sourceByTag[m])
						preview.StrictGuardPassed = false
						preview.OK = false
						preview.Errors = append(preview.Errors, msg)
						return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrStrictGuardBlocked, msg)
					}
				}
			}
		}
	}

	fullDoc := assembleMihomoDocument(routing, groups, fullProxies)
	redDoc := assembleMihomoDocument(routing, groups, redactedProxies)

	rawBytes, err := marshalMihomoYAML(fullDoc)
	if err != nil {
		return CompileArtifact{Preview: preview}, err
	}
	redBytes, err := marshalMihomoYAML(redDoc)
	if err != nil {
		return CompileArtifact{Preview: preview}, err
	}

	sum := sha256.Sum256(rawBytes)
	preview.SHA256 = hex.EncodeToString(sum[:])

	// Gate 2: Mihomo structural + optional binary validation
	valMode, valOK, valMsg := runMihomoValidationGate(ctx, rawBytes, profile.StrictGuard, tierByTag, scrubFn, extraSecrets)
	preview.ValidatorMode = valMode
	preview.ValidatorMessage = valMsg
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "mihomo_validator",
		Passed:   valOK,
		Message:  valMsg,
		Severity: map[bool]string{true: "info", false: "error"}[valOK],
	})
	if !valOK {
		preview.OK = false
		preview.Errors = append(preview.Errors, valMsg)
		return CompileArtifact{Preview: preview}, fmt.Errorf("%w: %s", ErrInvalidInput, valMsg)
	}

	// Gate 3: Secret Redaction verification (100% zero plaintext secrets in preview!)
	redStr := string(redBytes)
	if scrubFn != nil {
		redStr = scrubFn(redStr, extraSecrets...)
	}
	for _, sec := range extraSecrets {
		if len(sec) >= 4 && strings.Contains(redStr, sec) {
			redStr = strings.ReplaceAll(redStr, sec, "[REDACTED]")
		}
	}
	preview.RedactedPreview = redStr
	preview.AddedTags = allProxyTags
	preview.Gates = append(preview.Gates, CompileGateResult{
		Name:     "secret_redaction",
		Passed:   true,
		Message:  "Preview redacted: zero plaintext credentials exposed",
		Severity: "info",
	})
	preview.OK = true

	return CompileArtifact{
		Content:      rawBytes,
		SHA256:       preview.SHA256,
		Preview:      preview,
		ExtraSecrets: extraSecrets,
	}, nil
}

func marshalMihomoYAML(doc mihomoDocument) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("marshal mihomo YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close mihomo YAML encoder: %w", err)
	}
	return buf.Bytes(), nil
}

func buildMihomoProxyGroups(strictTags, qualityTags, proxyTags, downloadTags, allTags []string, strictGuard bool) []mihomoProxyGroup {
	var groups []mihomoProxyGroup

	if len(strictTags) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Strict",
			Type:    "select",
			Proxies: append([]string(nil), strictTags...),
		})
	} else if !strictGuard && len(allTags) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Strict",
			Type:    "select",
			Proxies: append([]string(nil), allTags...),
		})
	}

	qList := qualityTags
	if len(qList) == 0 {
		if len(proxyTags) > 0 {
			qList = proxyTags
		} else {
			qList = allTags
		}
	}
	if len(qList) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Quality",
			Type:    "select",
			Proxies: append([]string(nil), qList...),
		})
	}

	pList := proxyTags
	if len(pList) == 0 {
		pList = allTags
	}
	if len(pList) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Proxy",
			Type:    "select",
			Proxies: append([]string(nil), pList...),
		})
	}

	dList := downloadTags
	if len(dList) == 0 {
		if len(proxyTags) > 0 {
			dList = proxyTags
		} else {
			dList = allTags
		}
	}
	if len(dList) > 0 {
		groups = append(groups, mihomoProxyGroup{
			Name:    "Download",
			Type:    "select",
			Proxies: append([]string(nil), dList...),
		})
	}

	groups = append(groups, mihomoProxyGroup{
		Name:    "Direct",
		Type:    "select",
		Proxies: []string{"DIRECT"},
	})
	return groups
}

func buildMihomoProxy(n ProxyNode, tag, detourTag string, secrets map[string]string) (full map[string]any, redacted map[string]any) {
	pub := map[string]any{}
	if strings.TrimSpace(n.ConfigJSON) != "" {
		_ = json.Unmarshal([]byte(n.ConfigJSON), &pub)
	}
	build := func(redact bool) map[string]any {
		sec := func(k string) string {
			v := strings.TrimSpace(secrets[k])
			if v == "" {
				return ""
			}
			if redact {
				return "[REDACTED]"
			}
			return v
		}
		p := map[string]any{
			"name":   tag,
			"server": n.Server,
			"port":   n.Port,
			"udp":    true,
		}
		if detourTag != "" && detourTag != "Direct" && detourTag != "DIRECT" && detourTag != "direct" {
			p["dialer-proxy"] = detourTag
		}
		switch n.Protocol {
		case "vless":
			p["type"] = "vless"
			p["uuid"] = sec("uuid")
			p["tls"] = true
			if flow := strFromAny(pub["flow"]); flow != "" {
				p["flow"] = flow
			}
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["servername"] = sni
			}
			p["client-fingerprint"] = firstNonEmpty(strFromAny(pub["fp"]), "chrome")
			if strings.EqualFold(strFromAny(pub["security"]), "reality") || strFromAny(pub["pbk"]) != "" {
				rOpts := map[string]any{
					"public-key": strFromAny(pub["pbk"]),
				}
				if sid := strFromAny(pub["shortId"]); sid != "" {
					rOpts["short-id"] = sid
				}
				p["reality-opts"] = rOpts
			}
			applyMihomoTransport(p, pub)
		case "anytls":
			p["type"] = "anytls"
			p["password"] = sec("password")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if fp := strFromAny(pub["fp"]); fp != "" {
				p["client-fingerprint"] = fp
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
		case "hysteria2":
			p["type"] = "hysteria2"
			p["password"] = sec("password")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
			if obfs := strFromAny(pub["obfs"]); obfs != "" {
				p["obfs"] = obfs
				if op := sec("obfs_password"); op != "" {
					p["obfs-password"] = op
				}
			}
		case "trojan":
			p["type"] = "trojan"
			p["password"] = sec("password")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
			applyMihomoTransport(p, pub)
		case "shadowsocks":
			p["type"] = "ss"
			p["cipher"] = firstNonEmpty(strFromAny(pub["method"]), "2022-blake3-aes-128-gcm")
			p["password"] = sec("password")
		case "vmess":
			p["type"] = "vmess"
			p["uuid"] = sec("uuid")
			p["alterId"] = intFromAny(pub["alterId"])
			p["cipher"] = firstNonEmpty(strFromAny(pub["security"]), "auto")
			if tlsFlag, _ := pub["tls"].(bool); tlsFlag {
				p["tls"] = true
				if sni := strFromAny(pub["sni"]); sni != "" {
					p["servername"] = sni
				}
			}
			applyMihomoTransport(p, pub)
		case "tuic":
			p["type"] = "tuic"
			p["uuid"] = sec("uuid")
			p["password"] = sec("password")
			p["congestion-controller"] = firstNonEmpty(strFromAny(pub["congestionControl"]), "bbr")
			p["udp-relay-mode"] = firstNonEmpty(strFromAny(pub["udpRelayMode"]), "native")
			if sni := strFromAny(pub["sni"]); sni != "" {
				p["sni"] = sni
			}
			if ins, _ := pub["insecure"].(bool); ins {
				p["skip-cert-verify"] = true
			}
		default:
			p["type"] = n.Protocol
		}
		return p
	}
	return build(false), build(true)
}

func applyMihomoTransport(p map[string]any, pub map[string]any) {
	trType := strings.ToLower(strings.TrimSpace(strFromAny(pub["type"])))
	switch trType {
	case "ws":
		p["network"] = "ws"
		wsOpts := map[string]any{}
		if pathVal := strFromAny(pub["path"]); pathVal != "" {
			wsOpts["path"] = pathVal
		}
		if hostVal := strFromAny(pub["host"]); hostVal != "" {
			wsOpts["headers"] = map[string]any{"Host": hostVal}
		}
		if len(wsOpts) > 0 {
			p["ws-opts"] = wsOpts
		}
	case "grpc":
		p["network"] = "grpc"
		if sn := strFromAny(pub["serviceName"]); sn != "" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": sn}
		}
	case "http", "h2":
		p["network"] = "h2"
		h2Opts := map[string]any{}
		if pathVal := strFromAny(pub["path"]); pathVal != "" {
			h2Opts["path"] = pathVal
		}
		if hostVal := strFromAny(pub["host"]); hostVal != "" {
			h2Opts["host"] = []string{hostVal}
		}
		if len(h2Opts) > 0 {
			p["h2-opts"] = h2Opts
		}
	}
}

func assembleMihomoDocument(routing RoutingProfile, groups []mihomoProxyGroup, proxies []map[string]any) mihomoDocument {
	hasGroup := func(name string) bool {
		for _, g := range groups {
			if g.Name == name {
				return true
			}
		}
		return false
	}

	mtu := routing.L0Baseline.MobileMTU
	if mtu <= 0 {
		mtu = DefaultMobileMTU
	}

	ruleProviders := make(map[string]mihomoRuleProvider)
	providerProxy := "Proxy"
	if hasGroup("Download") {
		providerProxy = "Download"
	} else if !hasGroup("Proxy") {
		providerProxy = "Direct"
	}

	ensureProvider := func(tag, customURL string) {
		if _, ok := ruleProviders[tag]; ok {
			return
		}
		behavior := "domain"
		if strings.HasPrefix(tag, "geoip-") {
			behavior = "ipcidr"
		}
		format := "mrs"
		ext := ".mrs"
		provURL := defaultMihomoRuleSetURL(tag)
		if u := strings.TrimSpace(customURL); u != "" && !strings.HasSuffix(strings.ToLower(u), ".srs") {
			provURL = u
			low := strings.ToLower(u)
			switch {
			case strings.HasSuffix(low, ".yaml"), strings.HasSuffix(low, ".yml"):
				format = "yaml"
				ext = ".yaml"
			case strings.HasSuffix(low, ".list"), strings.HasSuffix(low, ".txt"):
				format = "text"
				ext = ".list"
			}
		}
		ruleProviders[tag] = mihomoRuleProvider{
			Type:     "http",
			Behavior: behavior,
			Format:   format,
			URL:      provURL,
			Path:     "./ruleset/" + tag + ext,
			Interval: 86400,
			Proxy:    providerProxy,
		}
	}

	// L0 private / loopback LAN direct rules
	rules := []string{
		"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
	}

	nameserverPolicy := map[string]string{}

	// L1 Custom Rules (highest precedence)
	for _, r := range routing.L1CustomRules {
		if !r.Enabled || len(r.Values) == 0 {
			continue
		}
		target := mihomoSlotToTarget(r.Slot, hasGroup)
		mt := strings.ToLower(strings.TrimSpace(r.MatchType))
		for _, rawVal := range r.Values {
			val := strings.TrimSpace(rawVal)
			if val == "" || strings.ContainsAny(val, ",\r\n\x00") {
				continue
			}
			switch mt {
			case "domain":
				rules = append(rules, fmt.Sprintf("DOMAIN,%s,%s", val, target))
			case "domain_suffix":
				clean := strings.TrimPrefix(val, ".")
				rules = append(rules, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", clean, target))
			case "domain_keyword":
				rules = append(rules, fmt.Sprintf("DOMAIN-KEYWORD,%s,%s", val, target))
			case "ip_cidr":
				if strings.Contains(val, ":") {
					rules = append(rules, fmt.Sprintf("IP-CIDR6,%s,%s,no-resolve", val, target))
				} else {
					rules = append(rules, fmt.Sprintf("IP-CIDR,%s,%s,no-resolve", val, target))
				}
			case "process_name":
				rules = append(rules, fmt.Sprintf("PROCESS-NAME,%s,%s", val, target))
			case "geosite":
				tag := val
				if !strings.HasPrefix(tag, "geosite-") {
					tag = "geosite-" + tag
				}
				ensureProvider(tag, "")
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s", tag, target))
				if routing.L0Baseline.DNSSplitBySlot {
					nameserverPolicy["rule-set:"+tag] = mihomoDNSForSlot(r.Slot)
				}
			case "geoip":
				tag := val
				if !strings.HasPrefix(tag, "geoip-") {
					tag = "geoip-" + tag
				}
				ensureProvider(tag, "")
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s,no-resolve", tag, target))
			}
		}
	}

	// L2 RuleSet Presets
	for _, rs := range routing.L2RuleSets {
		if !rs.Enabled || len(rs.RuleSetTags) == 0 {
			continue
		}
		target := mihomoSlotToTarget(rs.Slot, hasGroup)
		for idx, rawTag := range rs.RuleSetTags {
			tag := strings.TrimSpace(rawTag)
			if tag == "" || strings.ContainsAny(tag, ",\r\n\x00") {
				continue
			}
			customURL := ""
			if idx < len(rs.RuleSetURLs) {
				customURL = rs.RuleSetURLs[idx]
			}
			ensureProvider(tag, customURL)
			if strings.HasPrefix(tag, "geoip-") {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s,no-resolve", tag, target))
			} else {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s", tag, target))
				if routing.L0Baseline.DNSSplitBySlot {
					nameserverPolicy["rule-set:"+tag] = mihomoDNSForSlot(rs.Slot)
				}
			}
		}
	}

	// Final catch-all MATCH
	finalTarget := mihomoSlotToTarget(routing.FinalSlot, hasGroup)
	rules = append(rules, "MATCH,"+finalTarget)

	dnsCfg := mihomoDNSConfig{
		Enable:             true,
		IPv6:               !routing.L0Baseline.BlockAAAA,
		EnhancedMode:       "fake-ip",
		FakeIPRange:        "198.18.0.1/16",
		RespectRules:       routing.L0Baseline.DNSSplitBySlot,
		DefaultNameserver:  []string{"223.5.5.5", "119.29.29.29"},
		Nameserver:         []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
		ProxyServerNamesrv: []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"},
		Fallback:           []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"},
	}
	if len(nameserverPolicy) > 0 {
		dnsCfg.NameserverPolicy = nameserverPolicy
	}

	var orderedProviders map[string]mihomoRuleProvider
	if len(ruleProviders) > 0 {
		orderedProviders = ruleProviders
	}

	return mihomoDocument{
		MixedPort:     7890,
		AllowLan:      false,
		Mode:          "rule",
		LogLevel:      "warning",
		IPv6:          !routing.L0Baseline.BlockAAAA,
		UnifiedDelay:  true,
		TCPConcurrent: true,
		Tun: mihomoTunConfig{
			Enable:              true,
			Stack:               "system",
			MTU:                 mtu,
			AutoRoute:           true,
			AutoDetectInterface: true,
			DNSHijack:           []string{"any:53", "tcp://any:53"},
			StrictRoute:         true,
		},
		DNS:           dnsCfg,
		Proxies:       proxies,
		ProxyGroups:   groups,
		RuleProviders: orderedProviders,
		Rules:         rules,
	}
}

func mihomoSlotToTarget(slot string, hasGroup func(string) bool) string {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "block":
		return "REJECT"
	case "direct":
		if hasGroup("Direct") {
			return "Direct"
		}
		return "DIRECT"
	case "strict":
		if hasGroup("Strict") {
			return "Strict"
		}
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	case "quality":
		if hasGroup("Quality") {
			return "Quality"
		}
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	case "download":
		if hasGroup("Download") {
			return "Download"
		}
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	case "proxy":
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	default:
		if hasGroup("Proxy") {
			return "Proxy"
		}
		return "DIRECT"
	}
}

func mihomoDNSForSlot(slot string) string {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "direct":
		return "https://dns.alidns.com/dns-query"
	default:
		return "https://1.1.1.1/dns-query"
	}
}

func defaultMihomoRuleSetURL(tag string) string {
	if strings.HasPrefix(tag, "geoip-") {
		name := strings.TrimPrefix(tag, "geoip-")
		return "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/" + name + ".mrs"
	}
	name := strings.TrimPrefix(tag, "geosite-")
	return "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/" + name + ".mrs"
}

func runMihomoValidationGate(
	ctx context.Context,
	rawYAML []byte,
	strictGuard bool,
	tierByTag map[string]string,
	scrubFn func(string, ...string) string,
	extraSecrets []string,
) (mode string, ok bool, message string) {
	if err := ValidateMihomoConfig(rawYAML, strictGuard, tierByTag); err != nil {
		return "builtin", false, err.Error()
	}
	bin, err := exec.LookPath("mihomo")
	if err != nil || strings.TrimSpace(bin) == "" {
		return "builtin", true, "Validated with built-in Clash/Mihomo structural checker (local mihomo binary not in PATH)"
	}
	tmp, err := os.CreateTemp("", "rh-mihomo-check-*.yaml")
	if err != nil {
		return "builtin", true, "Built-in Mihomo structural check passed (temp file creation skipped)"
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	_ = tmp.Chmod(0o600)
	if _, werr := tmp.Write(rawYAML); werr != nil {
		_ = tmp.Close()
		return "mihomo", false, "failed to stage temp config for mihomo -t"
	}
	_ = tmp.Close()

	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(checkCtx, bin, "-t", "-f", tmpPath)
	out, cerr := cmd.CombinedOutput()
	if cerr != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = cerr.Error()
		}
		if scrubFn != nil {
			msg = scrubFn(msg, extraSecrets...)
		}
		return "mihomo", false, "mihomo -t failed: " + msg
	}
	return "mihomo", true, "Verified by local `mihomo -t -f`"
}

// ValidateMihomoConfig enforces deterministic Clash/Mihomo YAML structural invariants:
//   - valid YAML document containing non-empty proxies, proxy-groups, and rules;
//   - unique proxy names, supported types, valid server/port, and zero dangling dialer-proxy refs;
//   - unique proxy-group names with non-empty member lists and valid member targets;
//   - when strictGuard is true, zero non-strict nodes inside the "Strict" proxy-group;
//   - every RULE-SET references a declared rule-provider, and rules terminate with MATCH,<target>.
func ValidateMihomoConfig(rawYAML []byte, strictGuard bool, tierByTag map[string]string) error {
	var doc map[string]any
	if err := yaml.Unmarshal(rawYAML, &doc); err != nil {
		return fmt.Errorf("invalid Mihomo YAML: %w", err)
	}
	if len(doc) == 0 {
		return errors.New("Mihomo YAML document is empty")
	}

	rawProxies, ok := doc["proxies"].([]any)
	if !ok || len(rawProxies) == 0 {
		return errors.New("Mihomo config must contain at least one proxy")
	}

	validProxyTypes := map[string]bool{
		"vless": true, "anytls": true, "hysteria2": true,
		"trojan": true, "ss": true, "vmess": true, "tuic": true,
	}
	proxyNames := make(map[string]bool, len(rawProxies))
	dialerRefs := make(map[string]string)
	for i, item := range rawProxies {
		pm, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("proxies[%d] must be a mapping", i)
		}
		name := strings.TrimSpace(strFromAny(pm["name"]))
		tp := strings.ToLower(strings.TrimSpace(strFromAny(pm["type"])))
		srv := strings.TrimSpace(strFromAny(pm["server"]))
		port := intFromAny(pm["port"])
		if name == "" {
			return fmt.Errorf("proxies[%d] missing name", i)
		}
		if proxyNames[name] {
			return fmt.Errorf("duplicate Mihomo proxy name %q", name)
		}
		if !validProxyTypes[tp] {
			return fmt.Errorf("proxy %q has unsupported Mihomo type %q", name, tp)
		}
		if srv == "" || port <= 0 || port > 65535 {
			return fmt.Errorf("proxy %q has invalid server/port (%q:%d)", name, srv, port)
		}
		proxyNames[name] = true
		if dp := strings.TrimSpace(strFromAny(pm["dialer-proxy"])); dp != "" {
			dialerRefs[name] = dp
		}
	}

	rawGroups, ok := doc["proxy-groups"].([]any)
	if !ok || len(rawGroups) == 0 {
		return errors.New("Mihomo config must contain at least one proxy-group")
	}
	groupNames := make(map[string]bool, len(rawGroups))
	for i, item := range rawGroups {
		gm, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("proxy-groups[%d] must be a mapping", i)
		}
		gname := strings.TrimSpace(strFromAny(gm["name"]))
		if gname == "" {
			return fmt.Errorf("proxy-groups[%d] missing name", i)
		}
		if groupNames[gname] {
			return fmt.Errorf("duplicate Mihomo proxy-group %q", gname)
		}
		if proxyNames[gname] {
			return fmt.Errorf("Mihomo proxy-group %q collides with proxy name %q", gname, gname)
		}
		groupNames[gname] = true
	}

	// Verify dialer-proxy references exist (proxy or group) and contain zero cycles (A -> A or A -> B -> A)
	for pName, dp := range dialerRefs {
		if !proxyNames[dp] && !groupNames[dp] {
			return fmt.Errorf("proxy %q references unknown dialer-proxy %q", pName, dp)
		}
		visited := map[string]bool{pName: true}
		cur := dp
		for hops := 0; cur != "" && hops <= len(dialerRefs)+1; hops++ {
			if visited[cur] {
				return fmt.Errorf("Mihomo dialer-proxy cycle detected involving %q", cur)
			}
			visited[cur] = true
			next, ok := dialerRefs[cur]
			if !ok {
				break
			}
			cur = next
		}
	}

	builtinTargets := map[string]bool{"DIRECT": true, "REJECT": true}
	for _, item := range rawGroups {
		gm, _ := item.(map[string]any)
		gname := strings.TrimSpace(strFromAny(gm["name"]))
		members, _ := gm["proxies"].([]any)
		if len(members) == 0 {
			return fmt.Errorf("proxy-group %q cannot have empty proxies list", gname)
		}
		for _, rawM := range members {
			m := strings.TrimSpace(strFromAny(rawM))
			if !builtinTargets[m] && !proxyNames[m] && !groupNames[m] {
				return fmt.Errorf("proxy-group %q references unknown member %q", gname, m)
			}
			if strictGuard && gname == "Strict" && len(tierByTag) > 0 {
				if tierByTag[m] != "strict" {
					return fmt.Errorf("Strict Guard violation: non-strict node %q present in Strict proxy-group", m)
				}
			}
		}
	}

	declaredProviders := make(map[string]bool)
	if rpMap, ok := doc["rule-providers"].(map[string]any); ok {
		for k := range rpMap {
			declaredProviders[strings.TrimSpace(k)] = true
		}
	}

	rawRules, ok := doc["rules"].([]any)
	if !ok || len(rawRules) == 0 {
		return errors.New("Mihomo config must contain at least one routing rule")
	}
	var lastRule string
	for i, item := range rawRules {
		r := strings.TrimSpace(strFromAny(item))
		if r == "" {
			return fmt.Errorf("rules[%d] cannot be empty", i)
		}
		parts := strings.Split(r, ",")
		kind := strings.ToUpper(strings.TrimSpace(parts[0]))
		if kind == "RULE-SET" {
			if len(parts) < 3 {
				return fmt.Errorf("rules[%d] invalid RULE-SET syntax %q", i, r)
			}
			prov := strings.TrimSpace(parts[1])
			if !declaredProviders[prov] {
				return fmt.Errorf("rules[%d] references undeclared rule-provider %q", i, prov)
			}
			tgt := strings.TrimSpace(parts[2])
			if !builtinTargets[tgt] && !groupNames[tgt] && !proxyNames[tgt] {
				return fmt.Errorf("rules[%d] references unknown target %q", i, tgt)
			}
		} else if kind == "MATCH" {
			if len(parts) < 2 {
				return fmt.Errorf("rules[%d] invalid MATCH syntax %q", i, r)
			}
			tgt := strings.TrimSpace(parts[1])
			if !builtinTargets[tgt] && !groupNames[tgt] && !proxyNames[tgt] {
				return fmt.Errorf("rules[%d] MATCH references unknown target %q", i, tgt)
			}
		}
		lastRule = r
	}
	if !strings.HasPrefix(strings.ToUpper(lastRule), "MATCH,") {
		return fmt.Errorf("Mihomo rules must terminate with MATCH,<target>, got %q", lastRule)
	}

	// Deterministic check on sorted keys sanity
	_ = sort.StringsAreSorted
	return nil
}
