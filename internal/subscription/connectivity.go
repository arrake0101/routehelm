package subscription

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

// TestProfileConnectivity runs an on-demand compile + per-policy-group outbound reachability test
// without blocking normal fast PublishSubscription workflows.
func (m *Manager) TestProfileConnectivity(ctx context.Context, profileID string) (ProfileConnectivityResult, error) {
	start := time.Now()
	cleanID := strings.TrimSpace(profileID)
	if cleanID == "" {
		profiles, err := m.ListSubscriptionProfiles(ctx)
		if err != nil || len(profiles) == 0 {
			return ProfileConnectivityResult{}, fmt.Errorf("%w: subscription profileId is required", ErrInvalidInput)
		}
		cleanID = profiles[0].ID
	}

	rec, err := m.store.GetSubscriptionProfile(ctx, cleanID)
	if err != nil {
		return ProfileConnectivityResult{}, err
	}
	profile := subProfileRecordToDTO(rec)

	out := ProfileConnectivityResult{
		ProfileID:    profile.ID,
		ProfileName:  profile.Name,
		TargetFormat: profile.TargetFormat,
		Groups:       []GroupConnectivityCheck{},
	}

	art, cerr := m.compileProfile(ctx, profile)
	for i := range art.ExtraSecrets {
		art.ExtraSecrets[i] = ""
	}
	for i := range art.Content {
		art.Content[i] = 0
	}

	out.ValidatorMode = art.Preview.ValidatorMode
	out.NodeCount = art.Preview.NodeCount
	out.Warnings = append(out.Warnings, art.Preview.Warnings...)

	if cerr != nil || !art.Preview.OK {
		out.CompileOK = false
		out.OK = false
		out.DurationMs = time.Since(start).Milliseconds()
		msg := "compile validation failed"
		if cerr != nil {
			msg = m.scrubStr(cerr.Error())
		}
		out.Summary = msg
		return out, nil
	}
	out.CompileOK = true

	rpRec, err := m.store.GetRoutingProfile(ctx, firstNonEmpty(profile.RoutingProfileID, OfficialRoutingProfileID))
	if err != nil {
		return ProfileConnectivityResult{}, err
	}
	routing := routingProfileRecordToDTO(rpRec)
	allNodes, err := m.listAllNodes(ctx)
	if err != nil {
		return ProfileConnectivityResult{}, err
	}
	selected, byID, _ := filterNodes(allNodes, profile.NodeFilter)

	groups := routing.PolicyGroups
	if len(groups) == 0 {
		groups = DefaultOfficialPolicyGroups()
	}

	relayCandidates := selectRelayCandidateNodes(selected)
	var defaultRelayNode *ProxyNode
	for _, g := range groups {
		if strings.EqualFold(g.Role, "relay") && g.DefaultNodeID != "" {
			for i := range relayCandidates {
				if relayCandidates[i].ID == g.DefaultNodeID {
					defaultRelayNode = &relayCandidates[i]
					break
				}
			}
		}
	}
	if defaultRelayNode == nil && len(relayCandidates) > 0 {
		defaultRelayNode = &relayCandidates[0]
	}

	type dialTarget struct {
		endpoint string
		protocol string
		cachedMs int
	}
	type dialOutcome struct {
		reachable bool
		latencyMs int64
		message   string
	}

	uniqueTargets := make(map[string]dialTarget)
	type pendingGroup struct {
		spec       PolicyGroupSpec
		pickedNode *ProxyNode
		entryNode  *ProxyNode
		viaRelay   bool
	}
	pending := make([]pendingGroup, 0, len(groups))

	for _, g := range groups {
		var cands []ProxyNode
		if strings.EqualFold(g.Role, "relay") {
			cands = relayCandidates
		} else {
			cands = candidateNodesForPolicyGroup(selected, g)
		}
		if len(cands) == 0 {
			if strings.EqualFold(g.Role, "relay") {
				continue
			}
			pending = append(pending, pendingGroup{spec: g})
			continue
		}
		picked := cands[0]
		if g.DefaultNodeID != "" {
			for _, cn := range cands {
				if cn.ID == g.DefaultNodeID {
					picked = cn
					break
				}
			}
		}
		entry := picked
		viaRelay := false
		det := NormalizeDetourNodeID(picked.DetourNodeID)
		if det == DetourRelayGroupSentinel {
			viaRelay = true
			if defaultRelayNode != nil {
				entry = *defaultRelayNode
			}
		} else if det != "" {
			if parent, ok := byID[det]; ok {
				entry = parent
			}
		}
		ep := net.JoinHostPort(strings.TrimSpace(entry.Server), fmt.Sprintf("%d", entry.Port))
		uniqueTargets[ep] = dialTarget{
			endpoint: ep,
			protocol: entry.Protocol,
			cachedMs: entry.RTTMs,
		}
		pCopy := picked
		eCopy := entry
		pending = append(pending, pendingGroup{
			spec:       g,
			pickedNode: &pCopy,
			entryNode:  &eCopy,
			viaRelay:   viaRelay,
		})
	}

	outcomes := make(map[string]dialOutcome, len(uniqueTargets))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for ep, dt := range uniqueTargets {
		wg.Add(1)
		go func(endpoint string, target dialTarget) {
			defer wg.Done()
			res := probeTCPOrUDPTarget(ctx, endpoint, target.protocol, target.cachedMs)
			res.message = m.scrubStr(res.message)
			mu.Lock()
			outcomes[endpoint] = res
			mu.Unlock()
		}(ep, dt)
	}
	wg.Wait()

	reachableCount := 0
	checks := make([]GroupConnectivityCheck, 0, len(pending))
	for _, pg := range pending {
		chk := GroupConnectivityCheck{
			GroupID:     pg.spec.ID,
			GroupName:   pg.spec.Name,
			GroupNameEN: pg.spec.NameEN,
			Role:        pg.spec.Role,
		}
		if pg.pickedNode == nil {
			chk.Reachable = false
			if strings.EqualFold(pg.spec.Role, "strict") {
				chk.Message = "locked to block (0 strict nodes; other groups unaffected)"
			} else {
				chk.Message = "no active candidate nodes in group"
			}
			checks = append(checks, chk)
			continue
		}
		chk.SelectedNode = pg.pickedNode.Name
		chk.Protocol = pg.pickedNode.Protocol
		chk.ViaRelayGroup = pg.viaRelay
		if pg.viaRelay && pg.entryNode != nil && pg.entryNode.ID != pg.pickedNode.ID {
			chk.RelayNode = pg.entryNode.Name
		}
		ep := net.JoinHostPort(strings.TrimSpace(pg.entryNode.Server), fmt.Sprintf("%d", pg.entryNode.Port))
		oc := outcomes[ep]
		chk.Endpoint = m.scrubStr(ep)
		chk.Reachable = oc.reachable
		chk.LatencyMs = oc.latencyMs
		chk.Message = oc.message
		if chk.Reachable {
			reachableCount++
		}
		checks = append(checks, chk)
	}

	out.Groups = checks
	out.TotalGroups = len(checks)
	out.ReachableGroups = reachableCount
	out.OK = out.CompileOK && (out.TotalGroups == 0 || out.ReachableGroups > 0)
	out.DurationMs = time.Since(start).Milliseconds()
	out.Summary = fmt.Sprintf("Compiled (%s) · %d/%d group(s) reachable in %d ms", out.ValidatorMode, out.ReachableGroups, out.TotalGroups, out.DurationMs)
	return out, nil
}

