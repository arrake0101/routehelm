package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"routehelm/internal/store"
)

// IsolatedNodeCompileOptions configures an in-memory isolated sing-box SOCKS5 configuration
// for testing any ProxyNode (self_hosted, subscription, or manual residential chain via detour/relay).
type IsolatedNodeCompileOptions struct {
	NodeID      string `json:"nodeId"`
	SocksPort   int    `json:"socksPort"`
	BindNIC     string `json:"bindNic,omitempty"`
	BindLocalIP net.IP `json:"-"`
}

// IsolatedNodeCompileResult holds the transient sing-box JSON strictly in memory along with
// chain & entry-hop metadata safe for speedtest/route-trace linkage.
type IsolatedNodeCompileResult struct {
	ConfigJSON   []byte    `json:"-"`
	ExtraSecrets []string  `json:"-"`
	Node         ProxyNode `json:"node"`
	EntryNode    ProxyNode `json:"entryNode"`
	EntryServer  string    `json:"entryServer"`
	EntryPort    int       `json:"entryPort"`
	EntryHostID  string    `json:"entryHostId,omitempty"`
	ChainSummary string    `json:"chainSummary"`
	HopCount     int       `json:"hopCount"`
}

// WipeSecrets clears a slice of transient secret strings in place.
func WipeSecrets(secrets []string) {
	wipeSecrets(secrets)
}