func probeTCPOrUDPTarget(ctx context.Context, endpoint, proto string, cachedRTTMs int) struct {
	reachable bool
	latencyMs int64
	message   string
} {
	p := strings.ToLower(strings.TrimSpace(proto))
	if p == "hysteria2" || p == "tuic" {
		// QUIC/UDP protocols do not accept TCP SYN; verify DNS resolution + UDP socket open.
		t0 := time.Now()
		d := net.Dialer{Timeout: 2 * time.Second}
		conn, err := d.DialContext(ctx, "udp", endpoint)
		if err != nil {
			return struct {
				reachable bool
				latencyMs int64
				message   string
			}{false, 0, fmt.Sprintf("UDP resolve/socket failed: %v", err)}
		}
		_ = conn.Close()
		ms := time.Since(t0).Milliseconds()
		if cachedRTTMs > 0 {
			ms = int64(cachedRTTMs)
		}
		if ms <= 0 {
			ms = 1
		}
		return struct {
			reachable bool
			latencyMs int64
			message   string
		}{true, ms, "QUIC/UDP endpoint resolved"}
	}

	dialCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	var d net.Dialer
	conn, err := d.DialContext(dialCtx, "tcp", endpoint)
	if err != nil {
		return struct {
			reachable bool
			latencyMs int64
			message   string
		}{false, 0, fmt.Sprintf("TCP dial failed: %v", err)}
	}
	_ = conn.Close()
	ms := time.Since(t0).Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	return struct {
		reachable bool
		latencyMs int64
		message   string
	}{true, ms, "TCP handshake succeeded"}
}

func selectRelayCandidateNodes(nodes []ProxyNode) []ProxyNode {
	out := make([]ProxyNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled" {
			continue
		}
		if IsPlaintextResidentialProtocol(n.Protocol) {
			continue
		}
		if NormalizeDetourNodeID(n.DetourNodeID) != "" {
			continue
		}
		out = append(out, n)
	}
	return out
}

func candidateNodesForPolicyGroup(nodes []ProxyNode, g PolicyGroupSpec) []ProxyNode {
	role := strings.ToLower(strings.TrimSpace(g.Role))
	if role == "relay" {
		return selectRelayCandidateNodes(nodes)
	}
	var strict, quality, proxy, download, active []ProxyNode
	for _, n := range nodes {
		if n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled" {
			continue
		}
		active = append(active, n)
		switch strings.ToLower(strings.TrimSpace(n.Tier)) {
		case "strict":
			strict = append(strict, n)
		case "quality":
			quality = append(quality, n)
		case "proxy":
			proxy = append(proxy, n)
		case "download":
			download = append(download, n)
		}
	}
	var pool []ProxyNode
	switch role {
	case "strict":
		pool = append(pool, strict...)
		if g.DefaultNodeID != "" {
			for _, n := range active {
				if n.ID == g.DefaultNodeID && (!g.StrictNoExternalSub || n.SourceType != "subscription") {
					already := false
					for _, ex := range pool {
						if ex.ID == n.ID {
							already = true
							break
						}
					}
					if !already {
						pool = append([]ProxyNode{n}, pool...)
					}
				}
			}
		}
	case "quality":
		if len(quality) > 0 {
			pool = quality
		} else if len(proxy) > 0 {
			pool = proxy
		} else {
			pool = active
		}
	case "download":
		if len(download) > 0 {
			pool = download
		} else if len(proxy) > 0 {
			pool = proxy
		} else {
			pool = active
		}
	case "proxy", "custom", "":
		if role == "proxy" && len(proxy) > 0 {
			pool = proxy
		} else {
			pool = active
		}
	default:
		pool = active
	}
	// Ensure explicitly pinned DefaultNodeID is included when non-subscription/allowed
	if g.DefaultNodeID != "" && role != "strict" {
		for _, n := range active {
			if n.ID == g.DefaultNodeID {
				already := false
				for _, ex := range pool {
					if ex.ID == n.ID {
						already = true
						break
					}
				}
				if !already {
					pool = append([]ProxyNode{n}, pool...)
				}
				break
			}
		}
	}
	return pool
}