// CompileIsolatedNodeTestConfig compiles a minimal single-target sing-box 1.12+/1.14+ SOCKS5 config
// for an arbitrary ProxyNode, resolving DetourNodeID / "__relay_group__" relay chains, enforcing
// ErrExitRelayGuard on plaintext http/socks residential nodes, and binding ONLY the direct-dialing
// entry outbound & DNS resolver to the local physical NIC to bypass system TUN.
func (m *Manager) CompileIsolatedNodeTestConfig(ctx context.Context, opts IsolatedNodeCompileOptions) (IsolatedNodeCompileResult, error) {
	if m == nil || m.store == nil {
		return IsolatedNodeCompileResult{}, errors.New("subscription manager unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cleanNodeID := strings.TrimSpace(opts.NodeID)
	if cleanNodeID == "" {
		return IsolatedNodeCompileResult{}, fmt.Errorf("%w: nodeId is required", ErrInvalidInput)
	}
	if opts.SocksPort < 1 || opts.SocksPort > 65535 {
		return IsolatedNodeCompileResult{}, fmt.Errorf("%w: socksPort must be between 1 and 65535", ErrInvalidInput)
	}

	allNodes, err := m.listAllNodes(ctx)
	if err != nil {
		return IsolatedNodeCompileResult{}, err
	}
	byID := make(map[string]ProxyNode, len(allNodes))
	for _, n := range allNodes {
		n.DetourNodeID = NormalizeDetourNodeID(n.DetourNodeID)
		byID[n.ID] = n
	}

	targetNode, ok := byID[cleanNodeID]
	if !ok {
		return IsolatedNodeCompileResult{}, store.ErrProxyNodeNotFound
	}

	if err := validateDetourCycles(allNodes, byID); err != nil {
		return IsolatedNodeCompileResult{}, err
	}

	// Select best encrypted direct-dialing relay node if "__relay_group__" is referenced
	pickBestRelay := func(excludeID string) (ProxyNode, bool) {
		var selfPrimary, selfOther, otherNonSub, anySub []ProxyNode
		for _, cand := range allNodes {
			if cand.ID == excludeID || cand.Status == "disabled" || cand.Status == "dead" || cand.Tier == "disabled" {
				continue
			}
			if IsPlaintextResidentialProtocol(cand.Protocol) || NormalizeDetourNodeID(cand.DetourNodeID) != "" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(cand.SourceType)) {
			case "self_hosted":
				if cand.IsPrimary {
					selfPrimary = append(selfPrimary, cand)
				} else {
					selfOther = append(selfOther, cand)
				}
			case "subscription":
				anySub = append(anySub, cand)
			default:
				otherNonSub = append(otherNonSub, cand)
			}
		}
		for _, pool := range [][]ProxyNode{selfPrimary, selfOther, otherNonSub, anySub} {
			if len(pool) > 0 {
				return pool[0], true
			}
		}
		return ProxyNode{}, false
	}

	// Build chain from target [0] -> parent [1] -> ... -> entry [last]
	chain := []ProxyNode{targetNode}
	visited := map[string]bool{targetNode.ID: true}
	cur := targetNode
	for {
		detID := NormalizeDetourNodeID(cur.DetourNodeID)
		if detID == "" {
			if IsPlaintextResidentialProtocol(cur.Protocol) {
				return IsolatedNodeCompileResult{}, fmt.Errorf(
					"%w: plaintext %s node %q cannot dial directly without an encrypted detour relay",
					ErrExitRelayGuard, cur.Protocol, cur.Name,
				)
			}
			break
		}
		if detID == DetourRelayGroupSentinel {
			relayNode, found := pickBestRelay(cur.ID)
			if !found {
				return IsolatedNodeCompileResult{}, fmt.Errorf(
					"%w: node %q uses shared relay group %q, but no active encrypted direct relay node is available",
					ErrExitRelayGuard, cur.Name, RelaySelectorTag,
				)
			}
			chain = append(chain, relayNode)
			break
		}
		parent, exists := byID[detID]
		if !exists {
			return IsolatedNodeCompileResult{}, fmt.Errorf(
				"%w: detour node %q referenced by %q does not exist",
				ErrExitRelayGuard, detID, cur.Name,
			)
		}
		if visited[parent.ID] {
			return IsolatedNodeCompileResult{}, ErrDetourCycle
		}
		visited[parent.ID] = true
		chain = append(chain, parent)
		cur = parent
	}

	// Assign tags: chain[0] = "target-out", chain[1] = "relay-1", chain[2] = "relay-2", ...
	tags := make([]string, len(chain))
	tags[0] = "target-out"
	for i := 1; i < len(chain); i++ {
		tags[i] = fmt.Sprintf("relay-%d", i)
	}

	resolver := m.buildNodeSecretResolver()
	var extraSecrets []string
	outbounds := make([]map[string]any, 0, len(chain)+1)

	for i, n := range chain {
		var secMap map[string]string
		if strings.TrimSpace(n.SecretRef) != "" && resolver != nil {
			smap, rawVals, serr := resolver(ctx, n.SecretRef)
			if serr != nil {
				wipeSecrets(extraSecrets)
				return IsolatedNodeCompileResult{}, fmt.Errorf("resolve secret for node %q: %w", n.Name, serr)
			}
			secMap = smap
			extraSecrets = append(extraSecrets, rawVals...)
		}
		detourTag := ""
		isDirectEntry := i == len(chain)-1
		if !isDirectEntry {
			detourTag = tags[i+1]
		}
		// Only the direct-dialing entry hop sets domain_resolver & physical NIC bind options
		// (sing-box forbids setting dialer bind/resolver fields alongside detour!).
		ob, _ := buildSingBoxOutboundWithOpts(n, tags[i], detourTag, secMap, isDirectEntry)
		if isDirectEntry {
			if opts.BindLocalIP != nil {
				if v4 := opts.BindLocalIP.To4(); v4 != nil {
					ob["inet4_bind_address"] = v4.String()
				} else {
					ob["inet6_bind_address"] = opts.BindLocalIP.String()
				}
			}
			if nic := strings.TrimSpace(opts.BindNIC); nic != "" {
				ob["bind_interface"] = nic
			}
		}
		outbounds = append(outbounds, ob)
	}
	outbounds = append(outbounds, map[string]any{
		"type": "direct",
		"tag":  "direct-out",
	})

	dnsDirect := map[string]any{
		"tag":    "dns_direct",
		"type":   "udp",
		"server": "1.1.1.1",
	}
	if opts.BindLocalIP != nil {
		if v4 := opts.BindLocalIP.To4(); v4 != nil {
			dnsDirect["inet4_bind_address"] = v4.String()
		} else {
			dnsDirect["server"] = "2606:4700:4700::1111"
			dnsDirect["inet6_bind_address"] = opts.BindLocalIP.String()
		}
	}
	if nic := strings.TrimSpace(opts.BindNIC); nic != "" {
		dnsDirect["bind_interface"] = nic
	}

	doc := map[string]any{
		"log": map[string]any{
			"level": "error",
		},
		"dns": map[string]any{
			"servers": []map[string]any{
				dnsDirect,
				{"tag": "dns_local", "type": "local"},
			},
			"final": "dns_direct",
		},
		"inbounds": []map[string]any{
			{
				"type":        "socks",
				"tag":         "socks-in",
				"listen":      "127.0.0.1",
				"listen_port": opts.SocksPort,
			},
		},
		"outbounds": outbounds,
		"route": map[string]any{
			"final":                   "target-out",
			"default_domain_resolver": "dns_direct",
		},
	}

	cfgBytes, err := json.Marshal(doc)
	if err != nil {
		wipeSecrets(extraSecrets)
		return IsolatedNodeCompileResult{}, err
	}

	// Build human-readable entry-to-exit chain summary: Entry -> ... -> Target
	entryNode := chain[len(chain)-1]
	chainNames := make([]string, 0, len(chain))
	for i := len(chain) - 1; i >= 0; i-- {
		label := strings.TrimSpace(chain[i].Name)
		if label == "" {
			label = fmt.Sprintf("%s:%d", chain[i].Server, chain[i].Port)
		}
		chainNames = append(chainNames, fmt.Sprintf("%s (%s)", label, strings.ToUpper(chain[i].Protocol)))
	}

	return IsolatedNodeCompileResult{
		ConfigJSON:   cfgBytes,
		ExtraSecrets: extraSecrets,
		Node:         targetNode,
		EntryNode:    entryNode,
		EntryServer:  strings.TrimSpace(entryNode.Server),
		EntryPort:    entryNode.Port,
		EntryHostID:  strings.TrimSpace(entryNode.HostID),
		ChainSummary: strings.Join(chainNames, " -> "),
		HopCount:     len(chain),
	}, nil
}
