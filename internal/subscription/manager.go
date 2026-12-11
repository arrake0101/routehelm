package subscription

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

type Manager struct {
	homeDir    string
	store      *store.Store
	vault      *vault.Vault
	sshMgr     *ssh.Manager
	httpClient *http.Client
	emitFn     func(event string, data any)
	logFn      func(category, level, source, msg string, meta map[string]any)

	pooledMu       sync.Mutex
	pooledHTTP     *http.Client
	pooledLoopback bool
	cfDeps         CloudflarePublishDeps
}

// Close releases idle HTTP keep-alive connections held by the subscription manager.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.pooledMu.Lock()
	hc := m.pooledHTTP
	m.pooledHTTP = nil
	m.pooledMu.Unlock()
	if hc != nil {
		hc.CloseIdleConnections()
	}
}

func (m *Manager) getHTTPClient(allowLoop bool) *http.Client {
	if allowLoop && m.httpClient != nil {
		return m.httpClient
	}
	m.pooledMu.Lock()
	defer m.pooledMu.Unlock()
	if m.pooledHTTP != nil && m.pooledLoopback == allowLoop {
		return m.pooledHTTP
	}
	if m.pooledHTTP != nil {
		m.pooledHTTP.CloseIdleConnections()
	}
	m.pooledHTTP = netsec.NewPooledSafeHTTPClient(45*time.Second, allowLoop, nil, nil)
	m.pooledLoopback = allowLoop
	return m.pooledHTTP
}

func NewManager(
	homeDir string,
	st *store.Store,
	v *vault.Vault,
	sshMgr *ssh.Manager,
	httpClient *http.Client,
	emitFn func(event string, data any),
	logFn func(category, level, source, msg string, meta map[string]any),
) *Manager {
	m := &Manager{
		homeDir:    strings.TrimSpace(homeDir),
		store:      st,
		vault:      v,
		sshMgr:     sshMgr,
		httpClient: httpClient,
		emitFn:     emitFn,
		logFn:      logFn,
	}
	if v != nil && st != nil {
		v.AddRefScanner(st.SubscriptionVaultRefScanner())
	}
	return m
}

func (m *Manager) emit(event string, data any) {
	if m == nil || m.emitFn == nil {
		return
	}
	if m.vault != nil {
		data = m.vault.ScrubAny(data)
	}
	m.emitFn(event, data)
}

func (m *Manager) logEvent(level, source, msg string, meta map[string]any) {
	if m == nil || m.logFn == nil {
		return
	}
	if m.vault != nil {
		msg = m.vault.ScrubText(msg)
	}
	m.logFn("subscription", level, source, msg, meta)
}

func (m *Manager) scrubStr(s string) string {
	if m != nil && m.vault != nil {
		return m.vault.ScrubText(s)
	}
	return s
}

func (m *Manager) scrubWithExtras(s string, extras []string) string {
	if m != nil && m.vault != nil {
		return m.vault.ScrubText(s, extras...)
	}
	out := s
	for _, sec := range extras {
		if len(sec) >= 4 {
			out = strings.ReplaceAll(out, sec, "[REDACTED]")
		}
	}
	return out
}

// ============================================================
// 1. Subscription Sources CRUD + Diff Sync
// ============================================================

func (m *Manager) ListSources(ctx context.Context) ([]SubscriptionSource, error) {
	recs, err := m.store.ListSubscriptionSources(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := m.store.CountProxyNodesBySubscription(ctx)
	if err != nil || counts == nil {
		counts = make(map[string]int)
	}
	out := make([]SubscriptionSource, 0, len(recs))
	for _, r := range recs {
		dto := sourceRecordToDTO(r)
		dto.NodeCount = counts[r.ID]
		out = append(out, dto)
	}
	return out, nil
}

func (m *Manager) SaveSource(ctx context.Context, in SaveSourceInput) (SubscriptionSource, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return SubscriptionSource{}, fmt.Errorf("%w: source name is required", ErrInvalidInput)
	}
	defaultTier, err := ValidateSourceDefaultTier(in.DefaultTier)
	if err != nil {
		return SubscriptionSource{}, err
	}
	if inc := strings.TrimSpace(in.FilterIncludeRegex); inc != "" {
		if _, rerr := regexp.Compile(inc); rerr != nil {
			return SubscriptionSource{}, fmt.Errorf("%w: invalid filterIncludeRegex: %v", ErrInvalidInput, rerr)
		}
	}
	exc := strings.TrimSpace(in.FilterExcludeRegex)
	if exc != "" {
		if _, rerr := regexp.Compile(exc); rerr != nil {
			return SubscriptionSource{}, fmt.Errorf("%w: invalid filterExcludeRegex: %v", ErrInvalidInput, rerr)
		}
	}

	var existing store.SubscriptionSourceRecord
	var hasExisting bool
	if id := strings.TrimSpace(in.ID); id != "" {
		if rec, gerr := m.store.GetSubscriptionSource(ctx, id); gerr == nil {
			existing = rec
			hasExisting = true
		}
	}

	urlRef := strings.TrimSpace(in.URLSecretRef)
	if urlRef == "" && hasExisting {
		urlRef = existing.URLSecretRef
	}
	var oldRefToCleanup string
	if rawURL := strings.TrimSpace(in.URL); rawURL != "" {
		u, uerr := url.Parse(rawURL)
		if uerr != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.TrimSpace(u.Host) == "" {
			return SubscriptionSource{}, fmt.Errorf("%w: subscription URL must be valid http(s)", ErrInvalidInput)
		}
		if m.vault == nil {
			return SubscriptionSource{}, errors.New("vault unavailable")
		}
		meta, serr := m.vault.Store(ctx, vault.ScopeSub, "Sub URL: "+name, vault.KindSubscriptionURL, vault.SecretPayload{
			Secret: rawURL,
		})
		if serr != nil {
			return SubscriptionSource{}, serr
		}
		if urlRef != "" && urlRef != meta.Ref {
			oldRefToCleanup = urlRef
		}
		urlRef = meta.Ref
	}
	if urlRef == "" {
		return SubscriptionSource{}, fmt.Errorf("%w: subscription url or urlSecretRef is required", ErrInvalidInput)
	}
	if !vault.IsValidVaultRef(urlRef) || !strings.HasPrefix(urlRef, "vault://sub/") {
		return SubscriptionSource{}, fmt.Errorf("%w: urlSecretRef must be a valid vault://sub/ reference", ErrInvalidInput)
	}
	if strings.TrimSpace(in.URL) == "" && urlRef != existing.URLSecretRef && m.vault != nil {
		_, meta, rerr := m.vault.Resolve(ctx, urlRef)
		if rerr != nil {
			return SubscriptionSource{}, fmt.Errorf("%w: urlSecretRef cannot be resolved: %v", ErrInvalidInput, rerr)
		}
		if meta.Kind != vault.KindSubscriptionURL {
			return SubscriptionSource{}, fmt.Errorf("%w: urlSecretRef must reference a subscription_url credential", ErrInvalidInput)
		}
	}

	ua := strings.TrimSpace(in.UserAgent)
	if ua == "" {
		if hasExisting && existing.UserAgent != "" {
			ua = existing.UserAgent
		} else {
			ua = "auto"
		}
	}
	if !hasExisting && exc == "" && in.FilterExcludeRegex == "" {
		exc = DefaultSourceExcludeRegex
	}

	rec := existing
	rec.ID = strings.TrimSpace(in.ID)
	rec.Name = name
	rec.URLSecretRef = urlRef
	rec.UserAgent = ua
	rec.SyncCron = strings.TrimSpace(in.SyncCron)
	rec.FilterIncludeRegex = strings.TrimSpace(in.FilterIncludeRegex)
	rec.FilterExcludeRegex = exc
	rec.NamePrefix = strings.TrimSpace(in.NamePrefix)
	rec.DefaultTier = defaultTier

	saved, err := m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
	if err != nil {
		return SubscriptionSource{}, err
	}
	if oldRefToCleanup != "" && m.vault != nil {
		_ = m.vault.Delete(ctx, oldRefToCleanup)
	}
	dto := sourceRecordToDTO(saved)
	m.emit("subscription:updated", map[string]any{"kind": "source", "action": "saved", "id": dto.ID})
	return dto, nil
}

func (m *Manager) DeleteSource(ctx context.Context, id string) error {
	rec, err := m.store.GetSubscriptionSource(ctx, id)
	if err != nil {
		return err
	}
	// Delete child proxy_nodes belonging to this source + collect their vault://node/* refs
	children, _ := m.store.ListProxyNodesBySubscription(ctx, rec.ID)
	var orphanRefs []string
	for _, n := range children {
		if err := m.store.DeleteProxyNode(ctx, n.ID); err == nil && n.SecretRef != "" {
			orphanRefs = append(orphanRefs, n.SecretRef)
		}
	}
	if err := m.store.DeleteSubscriptionSource(ctx, rec.ID); err != nil {
		return err
	}
	if m.vault != nil {
		if rec.URLSecretRef != "" {
			_ = m.vault.Delete(ctx, rec.URLSecretRef)
		}
		for _, ref := range orphanRefs {
			_ = m.vault.Delete(ctx, ref)
		}
	}
	m.emit("subscription:updated", map[string]any{"kind": "source", "action": "deleted", "id": rec.ID})
	return nil
}

// SyncSource fetches the external subscription URL from Vault via netsec SSRF/proxy-safe HTTP client,
// parses all 3 formats (URI/Clash YAML/sing-box JSON), applies regex filters + safe defaultTier,
// runs fingerprint Diff preserving manual tier/tierLocked/tags/status, and deletes orphaned Vault secrets!
func (m *Manager) SyncSource(ctx context.Context, sourceID string) (SyncSourceResult, error) {
	rec, err := m.store.GetSubscriptionSource(ctx, sourceID)
	if err != nil {
		return SyncSourceResult{}, err
	}
	defaultTier, err := ValidateSourceDefaultTier(rec.DefaultTier)
	if err != nil {
		return SyncSourceResult{}, err
	}
	if m.vault == nil {
		return SyncSourceResult{}, errors.New("vault unavailable")
	}
	urlPayload, _, err := m.vault.Resolve(ctx, rec.URLSecretRef)
	if err != nil {
		return SyncSourceResult{}, fmt.Errorf("resolve subscription URL secret: %w", err)
	}
	rawURL := strings.TrimSpace(urlPayload.Secret)
	defer func() { rawURL = "" }()

	allowLoop := allowLoopbackHTTP()
	if _, verr := netsec.ValidatePublicURL(rawURL, allowLoop); verr != nil {
		cleanErr := m.scrubWithExtras(verr.Error(), []string{rawURL})
		rec.LastError = cleanErr
		_, _ = m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
		return SyncSourceResult{}, fmt.Errorf("subscription URL blocked: %s", cleanErr)
	}

	client := m.getHTTPClient(allowLoop)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return SyncSourceResult{}, fmt.Errorf("build subscription request failed")
	}
	ua := strings.TrimSpace(rec.UserAgent)
	if ua == "" || strings.EqualFold(ua, "auto") {
		ua = DefaultAutoSubscriptionUserAgent
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		cleanErr := m.scrubWithExtras(err.Error(), []string{rawURL})
		rec.LastError = cleanErr
		_, _ = m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
		return SyncSourceResult{}, fmt.Errorf("fetch subscription failed: %s", cleanErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := fmt.Sprintf("subscription upstream returned HTTP %d", resp.StatusCode)
		rec.LastError = msg
		_, _ = m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
		return SyncSourceResult{}, errors.New(msg)
	}

	const maxSubBodyBytes = 16 << 20
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxSubBodyBytes+1))
	if rerr != nil {
		return SyncSourceResult{}, fmt.Errorf("read subscription body: %w", rerr)
	}
	if len(body) > maxSubBodyBytes {
		msg := "subscription payload exceeds 16 MiB safety limit"
		rec.LastError = msg
		_, _ = m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
		return SyncSourceResult{}, fmt.Errorf("%w: %s", ErrInvalidInput, msg)
	}
	quota := ParseSubscriptionUserInfo(resp.Header.Get("Subscription-Userinfo"))

	parsed, formatDetected, warnings, perr := ParseSubscriptionPayload(body)
	if perr != nil {
		rec.LastError = perr.Error()
		_, _ = m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
		return SyncSourceResult{}, perr
	}
	rec.TotalNodeCount = len(parsed)
	quota = ExtractQuotaFromNoticeNodes(parsed, quota)

	var incRe, excRe *regexp.Regexp
	if strings.TrimSpace(rec.FilterIncludeRegex) != "" {
		incRe, _ = regexp.Compile(rec.FilterIncludeRegex)
	}
	if strings.TrimSpace(rec.FilterExcludeRegex) != "" {
		excRe, _ = regexp.Compile(rec.FilterExcludeRegex)
	}

	existingNodes, _ := m.store.ListProxyNodesBySubscription(ctx, rec.ID)
	existingByFP := make(map[string]store.ProxyNodeRecord, len(existingNodes))
	for _, en := range existingNodes {
		existingByFP[en.StableFingerprint] = en
	}

	seenFPs := make(map[string]bool, len(parsed))
	res := SyncSourceResult{
		FormatDetected: formatDetected,
		Warnings:       warnings,
	}
	nodesToUpsert := make([]store.ProxyNodeRecord, 0, len(parsed))
	var createdSecretRefs []string
	var staleSecretRefs []string

	for _, pn := range parsed {
		if excRe != nil && excRe.MatchString(pn.Name) {
			res.FilteredOutCount++
			continue
		}
		if incRe != nil && !incRe.MatchString(pn.Name) {
			res.FilteredOutCount++
			continue
		}
		displayName := pn.Name
		if rec.NamePrefix != "" && !strings.HasPrefix(displayName, rec.NamePrefix) {
			displayName = rec.NamePrefix + displayName
		}
		if seenFPs[pn.StableFingerprint] {
			continue
		}
		seenFPs[pn.StableFingerprint] = true

		cfgBytes, _ := json.Marshal(pn.PublicConfig)
		prev, existed := existingByFP[pn.StableFingerprint]

		secretRef := prev.SecretRef
		if pn.SecretPayload != "" {
			unchanged := false
			if existed && secretRef != "" {
				if cur, _, rerr := m.vault.Resolve(ctx, secretRef); rerr == nil && cur.Secret == pn.SecretPayload {
					unchanged = true
				}
			}
			if !unchanged {
				meta, serr := m.vault.Store(ctx, vault.ScopeNode, "Node: "+displayName, vault.KindNodeSecret, vault.SecretPayload{
					Secret: pn.SecretPayload,
				})
				if serr != nil {
					for _, ref := range createdSecretRefs {
						_ = m.vault.Delete(ctx, ref)
					}
					return SyncSourceResult{}, serr
				}
				if secretRef != "" && secretRef != meta.Ref {
					staleSecretRefs = append(staleSecretRefs, secretRef)
				}
				createdSecretRefs = append(createdSecretRefs, meta.Ref)
				secretRef = meta.Ref
			}
		}

		detourID := NormalizeDetourNodeID(prev.DetourNodeID)
		if IsPlaintextResidentialProtocol(pn.Protocol) && detourID == "" {
			detourID = DetourRelayGroupSentinel
		}
		nodeRec := store.ProxyNodeRecord{
			ID:                prev.ID,
			Name:              displayName,
			SourceType:        "subscription",
			SubscriptionID:    rec.ID,
			StableFingerprint: pn.StableFingerprint,
			Protocol:          pn.Protocol,
			Server:            pn.Server,
			Port:              pn.Port,
			ConfigJSON:        string(cfgBytes),
			SecretRef:         secretRef,
			DetourNodeID:      detourID,
			Tier:              defaultTier,
			TierLocked:        false,
			Region:            pn.Region,
			Multiplier:        pn.Multiplier,
			TagsJSON:          "[]",
			Status:            "active",
			CreatedAt:         prev.CreatedAt,
		}
		if existed {
			// Preserve user's manual tier, tierLocked, tags, status, and metrics!
			nodeRec.Tier = prev.Tier
			nodeRec.TierLocked = prev.TierLocked
			nodeRec.TagsJSON = prev.TagsJSON
			nodeRec.Status = prev.Status
			nodeRec.IPQualitySummary = prev.IPQualitySummary
			nodeRec.RTTMs = prev.RTTMs
			nodeRec.ThroughputMbps = prev.ThroughputMbps
			nodeRec.LastTestedAt = prev.LastTestedAt
			res.UpdatedCount++
			if prev.TierLocked || prev.Tier != defaultTier {
				res.PreservedTierCount++
			}
		} else {
			res.AddedCount++
		}
		nodesToUpsert = append(nodesToUpsert, nodeRec)
	}

	if uerr := m.store.UpsertProxyNodesBatch(ctx, m.vault, nodesToUpsert); uerr != nil {
		for _, ref := range createdSecretRefs {
			_ = m.vault.Delete(ctx, ref)
		}
		return SyncSourceResult{}, uerr
	}
	for _, oldRef := range staleSecretRefs {
		_ = m.vault.Delete(ctx, oldRef)
	}

	// Remove vanished nodes + clean up their orphaned Vault secrets!
	for fp, oldNode := range existingByFP {
		if seenFPs[fp] {
			continue
		}
		if derr := m.store.DeleteProxyNode(ctx, oldNode.ID); derr == nil {
			res.RemovedCount++
			if oldNode.SecretRef != "" {
				_ = m.vault.Delete(ctx, oldNode.SecretRef)
			}
		}
	}

	// Update source quota & sync metadata
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if quota.TotalBytes > 0 || quota.UploadBytes > 0 || quota.DownloadBytes > 0 {
		rec.UploadBytes = quota.UploadBytes
		rec.DownloadBytes = quota.DownloadBytes
		rec.TotalBytes = quota.TotalBytes
	}
	if quota.ExpireAt != "" {
		rec.ExpireAt = quota.ExpireAt
	}
	rec.LastSyncedAt = now
	rec.LastError = ""
	updatedSrc, err := m.store.UpsertSubscriptionSource(ctx, m.vault, rec)
	if err != nil {
		return SyncSourceResult{}, err
	}

	res.Source = sourceRecordToDTO(updatedSrc)
	res.TotalNodes = len(seenFPs)
	res.Source.NodeCount = res.TotalNodes

	m.logEvent("info", "subscription.sync", fmt.Sprintf("Synced source %q (%s): +%d ~%d -%d (total=%d)", rec.Name, formatDetected, res.AddedCount, res.UpdatedCount, res.RemovedCount, res.TotalNodes), nil)
	m.emit("subscription:updated", map[string]any{"kind": "source", "action": "synced", "id": rec.ID})
	return res, nil
}

// ============================================================
// 2. Proxy Nodes Pool CRUD + Self-Hosted Sync + Manual Import
// ============================================================

func (m *Manager) listAllNodes(ctx context.Context) ([]ProxyNode, error) {
	recs, err := m.store.ListProxyNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProxyNode, 0, len(recs))
	for _, r := range recs {
		out = append(out, proxyNodeRecordToDTO(r))
	}
	return out, nil
}

func (m *Manager) ListNodes(ctx context.Context, filter SubscriptionNodeFilter) ([]ProxyNode, error) {
	all, err := m.listAllNodes(ctx)
	if err != nil {
		return nil, err
	}
	return applyListNodeFilter(all, filter), nil
}

func applyListNodeFilter(allNodes []ProxyNode, filter SubscriptionNodeFilter) []ProxyNode {
	activeOnly := filter.ActiveOnly != nil && *filter.ActiveOnly
	mode := strings.ToLower(strings.TrimSpace(filter.SelectionMode))
	srcSet := toLowerSet(filter.SourceTypes)
	sourceIDSet := toExactSet(filter.SourceIDs)
	includeIDSet := toExactSet(filter.IncludeNodeIDs)
	excludeIDSet := toExactSet(filter.ExcludeNodeIDs)
	tierSet := toLowerSet(filter.Tiers)
	regionSet := toUpperSet(filter.Regions)
	protoSet := toLowerSet(filter.Protocols)
	if !activeOnly && mode == "" && filter.IncludeExternalSubscriptions == nil &&
		len(srcSet) == 0 && len(sourceIDSet) == 0 && len(includeIDSet) == 0 && len(excludeIDSet) == 0 &&
		len(tierSet) == 0 && len(regionSet) == 0 && len(protoSet) == 0 && !filter.PrimaryPerHostOnly {
		return allNodes
	}
	if mode == "manual" {
		out := make([]ProxyNode, 0, len(includeIDSet))
		for _, n := range allNodes {
			if activeOnly && (n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled") {
				continue
			}
			if includeIDSet[n.ID] && !excludeIDSet[n.ID] {
				out = append(out, n)
			}
		}
		return out
	}
	primaryByHost := make(map[string]string)
	if filter.PrimaryPerHostOnly {
		for _, n := range allNodes {
			if n.SourceType == "self_hosted" && n.HostID != "" && n.IsPrimary {
				primaryByHost[n.HostID] = n.ID
			}
		}
	}
	seenHost := make(map[string]bool)
	out := make([]ProxyNode, 0, len(allNodes))
	for _, n := range allNodes {
		if activeOnly && (n.Status == "dead" || n.Status == "disabled" || n.Tier == "disabled") {
			continue
		}
		if excludeIDSet[n.ID] {
			continue
		}
		if includeIDSet[n.ID] {
			out = append(out, n)
			continue
		}
		if n.SourceType == "subscription" {
			if filter.IncludeExternalSubscriptions != nil && !*filter.IncludeExternalSubscriptions && len(sourceIDSet) == 0 && !srcSet["subscription"] {
				continue
			}
			if len(sourceIDSet) > 0 && !sourceIDSet[n.SubscriptionID] {
				continue
			}
		}
		if len(srcSet) > 0 && !srcSet[strings.ToLower(n.SourceType)] {
			continue
		}
		if len(tierSet) > 0 && !tierSet[strings.ToLower(n.Tier)] {
			continue
		}
		if len(regionSet) > 0 && !regionSet[strings.ToUpper(n.Region)] {
			continue
		}
		if len(protoSet) > 0 && !protoSet[strings.ToLower(n.Protocol)] {
			continue
		}
		if filter.PrimaryPerHostOnly && n.SourceType == "self_hosted" && n.HostID != "" {
			if pref, ok := primaryByHost[n.HostID]; ok {
				if n.ID != pref {
					continue
				}
			} else {
				if seenHost[n.HostID] {
					continue
				}
				seenHost[n.HostID] = true
			}
		}
		out = append(out, n)
	}
	return out
}

func (m *Manager) SaveNode(ctx context.Context, in ProxyNode) (ProxyNode, error) {
	proto, err := ValidateProtocol(in.Protocol)
	if err != nil {
		return ProxyNode{}, err
	}
	tier, err := ValidateNodeTier(in.Tier)
	if err != nil {
		return ProxyNode{}, err
	}
	if strings.TrimSpace(in.Server) == "" || in.Port <= 0 || in.Port > 65535 {
		return ProxyNode{}, fmt.Errorf("%w: valid server and port are required", ErrInvalidInput)
	}
	srcType := strings.TrimSpace(in.SourceType)
	if srcType == "" {
		srcType = "manual"
	}
	// Anti-bypass guard: NEVER allow SaveNode to promote ANY node (external, manual, or self-hosted)
	// into "strict" without explicit UpdateNodeTier(confirmStrict=true), unless the persisted node is already "strict".
	var existingNode store.ProxyNodeRecord
	var hasExistingNode bool
	if strings.TrimSpace(in.ID) != "" {
		if ex, gerr := m.store.GetProxyNode(ctx, in.ID); gerr == nil {
			existingNode = ex
			hasExistingNode = true
		}
	}
	if tier == "strict" && (!hasExistingNode || existingNode.Tier != "strict") {
		return ProxyNode{}, fmt.Errorf("%w: promoting node to 'strict' requires UpdateNodeTier with explicit confirmation", ErrConfirmRequired)
	}
	// Cross-scope Vault isolation: node secretRef MUST stay strictly within vault://node/ (and kind=node_secret).
	cleanSecretRef := strings.TrimSpace(in.SecretRef)
	if cleanSecretRef != "" {
		if !vault.IsValidVaultRef(cleanSecretRef) || !strings.HasPrefix(cleanSecretRef, "vault://node/") {
			return ProxyNode{}, fmt.Errorf("%w: node secretRef must be a valid vault://node/ reference", ErrInvalidInput)
		}
		if (!hasExistingNode || cleanSecretRef != existingNode.SecretRef) && m.vault != nil {
			if _, meta, rerr := m.vault.Resolve(ctx, cleanSecretRef); rerr != nil {
				return ProxyNode{}, fmt.Errorf("%w: node secretRef cannot be resolved: %v", ErrInvalidInput, rerr)
			} else if meta.Kind != vault.KindNodeSecret {
				return ProxyNode{}, fmt.Errorf("%w: node secretRef must reference a node_secret credential", ErrInvalidInput)
			}
		}
	}
	detourID := NormalizeDetourNodeID(in.DetourNodeID)
	in.DetourNodeID = detourID
	effStatus := strings.ToLower(strings.TrimSpace(firstNonEmpty(in.Status, "active")))

	// Plaintext Residential Direct-Dial Guard (exit_relay_guard):
	// Active http/socks nodes MUST use an encrypted detour relay (e.g. "__relay_group__") to avoid plaintext credential leaks over local ISP.
	if IsPlaintextResidentialProtocol(proto) && tier != "disabled" && effStatus != "disabled" && detourID == "" {
		return ProxyNode{}, fmt.Errorf(
			"%w: %w: active %s node %q must set detourNodeId (use %q or an encrypted transit node)",
			ErrInvalidInput, ErrExitRelayGuard, proto, firstNonEmpty(in.Name, in.Server), DetourRelayGroupSentinel,
		)
	}

	// Validate detour cycle before saving!
	if detourID != "" && detourID != DetourRelayGroupSentinel {
		if detourID == in.ID && in.ID != "" {
			return ProxyNode{}, ErrDetourCycle
		}
		allNodes, _ := m.listAllNodes(ctx)
		byID := make(map[string]ProxyNode, len(allNodes)+1)
		for _, n := range allNodes {
			byID[n.ID] = n
		}
		cand := in
		cand.Protocol = proto
		cand.Tier = tier
		if cand.ID == "" {
			cand.ID = "__pending__"
		}
		byID[cand.ID] = cand
		checkList := make([]ProxyNode, 0, len(byID))
		for _, n := range byID {
			checkList = append(checkList, n)
		}
		if cerr := validateDetourCycles(checkList, byID); cerr != nil {
			return ProxyNode{}, cerr
		}
	}

	tagsBytes, _ := json.Marshal(in.Tags)
	if len(in.Tags) == 0 {
		tagsBytes = []byte("[]")
	}
	var pubMap map[string]any
	if strings.TrimSpace(in.ConfigJSON) != "" {
		_ = json.Unmarshal([]byte(in.ConfigJSON), &pubMap)
	}
	fp := strings.TrimSpace(in.StableFingerprint)
	if fp == "" {
		fp = computeStableFingerprint(proto, in.Server, in.Port, pubMap)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = fmt.Sprintf("%s-%s:%d", strings.ToUpper(proto), in.Server, in.Port)
	}

	mult := strings.TrimSpace(in.Multiplier)
	if !hasExistingNode && mult == "" {
		mult = ExtractRateMultiplier(name)
	}
	saved, err := m.store.UpsertProxyNode(ctx, m.vault, store.ProxyNodeRecord{
		ID:                in.ID,
		Name:              name,
		SourceType:        srcType,
		HostID:            strings.TrimSpace(in.HostID),
		SubscriptionID:    strings.TrimSpace(in.SubscriptionID),
		StableFingerprint: fp,
		Protocol:          proto,
		Server:            strings.TrimSpace(in.Server),
		Port:              in.Port,
		ConfigJSON:        firstNonEmpty(in.ConfigJSON, "{}"),
		SecretRef:         strings.TrimSpace(in.SecretRef),
		DetourNodeID:      detourID,
		Tier:              tier,
		TierLocked:        in.TierLocked,
		IsPrimary:         in.IsPrimary,
		Region:            firstNonEmpty(in.Region, inferRegion(name)),
		Multiplier:        mult,
		TagsJSON:          string(tagsBytes),
		IPQualitySummary:  in.IPQualitySummary,
		RTTMs:             in.RTTMs,
		ThroughputMbps:    in.ThroughputMbps,
		Status:            firstNonEmpty(in.Status, "active"),
		LastTestedAt:      in.LastTestedAt,
		CreatedAt:         in.CreatedAt,
	})
	if err != nil {
		return ProxyNode{}, err
	}
	dto := proxyNodeRecordToDTO(saved)
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "saved", "id": dto.ID})
	return dto, nil
}

// UpdateNodeTier updates a node's tier and sets tierLocked=true.
// HARD SECURITY RULE: promoting ANY node to "strict" REQUIRES confirmStrict == true!
func (m *Manager) UpdateNodeTier(ctx context.Context, nodeID, tier string, confirmStrict bool) (ProxyNode, error) {
	cleanTier, err := ValidateNodeTier(tier)
	if err != nil {
		return ProxyNode{}, err
	}
	if cleanTier == "strict" && !confirmStrict {
		return ProxyNode{}, fmt.Errorf("%w: promoting node to 'strict' tier requires explicit confirmation", ErrConfirmRequired)
	}
	rec, err := m.store.GetProxyNode(ctx, nodeID)
	if err != nil {
		return ProxyNode{}, err
	}
	rec.Tier = cleanTier
	rec.TierLocked = true
	if cleanTier == "disabled" {
		rec.Status = "disabled"
	} else if rec.Status == "disabled" {
		rec.Status = "active"
	}
	saved, err := m.store.UpsertProxyNode(ctx, m.vault, rec)
	if err != nil {
		return ProxyNode{}, err
	}
	dto := proxyNodeRecordToDTO(saved)
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "tier_updated", "id": dto.ID, "tier": cleanTier})
	return dto, nil
}

func (m *Manager) SetHostPrimaryNode(ctx context.Context, hostID, nodeID string) ([]ProxyNode, error) {
	if strings.TrimSpace(nodeID) == "" {
		return nil, fmt.Errorf("%w: nodeId is required", ErrInvalidInput)
	}
	effectiveHostID := strings.TrimSpace(hostID)
	if effectiveHostID == "" {
		if rec, err := m.store.GetProxyNode(ctx, nodeID); err == nil {
			effectiveHostID = strings.TrimSpace(rec.HostID)
		}
	}
	if effectiveHostID == "" {
		return nil, fmt.Errorf("%w: hostId is required", ErrInvalidInput)
	}
	if err := m.store.SetHostPrimaryProxyNode(ctx, effectiveHostID, nodeID); err != nil {
		return nil, err
	}
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "primary_updated", "hostId": effectiveHostID, "nodeId": nodeID})
	return m.listAllNodes(ctx)
}

func (m *Manager) DeleteNode(ctx context.Context, id string) error {
	rec, err := m.store.GetProxyNode(ctx, id)
	if err != nil {
		return err
	}
	if err := m.store.DeleteProxyNode(ctx, rec.ID); err != nil {
		return err
	}
	if m.vault != nil && rec.SecretRef != "" {
		_ = m.vault.Delete(ctx, rec.SecretRef)
	}
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "deleted", "id": rec.ID})
	return nil
}

// ImportNodesFromText parses pasted URIs / Base64 / Clash YAML / sing-box JSON into manual proxy nodes.
func (m *Manager) ImportNodesFromText(ctx context.Context, in ImportNodesInput) (ImportNodesResult, error) {
	defaultTier, err := ValidateSourceDefaultTier(in.DefaultTier)
	if err != nil {
		return ImportNodesResult{}, err
	}
	parsed, formatDetected, warns, err := ParseSubscriptionPayload([]byte(in.RawText))
	if err != nil {
		return ImportNodesResult{}, err
	}
	res := ImportNodesResult{
		FormatDetected: formatDetected,
		Nodes:          make([]ProxyNode, 0, len(parsed)),
		Warnings:       warns,
	}
	for _, pn := range parsed {
		name := pn.Name
		if pfx := strings.TrimSpace(in.NamePrefix); pfx != "" && !strings.HasPrefix(name, pfx) {
			name = pfx + name
		}
		var secretRef string
		if pn.SecretPayload != "" && m.vault != nil {
			meta, serr := m.vault.Store(ctx, vault.ScopeNode, "Manual: "+name, vault.KindNodeSecret, vault.SecretPayload{
				Secret: pn.SecretPayload,
			})
			if serr != nil {
				res.SkippedCount++
				res.Warnings = append(res.Warnings, serr.Error())
				continue
			}
			secretRef = meta.Ref
		}
		cfgBytes, _ := json.Marshal(pn.PublicConfig)
		detourID := ""
		if IsPlaintextResidentialProtocol(pn.Protocol) {
			detourID = DetourRelayGroupSentinel
		}
		saved, serr := m.store.UpsertProxyNode(ctx, m.vault, store.ProxyNodeRecord{
			Name:              name,
			SourceType:        "manual",
			StableFingerprint: pn.StableFingerprint,
			Protocol:          pn.Protocol,
			Server:            pn.Server,
			Port:              pn.Port,
			ConfigJSON:        string(cfgBytes),
			SecretRef:         secretRef,
			DetourNodeID:      detourID,
			Tier:              defaultTier,
			Region:            pn.Region,
			Multiplier:        pn.Multiplier,
			TagsJSON:          "[]",
			Status:            "active",
		})
		if serr != nil {
			if secretRef != "" && m.vault != nil {
				_ = m.vault.Delete(ctx, secretRef)
			}
			res.SkippedCount++
			continue
		}
		res.ImportedCount++
		res.Nodes = append(res.Nodes, proxyNodeRecordToDTO(saved))
	}
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "imported", "count": res.ImportedCount})
	return res, nil
}

// UpsertSelfHostedNodes creates or updates N protocol nodes belonging to one self-hosted host
// (1 host = N protocol nodes, e.g. VLESS Vision isPrimary=true + AnyTLS secondary).
func (m *Manager) UpsertSelfHostedNodes(ctx context.Context, hostID string, specs []SelfHostedNodeSpec) ([]ProxyNode, error) {
	cleanHostID := strings.TrimSpace(hostID)
	if cleanHostID == "" {
		return nil, fmt.Errorf("%w: hostId is required", ErrInvalidInput)
	}
	existing, _ := m.store.ListProxyNodesByHost(ctx, cleanHostID)
	byProto := make(map[string]store.ProxyNodeRecord, len(existing))
	for _, e := range existing {
		byProto[strings.ToLower(e.Protocol)] = e
	}

	out := make([]ProxyNode, 0, len(specs))
	activeProtos := make(map[string]bool, len(specs))
	vaultChanged := false
	for _, sp := range specs {
		proto, err := ValidateProtocol(sp.Protocol)
		if err != nil {
			return nil, err
		}
		activeProtos[proto] = true
		pub := map[string]any{}
		secMap := map[string]string{}
		if proto == "vless" {
			flowVal := strings.TrimSpace(sp.Flow)
			if flowVal == "" {
				pub["flow"] = "xtls-rprx-vision"
			} else if !strings.EqualFold(flowVal, "none") {
				pub["flow"] = flowVal
			}
			pub["security"] = "reality"
			pub["sni"] = firstNonEmpty(sp.RealityServer, "www.apple.com")
			pub["fp"] = "chrome"
			pub["pbk"] = sp.RealityPublicKey
			pub["shortId"] = sp.RealityShortID
			secMap["uuid"] = sp.UUID
		} else if proto == "anytls" {
			pub["sni"] = firstNonEmpty(sp.RealityServer, "www.apple.com")
			if strings.TrimSpace(sp.RealityPublicKey) != "" && strings.TrimSpace(sp.RealityShortID) != "" {
				pub["security"] = "reality"
				pub["fp"] = "chrome"
				pub["pbk"] = strings.TrimSpace(sp.RealityPublicKey)
				pub["shortId"] = strings.TrimSpace(sp.RealityShortID)
			}
			secMap["password"] = sp.Password
		} else if proto == "hysteria2" {
			pub["sni"] = firstNonEmpty(sp.RealityServer, "www.bing.com")
			if certPem := strings.TrimSpace(sp.CertPEM); certPem != "" {
				pub["certPem"] = certPem
			} else {
				pub["insecure"] = true
			}
			if certSha := strings.TrimSpace(sp.CertSHA256); certSha != "" {
				pub["certSha256"] = certSha
			}
			secMap["password"] = sp.Password
		}
		pruneEmptyStrings(pub)
		cfgBytes, _ := json.Marshal(pub)
		secJSON := buildSecretJSON(secMap)

		prev, existed := byProto[proto]
		secretRef := prev.SecretRef
		var newRef string
		var oldRef string
		if secJSON != "" && m.vault != nil {
			meta, serr := m.vault.Store(ctx, vault.ScopeNode, fmt.Sprintf("SelfHosted %s (%s)", cleanHostID, proto), vault.KindNodeSecret, vault.SecretPayload{
				Secret: secJSON,
			})
			if serr != nil {
				return nil, serr
			}
			if secretRef != "" && secretRef != meta.Ref {
				oldRef = secretRef
			}
			newRef = meta.Ref
			secretRef = meta.Ref
			vaultChanged = true
		}

		tier := firstNonEmpty(sp.Tier, "quality")
		if existed && prev.TierLocked {
			tier = prev.Tier
		}
		name := strings.TrimSpace(sp.Name)
		if name == "" {
			name = fmt.Sprintf("%s-%s", cleanHostID, strings.ToUpper(proto))
		}
		saved, uerr := m.store.UpsertProxyNode(ctx, m.vault, store.ProxyNodeRecord{
			ID:                prev.ID,
			Name:              name,
			SourceType:        "self_hosted",
			HostID:            cleanHostID,
			StableFingerprint: computeStableFingerprint(proto, sp.Server, sp.Port, pub),
			Protocol:          proto,
			Server:            strings.TrimSpace(sp.Server),
			Port:              sp.Port,
			ConfigJSON:        string(cfgBytes),
			SecretRef:         secretRef,
			DetourNodeID:      prev.DetourNodeID,
			Tier:              tier,
			TierLocked:        prev.TierLocked,
			IsPrimary:         sp.IsPrimary,
			Region:            firstNonEmpty(sp.Region, prev.Region, inferRegion(name)),
			TagsJSON:          firstNonEmpty(prev.TagsJSON, "[]"),
			IPQualitySummary:  firstNonEmpty(sp.IPQualitySummary, prev.IPQualitySummary),
			RTTMs:             prev.RTTMs,
			ThroughputMbps:    prev.ThroughputMbps,
			Status:            "active",
			LastTestedAt:      prev.LastTestedAt,
			CreatedAt:         prev.CreatedAt,
		})
		if uerr != nil {
			if newRef != "" && m.vault != nil {
				_ = m.vault.Delete(ctx, newRef)
			}
			return nil, uerr
		}
		if oldRef != "" && m.vault != nil {
			_ = m.vault.Delete(ctx, oldRef)
		}
		out = append(out, proxyNodeRecordToDTO(saved))
	}

	if len(specs) > 0 {
		for _, prev := range existing {
			if !strings.EqualFold(prev.SourceType, "self_hosted") {
				continue
			}
			if activeProtos[strings.ToLower(prev.Protocol)] {
				continue
			}
			if derr := m.store.DeleteProxyNode(ctx, prev.ID); derr == nil {
				if strings.TrimSpace(prev.SecretRef) != "" && m.vault != nil {
					_ = m.vault.Delete(ctx, prev.SecretRef)
					vaultChanged = true
				}
			}
		}
	}

	if vaultChanged {
		m.emit("vault:updated", map[string]any{"kind": "node", "action": "self_hosted_synced", "hostId": cleanHostID})
	}
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "self_hosted_synced", "hostId": cleanHostID})
	return out, nil
}

// SyncSpeedtestMetricsToNodes writes v1 isolated quick speedtest RTT/throughput metrics onto proxy_nodes.
func (m *Manager) SyncSpeedtestMetricsToNodes(ctx context.Context, metrics []SpeedtestNodeMetric) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, mt := range metrics {
		nodes, err := m.store.ListProxyNodesByHost(ctx, mt.HostID)
		if err != nil {
			continue
		}
		for _, n := range nodes {
			if mt.Protocol != "" && !strings.EqualFold(n.Protocol, mt.Protocol) {
				continue
			}
			n.RTTMs = mt.RTTMs
			n.ThroughputMbps = mt.ThroughputMbps
			if mt.Status != "" {
				n.Status = mt.Status
			}
			n.LastTestedAt = now
			_, _ = m.store.UpsertProxyNode(ctx, m.vault, n)
		}
	}
	m.emit("subscription:updated", map[string]any{"kind": "node", "action": "metrics_synced"})
	return nil
}

// UpdateSelfHostedNodesHealthByHost synchronizes probe-hub health status ("active" | "degraded" | "dead")
// onto all non-disabled self_hosted proxy nodes belonging to hostID and emits subscription:updated when changed.
func (m *Manager) UpdateSelfHostedNodesHealthByHost(ctx context.Context, hostID, healthStatus, reason string) (int, error) {
	cleanHostID := strings.TrimSpace(hostID)
	if cleanHostID == "" {
		return 0, fmt.Errorf("%w: hostId is required", ErrInvalidInput)
	}
	cleanStatus := strings.ToLower(strings.TrimSpace(healthStatus))
	switch cleanStatus {
	case "active", "degraded", "dead":
	default:
		return 0, fmt.Errorf("%w: unsupported health status %q", ErrInvalidInput, healthStatus)
	}
	nodes, err := m.store.ListProxyNodesByHost(ctx, cleanHostID)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, n := range nodes {
		if n.SourceType != "self_hosted" || n.Tier == "disabled" || n.Status == "disabled" {
			continue
		}
		if n.Status == cleanStatus {
			continue
		}
		n.Status = cleanStatus
		if _, uerr := m.store.UpsertProxyNode(ctx, m.vault, n); uerr != nil {
			return changed, uerr
		}
		changed++
	}
	if changed > 0 {
		m.logEvent("info", "subscription.health", fmt.Sprintf("Updated %d self-hosted node(s) on %s to %s (%s)", changed, cleanHostID, cleanStatus, strings.TrimSpace(reason)), nil)
		m.emit("subscription:updated", map[string]any{
			"kind":    "node",
			"action":  "health_synced",
			"hostId":  cleanHostID,
			"status":  cleanStatus,
			"changed": changed,
			"reason":  strings.TrimSpace(reason),
		})
	}
	return changed, nil
}

// ============================================================
// 3. Routing Profiles CRUD
// ============================================================

func (m *Manager) ListRoutingProfiles(ctx context.Context) ([]RoutingProfile, error) {
	recs, err := m.store.ListRoutingProfiles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RoutingProfile, 0, len(recs))
	for _, r := range recs {
		out = append(out, routingProfileRecordToDTO(r))
	}
	return out, nil
}

func (m *Manager) SaveRoutingProfile(ctx context.Context, in RoutingProfile) (RoutingProfile, error) {
	if strings.TrimSpace(in.Name) == "" {
		return RoutingProfile{}, fmt.Errorf("%w: routing profile name is required", ErrInvalidInput)
	}
	seenGroupIDs := make(map[string]bool, len(in.PolicyGroups))
	for i := range in.PolicyGroups {
		role, rerr := ValidatePolicyGroupRole(in.PolicyGroups[i].Role)
		if rerr != nil {
			return RoutingProfile{}, rerr
		}
		in.PolicyGroups[i].Role = role
		gid := strings.TrimSpace(in.PolicyGroups[i].ID)
		gname := strings.TrimSpace(in.PolicyGroups[i].Name)
		if gid == "" {
			gid = gname
		}
		if gname == "" {
			gname = gid
		}
		if gid == "" || strings.ContainsAny(gid, ",\r\n\x00") || strings.ContainsAny(gname, ",\r\n\x00") {
			return RoutingProfile{}, fmt.Errorf("%w: policy group id/name cannot be empty or contain commas/control characters", ErrInvalidInput)
		}
		lowID := strings.ToLower(gid)
		if seenGroupIDs[lowID] {
			return RoutingProfile{}, fmt.Errorf("%w: duplicate policy group id %q", ErrInvalidInput, gid)
		}
		seenGroupIDs[lowID] = true
		in.PolicyGroups[i].ID = gid
		in.PolicyGroups[i].Name = gname
		in.PolicyGroups[i].NameEN = strings.TrimSpace(in.PolicyGroups[i].NameEN)
		in.PolicyGroups[i].DefaultNodeID = strings.TrimSpace(in.PolicyGroups[i].DefaultNodeID)
	}

	finalSlot, err := ValidateRoutingSlotWithGroups(firstNonEmpty(in.FinalSlot, "proxy"), in.PolicyGroups)
	if err != nil {
		return RoutingProfile{}, err
	}
	for i := range in.L1CustomRules {
		mt, mterr := ValidateRoutingMatchType(in.L1CustomRules[i].MatchType)
		if mterr != nil {
			return RoutingProfile{}, mterr
		}
		in.L1CustomRules[i].MatchType = mt
		for _, rawVal := range in.L1CustomRules[i].Values {
			if strings.ContainsAny(rawVal, ",\r\n\x00") {
				return RoutingProfile{}, fmt.Errorf("%w: routing rule value %q cannot contain commas or control characters", ErrInvalidInput, rawVal)
			}
		}
		s, serr := ValidateRoutingSlotWithGroups(in.L1CustomRules[i].Slot, in.PolicyGroups)
		if serr != nil {
			return RoutingProfile{}, serr
		}
		in.L1CustomRules[i].Slot = s
	}
	for i := range in.ScenarioPresets {
		for _, list := range [][]string{
			in.ScenarioPresets[i].Domains,
			in.ScenarioPresets[i].ProcessNames,
			in.ScenarioPresets[i].IPCIDRs,
			in.ScenarioPresets[i].RuleSetTags,
			in.ScenarioPresets[i].ExcludeRuleSetTags,
			in.ScenarioPresets[i].SniffExcludeDomains,
		} {
			for _, rawVal := range list {
				if strings.ContainsAny(rawVal, ",\r\n\x00") {
					return RoutingProfile{}, fmt.Errorf("%w: scenario preset value %q cannot contain commas or control characters", ErrInvalidInput, rawVal)
				}
			}
		}
		s, serr := ValidateRoutingSlotWithGroups(firstNonEmpty(in.ScenarioPresets[i].Slot, "direct"), in.PolicyGroups)
		if serr != nil {
			return RoutingProfile{}, serr
		}
		in.ScenarioPresets[i].Slot = s
	}
	for i := range in.L2RuleSets {
		for _, list := range [][]string{
			in.L2RuleSets[i].RuleSetTags,
			in.L2RuleSets[i].ExcludeRuleSetTags,
			in.L2RuleSets[i].Domains,
			in.L2RuleSets[i].ProcessNames,
		} {
			for _, rawTag := range list {
				if strings.ContainsAny(rawTag, ",\r\n\x00") {
					return RoutingProfile{}, fmt.Errorf("%w: rule-set tag %q cannot contain commas or control characters", ErrInvalidInput, rawTag)
				}
			}
		}
		s, serr := ValidateRoutingSlotWithGroups(in.L2RuleSets[i].Slot, in.PolicyGroups)
		if serr != nil {
			return RoutingProfile{}, serr
		}
		in.L2RuleSets[i].Slot = s
	}
	if in.L0Baseline.MobileMTU <= 0 {
		in.L0Baseline.MobileMTU = DefaultMobileMTU
	} else if in.L0Baseline.MobileMTU < 1280 || in.L0Baseline.MobileMTU > 1500 {
		return RoutingProfile{}, fmt.Errorf("%w: mobileMtu must be between 1280 and 1500", ErrInvalidInput)
	}
	if _, verr := validateCustomTemplatePath(in.CustomTemplatePath, m.homeDir); verr != nil {
		return RoutingProfile{}, verr
	}
	l0Env := persistedL0Envelope{
		RoutingBaseline: in.L0Baseline,
		V4Initialized:   true,
		PolicyGroups:    in.PolicyGroups,
		ScenarioPresets: in.ScenarioPresets,
	}
	l0Bytes, _ := json.Marshal(l0Env)
	l1Bytes, _ := json.Marshal(in.L1CustomRules)
	if len(in.L1CustomRules) == 0 {
		l1Bytes = []byte("[]")
	}
	l2Bytes, _ := json.Marshal(in.L2RuleSets)
	if len(in.L2RuleSets) == 0 {
		l2Bytes = []byte("[]")
	}
	saved, err := m.store.UpsertRoutingProfile(ctx, store.RoutingProfileRecord{
		ID:                 strings.TrimSpace(in.ID),
		Name:               strings.TrimSpace(in.Name),
		IsBuiltin:          in.ID == OfficialRoutingProfileID,
		Description:        strings.TrimSpace(in.Description),
		L0BaselineJSON:     string(l0Bytes),
		L1CustomRulesJSON:  string(l1Bytes),
		L2RuleSetsJSON:     string(l2Bytes),
		FinalSlot:          finalSlot,
		CustomTemplatePath: strings.TrimSpace(in.CustomTemplatePath),
		CreatedAt:          in.CreatedAt,
	})
	if err != nil {
		return RoutingProfile{}, err
	}
	dto := routingProfileRecordToDTO(saved)
	m.emit("subscription:updated", map[string]any{"kind": "routing_profile", "action": "saved", "id": dto.ID})
	return dto, nil
}

func (m *Manager) DeleteRoutingProfile(ctx context.Context, id string) error {
	if err := m.store.DeleteRoutingProfile(ctx, id); err != nil {
		return err
	}
	m.emit("subscription:updated", map[string]any{"kind": "routing_profile", "action": "deleted", "id": id})
	return nil
}

// ============================================================
// 4. Subscription Profiles CRUD + Compile + Publish + Lifecycle
// ============================================================

func (m *Manager) ListSubscriptionProfiles(ctx context.Context) ([]SubscriptionProfile, error) {
	recs, err := m.store.ListSubscriptionProfiles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SubscriptionProfile, 0, len(recs))
	for _, r := range recs {
		out = append(out, subProfileRecordToDTO(r))
	}
	return out, nil
}

func (m *Manager) SaveSubscriptionProfile(ctx context.Context, in SubscriptionProfile) (SubscriptionProfile, error) {
	if strings.TrimSpace(in.Name) == "" {
		return SubscriptionProfile{}, fmt.Errorf("%w: subscription profile name is required", ErrInvalidInput)
	}
	tf, err := ValidateTargetFormat(firstNonEmpty(in.TargetFormat, "singbox_mobile"))
	if err != nil {
		return SubscriptionProfile{}, err
	}
	slug, err := ValidateFileSlug(firstNonEmpty(in.FileSlug, "mobile"))
	if err != nil {
		return SubscriptionProfile{}, err
	}
	pubMode := strings.ToLower(strings.TrimSpace(in.PublishMode))
	if pubMode == "" {
		pubMode = "sftp_static"
	}
	if pubMode != "sftp_static" && pubMode != "local_export" && pubMode != "cloudflare_worker" {
		return SubscriptionProfile{}, fmt.Errorf("%w: invalid publishMode %q", ErrInvalidInput, pubMode)
	}
	remoteDir := strings.TrimSpace(in.RemoteDir)
	if remoteDir == "" {
		remoteDir = "/srv/routehelm-sub"
	}
	if pubMode == "sftp_static" {
		if remoteDir, err = ValidateRemoteDir(remoteDir); err != nil {
			return SubscriptionProfile{}, err
		}
	}
	if strings.TrimSpace(in.PublicBaseURL) != "" {
		if _, uerr := ValidatePublicBaseURL(in.PublicBaseURL); uerr != nil {
			return SubscriptionProfile{}, uerr
		}
	}
	cfConnectorID := strings.TrimSpace(in.CloudflareConnectorID)
	if cfConnectorID == "" {
		cfConnectorID = DefaultCloudflareConnectorID
	}
	cfWorkerName, err := ValidateCloudflareWorkerName(in.CloudflareWorkerName)
	if err != nil {
		return SubscriptionProfile{}, err
	}
	cfCustomDomain, err := ValidateCloudflareCustomDomain(in.CloudflareCustomDomain)
	if err != nil {
		return SubscriptionProfile{}, err
	}
	quotaHeaderMode := strings.TrimSpace(in.RemoteQuotaHeaderMode)
	if quotaHeaderMode == "" {
		quotaHeaderMode = "auto"
	}

	var existing store.SubscriptionProfileRecord
	if strings.TrimSpace(in.ID) != "" {
		if prev, gerr := m.store.GetSubscriptionProfile(ctx, in.ID); gerr == nil {
			existing = prev
		}
	}
	// Cross-scope Vault isolation: preserve server-managed TokenSecretRef; if an explicit ref is
	// supplied and differs from existing, enforce vault://sub/ + KindPublishToken!
	tokenRef := existing.TokenSecretRef
	if candRef := strings.TrimSpace(in.TokenSecretRef); candRef != "" && candRef != existing.TokenSecretRef {
		if !vault.IsValidVaultRef(candRef) || !strings.HasPrefix(candRef, "vault://sub/") {
			return SubscriptionProfile{}, fmt.Errorf("%w: tokenSecretRef must be a valid vault://sub/ reference", ErrInvalidInput)
		}
		if m.vault != nil {
			if _, meta, rerr := m.vault.Resolve(ctx, candRef); rerr != nil {
				return SubscriptionProfile{}, fmt.Errorf("%w: tokenSecretRef cannot be resolved: %v", ErrInvalidInput, rerr)
			} else if meta.Kind != vault.KindPublishToken {
				return SubscriptionProfile{}, fmt.Errorf("%w: tokenSecretRef must reference a publish_token credential", ErrInvalidInput)
			}
		}
		tokenRef = candRef
	}
	publicBaseURL := strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/")
	if pubMode == "cloudflare_worker" {
		if cfCustomDomain != "" {
			publicBaseURL = cfCustomDomain
		} else if existing.CloudflareCustomDomain != "" && strings.EqualFold(publicBaseURL, strings.TrimRight(existing.CloudflareCustomDomain, "/")) {
			publicBaseURL = ""
		}
	}
	filterBytes, _ := json.Marshal(in.NodeFilter)
	saved, err := m.store.UpsertSubscriptionProfile(ctx, m.vault, store.SubscriptionProfileRecord{
		ID:                     strings.TrimSpace(in.ID),
		Name:                   strings.TrimSpace(in.Name),
		TargetFormat:           tf,
		RoutingProfileID:       firstNonEmpty(in.RoutingProfileID, OfficialRoutingProfileID),
		NodeFilterJSON:         string(filterBytes),
		StrictGuard:            in.StrictGuard,
		RegionAutoGroups:       in.RegionAutoGroups,
		RemoteQuotaHeaderMode:  quotaHeaderMode,
		InjectRemoteQuotaNodes: in.InjectRemoteQuotaNodes,
		PublishMode:            pubMode,
		PublishHostID:          strings.TrimSpace(in.PublishHostID),
		PublicBaseURL:          publicBaseURL,
		RemoteDir:              remoteDir,
		FileSlug:               slug,
		CloudflareConnectorID:  cfConnectorID,
		CloudflareWorkerName:   cfWorkerName,
		CloudflareCustomDomain: cfCustomDomain,
		PublishVersion:         existing.PublishVersion,
		TokenSecretRef:         tokenRef,
		LastPublishedAt:        firstNonEmpty(in.LastPublishedAt, existing.LastPublishedAt),
		LastSHA256:             firstNonEmpty(in.LastSHA256, existing.LastSHA256),
		LastError:              existing.LastError,
		CreatedAt:              firstNonEmpty(in.CreatedAt, existing.CreatedAt),
	})
	if err != nil {
		return SubscriptionProfile{}, err
	}
	dto := subProfileRecordToDTO(saved)
	m.emit("subscription:updated", map[string]any{"kind": "profile", "action": "saved", "id": dto.ID})
	return dto, nil
}

func (m *Manager) DeleteSubscriptionProfile(ctx context.Context, id string) error {
	rec, err := m.store.GetSubscriptionProfile(ctx, id)
	if err != nil {
		return err
	}
	if err := m.store.DeleteSubscriptionProfile(ctx, rec.ID); err != nil {
		return err
	}
	if m.vault != nil && rec.TokenSecretRef != "" {
		_ = m.vault.Delete(ctx, rec.TokenSecretRef)
	}
	m.emit("subscription:updated", map[string]any{"kind": "profile", "action": "deleted", "id": rec.ID})
	return nil
}

func (m *Manager) compileProfile(ctx context.Context, profile SubscriptionProfile) (CompileArtifact, error) {
	return m.compileProfileForFormat(ctx, profile, "")
}

func (m *Manager) compileProfileForFormat(ctx context.Context, profile SubscriptionProfile, overrideFormat string) (CompileArtifact, error) {
	effectiveProfile := profile
	if strings.TrimSpace(overrideFormat) != "" {
		effectiveProfile.TargetFormat = strings.TrimSpace(overrideFormat)
	}
	sources, _ := m.ListSources(ctx)
	compiler, err := compilerForFormatWithSources(effectiveProfile.TargetFormat, m.homeDir, sources)
	if err != nil {
		return CompileArtifact{}, err
	}
	rpRec, err := m.store.GetRoutingProfile(ctx, firstNonEmpty(effectiveProfile.RoutingProfileID, OfficialRoutingProfileID))
	if err != nil {
		return CompileArtifact{}, err
	}
	routing := routingProfileRecordToDTO(rpRec)
	allNodes, err := m.listAllNodes(ctx)
	if err != nil {
		return CompileArtifact{}, err
	}
	resolver := func(rctx context.Context, ref string) (map[string]string, []string, error) {
		if m.vault == nil {
			return nil, nil, errors.New("vault unavailable")
		}
		if !vault.IsValidVaultRef(ref) || !strings.HasPrefix(ref, "vault://node/") {
			return nil, nil, fmt.Errorf("%w: cross-scope secretRef %q rejected", ErrInvalidInput, ref)
		}
		payload, meta, rerr := m.vault.Resolve(rctx, ref)
		if rerr != nil {
			return nil, nil, rerr
		}
		if meta.Kind != "" && meta.Kind != vault.KindNodeSecret {
			return nil, nil, fmt.Errorf("%w: secretRef %q has unexpected kind %q", ErrInvalidInput, ref, meta.Kind)
		}
		secMap := map[string]string{}
		var rawVals []string
		if json.Unmarshal([]byte(payload.Secret), &secMap) == nil && len(secMap) > 0 {
			for _, v := range secMap {
				if strings.TrimSpace(v) != "" {
					rawVals = append(rawVals, v)
				}
			}
		} else if payload.Secret != "" {
			secMap["password"] = payload.Secret
			secMap["uuid"] = payload.Secret
			rawVals = append(rawVals, payload.Secret)
		}
		return secMap, rawVals, nil
	}
	scrub := func(s string, extras ...string) string {
		return m.scrubWithExtras(s, extras)
	}
	return compiler.Compile(ctx, effectiveProfile, routing, allNodes, resolver, scrub)
}

func (m *Manager) PreviewCompile(ctx context.Context, profileID string) (CompilePreviewResult, error) {
	rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
	if err != nil {
		return CompilePreviewResult{}, err
	}
	art, cerr := m.compileProfile(ctx, subProfileRecordToDTO(rec))
	// Always wipe transient secrets in memory
	for i := range art.ExtraSecrets {
		art.ExtraSecrets[i] = ""
	}
	// Return structured CompilePreviewResult even when strict_guard or validator failed so UI renders gates cleanly!
	if cerr != nil && len(art.Preview.Gates) > 0 {
		return art.Preview, nil
	}
	return art.Preview, cerr
}

func (m *Manager) PublishSubscription(ctx context.Context, profileID string) (PublishResult, error) {
	return m.publishWithAction(ctx, profileID, "publish", "")
}

func (m *Manager) publishWithAction(ctx context.Context, profileID, action, oldTokenToRemove string) (PublishResult, error) {
	rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
	if err != nil {
		return PublishResult{}, err
	}
	profile := subProfileRecordToDTO(rec)

	if profile.PublishMode == "cloudflare_worker" {
		return m.publishCloudflareWorker(ctx, rec, profile, action)
	}

	art, cerr := m.compileProfile(ctx, profile)
	defer func() {
		for i := range art.ExtraSecrets {
			art.ExtraSecrets[i] = ""
		}
		for i := range art.Content {
			art.Content[i] = 0
		}
	}()
	if cerr != nil || !art.Preview.OK {
		errMsg := "compile pre-publish gates failed"
		if cerr != nil {
			errMsg = cerr.Error()
		} else {
			cerr = fmt.Errorf("%w: %s", ErrInvalidInput, errMsg)
		}
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: art.Preview.NodeCount,
			ErrorText: errMsg,
		})
		rec.LastError = errMsg
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &art.Preview,
		}, cerr
	}

	if profile.PublishMode == "local_export" {
		return m.ExportLocalSubscription(ctx, profileID, "")
	}

	if strings.TrimSpace(profile.PublishHostID) == "" {
		return PublishResult{}, ErrHostNotBound
	}
	baseURL, err := ValidatePublicBaseURL(profile.PublicBaseURL)
	if err != nil {
		return PublishResult{}, err
	}
	cleanDir, err := ValidateRemoteDir(firstNonEmpty(profile.RemoteDir, "/srv/routehelm-sub"))
	if err != nil {
		return PublishResult{}, err
	}
	fileName := buildPublishedFileName(profile.FileSlug, profile.TargetFormat)

	// Ensure publish token exists in Vault
	var token string
	if rec.TokenSecretRef == "" {
		newTok, gerr := generatePublishToken()
		if gerr != nil {
			return PublishResult{}, gerr
		}
		meta, serr := m.vault.Store(ctx, vault.ScopeSub, "Publish Token: "+profile.Name, vault.KindPublishToken, vault.SecretPayload{
			Secret: newTok,
		})
		if serr != nil {
			return PublishResult{}, serr
		}
		rec.TokenSecretRef = meta.Ref
		token = newTok
	} else {
		if !vault.IsValidVaultRef(rec.TokenSecretRef) || !strings.HasPrefix(rec.TokenSecretRef, "vault://sub/") {
			return PublishResult{}, fmt.Errorf("%w: invalid publish tokenSecretRef scope", ErrInvalidInput)
		}
		p, meta, rerr := m.vault.Resolve(ctx, rec.TokenSecretRef)
		if rerr != nil {
			return PublishResult{}, fmt.Errorf("resolve publish token: %w", rerr)
		}
		if meta.Kind != "" && meta.Kind != vault.KindPublishToken {
			return PublishResult{}, fmt.Errorf("%w: tokenSecretRef is not a publish_token", ErrInvalidInput)
		}
		token = strings.TrimSpace(p.Secret)
		if !rePublishToken.MatchString(token) {
			return PublishResult{}, fmt.Errorf("%w: invalid publish token format", ErrInvalidInput)
		}
	}
	defer func() { token = "" }()

	remotePath, pushErr := m.pushRemoteAtomic(ctx, profile.PublishHostID, cleanDir, token, fileName, art.Content)
	if pushErr != nil {
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID: rec.ID,
			Action:    action,
			Status:    "failed",
			NodeCount: art.Preview.NodeCount,
			SHA256:    art.SHA256,
			ErrorText: m.scrubWithExtras(pushErr.Error(), []string{token}),
		})
		rec.LastError = m.scrubWithExtras(pushErr.Error(), []string{token})
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile: subProfileRecordToDTO(rec),
			Log:     publishLogRecordToDTO(logRec),
			Preview: &art.Preview,
		}, pushErr
	}

	subscribeURL := baseURL + "/s/" + token + "/" + fileName
	verifyStatus, verifyMsg, verifyErr := m.verifyOriginURL(ctx, subscribeURL, art.SHA256, token)
	if verifyErr != nil {
		logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
			ProfileID:     rec.ID,
			Action:        action,
			Status:        "failed",
			NodeCount:     art.Preview.NodeCount,
			SHA256:        art.SHA256,
			VerifyStatus:  verifyStatus,
			VerifyMessage: verifyMsg,
			ErrorText:     m.scrubWithExtras(verifyErr.Error(), []string{token, subscribeURL}),
		})
		rec.LastError = verifyMsg
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		return PublishResult{
			Profile:       subProfileRecordToDTO(rec),
			Log:           publishLogRecordToDTO(logRec),
			Preview:       &art.Preview,
			MaskedURL:     buildMaskedPublishURL(baseURL, fileName),
			RemotePath:    path.Join(cleanDir, "s", "****", fileName),
			VerifyStatus:  verifyStatus,
			VerifyMessage: verifyMsg,
		}, verifyErr
	}

	// If rotating token, remove OLD remote token directory ONLY AFTER new path is verified!
	if oldTokenToRemove != "" && oldTokenToRemove != token {
		_ = m.removeRemoteTokenDir(ctx, profile.PublishHostID, cleanDir, oldTokenToRemove)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec.PublishVersion++
	rec.LastPublishedAt = now
	rec.LastSHA256 = art.SHA256
	rec.LastError = ""
	updatedRec, err := m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
	if err != nil {
		return PublishResult{}, err
	}
	logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
		ProfileID:     rec.ID,
		Action:        action,
		Status:        "succeeded",
		NodeCount:     art.Preview.NodeCount,
		SHA256:        art.SHA256,
		VerifyStatus:  verifyStatus,
		VerifyMessage: verifyMsg,
	})
	logDTO := publishLogRecordToDTO(logRec)
	m.emit("subscription:updated", map[string]any{"kind": "profile", "action": action, "id": rec.ID})
	m.emit("subscription:published", map[string]any{"profileId": rec.ID, "log": logDTO})
	return PublishResult{
		Profile:       subProfileRecordToDTO(updatedRec),
		Log:           logDTO,
		Preview:       &art.Preview,
		MaskedURL:     buildMaskedPublishURL(baseURL, fileName),
		RemotePath:    m.scrubWithExtras(remotePath, []string{token}),
		VerifyStatus:  verifyStatus,
		VerifyMessage: verifyMsg,
	}, nil
}

// RotatePublishToken generates a new 32-byte crypto/rand Vault token, publishes & verifies the new URL,
// then removes the old remote token path so the old URL immediately returns 404 and deletes the old Vault token!
func (m *Manager) RotatePublishToken(ctx context.Context, profileID string) (PublishResult, error) {
	rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
	if err != nil {
		return PublishResult{}, err
	}
	if rec.PublishMode != "sftp_static" && rec.PublishMode != "cloudflare_worker" {
		return PublishResult{}, fmt.Errorf("%w: rotate publish token requires sftp_static or cloudflare_worker publish mode", ErrInvalidInput)
	}
	if m.vault == nil {
		return PublishResult{}, errors.New("vault unavailable")
	}
	oldRef := rec.TokenSecretRef
	var oldToken string
	if oldRef != "" {
		if p, _, rerr := m.vault.Resolve(ctx, oldRef); rerr == nil {
			oldToken = strings.TrimSpace(p.Secret)
		}
	}
	defer func() { oldToken = "" }()

	newToken, err := generatePublishToken()
	if err != nil {
		return PublishResult{}, err
	}
	defer func() { newToken = "" }()
	newMeta, err := m.vault.Store(ctx, vault.ScopeSub, "Publish Token: "+rec.Name, vault.KindPublishToken, vault.SecretPayload{
		Secret: newToken,
	})
	if err != nil {
		return PublishResult{}, err
	}
	rec.TokenSecretRef = newMeta.Ref
	if _, err := m.store.UpsertSubscriptionProfile(ctx, m.vault, rec); err != nil {
		_ = m.vault.Delete(ctx, newMeta.Ref)
		return PublishResult{}, err
	}

	res, pubErr := m.publishWithAction(ctx, profileID, "rotate", oldToken)
	if pubErr != nil {
		// Rollback to old token ref and best-effort remove any unverified remote dir for newToken
		if rec.PublishMode == "sftp_static" && rec.PublishHostID != "" {
			_ = m.removeRemoteTokenDir(ctx, rec.PublishHostID, firstNonEmpty(rec.RemoteDir, "/srv/routehelm-sub"), newToken)
		}
		rec.TokenSecretRef = oldRef
		_, _ = m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
		_ = m.vault.Delete(ctx, newMeta.Ref)
		return res, pubErr
	}
	if oldRef != "" && oldRef != newMeta.Ref {
		_ = m.vault.Delete(ctx, oldRef)
	}
	return res, nil
}

// RevokeSubscription deletes the remote published subscription directory on the bound host
// so all client fetches immediately 404.
func (m *Manager) RevokeSubscription(ctx context.Context, profileID string) (PublishResult, error) {
	rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
	if err != nil {
		return PublishResult{}, err
	}
	if rec.PublishMode == "cloudflare_worker" {
		if rerr := m.deleteCloudflareSubWorker(ctx, rec.CloudflareConnectorID, rec.CloudflareWorkerName); rerr != nil {
			return PublishResult{}, rerr
		}
	} else if rec.PublishMode == "sftp_static" && rec.PublishHostID != "" && rec.TokenSecretRef != "" && m.vault != nil {
		if strings.HasPrefix(rec.TokenSecretRef, "vault://sub/") {
			if p, meta, rerr := m.vault.Resolve(ctx, rec.TokenSecretRef); rerr == nil &&
				(meta.Kind == "" || meta.Kind == vault.KindPublishToken) &&
				rePublishToken.MatchString(strings.TrimSpace(p.Secret)) {
				tok := strings.TrimSpace(p.Secret)
				if rerr2 := m.removeRemoteTokenDir(ctx, rec.PublishHostID, firstNonEmpty(rec.RemoteDir, "/srv/routehelm-sub"), tok); rerr2 != nil {
					return PublishResult{}, rerr2
				}
			}
		}
	}
	rec.LastPublishedAt = ""
	rec.LastSHA256 = ""
	rec.LastError = ""
	updated, err := m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
	if err != nil {
		return PublishResult{}, err
	}
	logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
		ProfileID:     rec.ID,
		Action:        "revoke",
		Status:        "succeeded",
		VerifyStatus:  "revoked",
		VerifyMessage: "Remote published path removed",
	})
	logDTO := publishLogRecordToDTO(logRec)
	m.emit("subscription:updated", map[string]any{"kind": "profile", "action": "revoked", "id": rec.ID})
	m.emit("subscription:published", map[string]any{"profileId": rec.ID, "log": logDTO})
	return PublishResult{
		Profile:       subProfileRecordToDTO(updated),
		Log:           logDTO,
		VerifyStatus:  "revoked",
		VerifyMessage: "Remote published path removed",
	}, nil
}

func validateLocalExportPath(rawPath, homeDir string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if strings.ContainsRune(p, 0) || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return "", fmt.Errorf("%w: export path must be a local file path", ErrInvalidInput)
	}
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".json" && ext != ".txt" && ext != ".yaml" && ext != ".yml" {
		return "", fmt.Errorf("%w: export path must end with .json, .yaml, .yml, or .txt", ErrInvalidInput)
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("%w: invalid export path: %v", ErrInvalidInput, err)
	}
	baseName := strings.ToLower(filepath.Base(absPath))
	if baseName == "vault.key" || baseName == "routehelm.db" || baseName == "settings.json" {
		return "", fmt.Errorf("%w: cannot overwrite RouteHelm internal state file %q", ErrInvalidInput, baseName)
	}
	if home := strings.TrimSpace(homeDir); home != "" {
		if absHome, herr := filepath.Abs(home); herr == nil {
			rel, rerr := filepath.Rel(absHome, absPath)
			if rerr == nil && rel != "" && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
				lowRel := strings.ToLower(filepath.ToSlash(rel))
				if strings.HasPrefix(lowRel, "backups/") {
					return "", fmt.Errorf("%w: cannot write export into backups directory", ErrInvalidInput)
				}
			}
		}
	}
	return absPath, nil
}

// ExportLocalSubscription compiles & writes the subscription file atomically with 0600 permissions locally.
func (m *Manager) ExportLocalSubscription(ctx context.Context, profileID, destPath string) (PublishResult, error) {
	rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
	if err != nil {
		return PublishResult{}, err
	}
	profile := subProfileRecordToDTO(rec)
	art, cerr := m.compileProfile(ctx, profile)
	defer func() {
		for i := range art.ExtraSecrets {
			art.ExtraSecrets[i] = ""
		}
		for i := range art.Content {
			art.Content[i] = 0
		}
	}()
	if cerr != nil || !art.Preview.OK {
		if cerr == nil {
			cerr = fmt.Errorf("%w: compile pre-publish gates failed", ErrInvalidInput)
		}
		return PublishResult{Profile: profile, Preview: &art.Preview}, cerr
	}
	fileName := buildPublishedFileName(profile.FileSlug, profile.TargetFormat)
	target := strings.TrimSpace(destPath)
	if target == "" {
		base := m.homeDir
		if base == "" {
			base = "."
		}
		target = filepath.Join(base, "exports", fileName)
	} else {
		var verr error
		target, verr = validateLocalExportPath(target, m.homeDir)
		if verr != nil {
			return PublishResult{}, verr
		}
	}
	if err := writeFileAtomic0600(target, art.Content); err != nil {
		return PublishResult{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rec.PublishVersion++
	rec.LastPublishedAt = now
	rec.LastSHA256 = art.SHA256
	rec.LastError = ""
	updated, _ := m.store.UpsertSubscriptionProfile(ctx, m.vault, rec)
	logRec, _ := m.store.InsertPublishLog(ctx, m.vault, store.PublishLogRecord{
		ProfileID:     rec.ID,
		Action:        "local_export",
		Status:        "succeeded",
		NodeCount:     art.Preview.NodeCount,
		SHA256:        art.SHA256,
		VerifyStatus:  "exported",
		VerifyMessage: "Saved locally (0600)",
	})
	logDTO := publishLogRecordToDTO(logRec)
	m.emit("subscription:updated", map[string]any{"kind": "profile", "action": "local_export", "id": rec.ID})
	m.emit("subscription:published", map[string]any{"profileId": rec.ID, "log": logDTO})
	return PublishResult{
		Profile:       subProfileRecordToDTO(updated),
		Log:           logDTO,
		Preview:       &art.Preview,
		LocalPath:     target,
		VerifyStatus:  "exported",
		VerifyMessage: "Saved locally (0600)",
	}, nil
}

// RevealPublishURL resolves the profile's publish token strictly on explicit user request
// (for Copy / Offline QR) and NEVER logs the returned URL.
func (m *Manager) RevealPublishURL(ctx context.Context, profileID string) (RevealedPublishURL, error) {
	rec, err := m.store.GetSubscriptionProfile(ctx, profileID)
	if err != nil {
		return RevealedPublishURL{}, err
	}
	if strings.TrimSpace(rec.PublicBaseURL) == "" || strings.TrimSpace(rec.TokenSecretRef) == "" {
		return RevealedPublishURL{}, fmt.Errorf("%w: subscription has not been published to a public URL yet", ErrInvalidInput)
	}
	if !vault.IsValidVaultRef(rec.TokenSecretRef) || !strings.HasPrefix(rec.TokenSecretRef, "vault://sub/") {
		return RevealedPublishURL{}, fmt.Errorf("%w: invalid publish tokenSecretRef scope", ErrInvalidInput)
	}
	if m.vault == nil {
		return RevealedPublishURL{}, errors.New("vault unavailable")
	}
	p, meta, err := m.vault.Resolve(ctx, rec.TokenSecretRef)
	if err != nil {
		return RevealedPublishURL{}, err
	}
	if meta.Kind != "" && meta.Kind != vault.KindPublishToken {
		return RevealedPublishURL{}, fmt.Errorf("%w: tokenSecretRef is not a publish_token", ErrInvalidInput)
	}
	token := strings.TrimSpace(p.Secret)
	if !rePublishToken.MatchString(token) {
		return RevealedPublishURL{}, fmt.Errorf("%w: invalid publish token format", ErrInvalidInput)
	}
	if rec.PublishMode == "cloudflare_worker" {
		subURL := strings.TrimRight(rec.PublicBaseURL, "/") + "/s/" + token
		sbImport := fmt.Sprintf("sing-box://import-remote-profile?url=%s#%s", url.QueryEscape(subURL+"?format=singbox"), url.PathEscape(rec.Name))
		clashImport := fmt.Sprintf("clash://install-config?url=%s&name=%s", url.QueryEscape(subURL+"?format=clash"), url.QueryEscape(rec.Name))
		srImport := fmt.Sprintf("shadowrocket://add/sub://%s?remark=%s", base64.StdEncoding.EncodeToString([]byte(subURL+"?format=uri")), url.QueryEscape(rec.Name))
		return RevealedPublishURL{
			SubscribeURL:          subURL,
			SingboxImportURL:      sbImport,
			ClashImportURL:        clashImport,
			ShadowrocketImportURL: srImport,
			DeployMode:            rec.PublishMode,
			TargetFormat:          rec.TargetFormat,
			ProfileName:           rec.Name,
			FileName:              rec.FileSlug,
			SHA256:                rec.LastSHA256,
		}, nil
	}
	fileName := buildPublishedFileName(rec.FileSlug, rec.TargetFormat)
	subURL := strings.TrimRight(rec.PublicBaseURL, "/") + "/s/" + token + "/" + fileName
	sbImport := ""
	clashImport := ""
	srImport := ""
	switch strings.ToLower(strings.TrimSpace(rec.TargetFormat)) {
	case "clash_mihomo":
		clashImport = fmt.Sprintf("clash://install-config?url=%s&name=%s", url.QueryEscape(subURL), url.QueryEscape(rec.Name))
	case "uri_list":
		srImport = fmt.Sprintf("shadowrocket://add/sub://%s?remark=%s", base64.StdEncoding.EncodeToString([]byte(subURL)), url.QueryEscape(rec.Name))
	default:
		sbImport = fmt.Sprintf("sing-box://import-remote-profile?url=%s#%s", url.QueryEscape(subURL), url.PathEscape(rec.Name))
	}
	return RevealedPublishURL{
		SubscribeURL:          subURL,
		SingboxImportURL:      sbImport,
		ClashImportURL:        clashImport,
		ShadowrocketImportURL: srImport,
		DeployMode:            rec.PublishMode,
		TargetFormat:          rec.TargetFormat,
		ProfileName:           rec.Name,
		FileName:              fileName,
		SHA256:                rec.LastSHA256,
	}, nil
}

func (m *Manager) ListPublishLogs(ctx context.Context, profileID string, limit int) ([]PublishLog, error) {
	recs, err := m.store.ListPublishLogs(ctx, profileID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]PublishLog, 0, len(recs))
	for _, r := range recs {
		out = append(out, publishLogRecordToDTO(r))
	}
	return out, nil
}

// SyncAndPublishForWorkflow executes the 6th official preset custom node (official.sub.sync_and_publish).
func (m *Manager) SyncAndPublishForWorkflow(ctx context.Context, profileID string, syncExternalSources bool) (map[string]any, error) {
	if syncExternalSources {
		sources, err := m.ListSources(ctx)
		if err == nil {
			for _, src := range sources {
				_, _ = m.SyncSource(ctx, src.ID)
			}
		}
	}
	cleanProfileID := strings.TrimSpace(profileID)
	if cleanProfileID == "" {
		profiles, err := m.ListSubscriptionProfiles(ctx)
		if err != nil || len(profiles) == 0 {
			return nil, fmt.Errorf("%w: no subscription profile available to publish", ErrInvalidInput)
		}
		cleanProfileID = profiles[0].ID
	}
	pubRes, err := m.PublishSubscription(ctx, cleanProfileID)
	if err != nil {
		return nil, err
	}
	nodeCount := 0
	if pubRes.Preview != nil {
		nodeCount = pubRes.Preview.NodeCount
	}
	return map[string]any{
		"published":    true,
		"nodeCount":    nodeCount,
		"sha256":       pubRes.Profile.LastSHA256,
		"verifyStatus": pubRes.VerifyStatus,
		"fileSlug":     pubRes.Profile.FileSlug,
	}, nil
}

// --- DTO Converters ---

func sourceRecordToDTO(r store.SubscriptionSourceRecord) SubscriptionSource {
	return SubscriptionSource{
		ID:                 r.ID,
		Name:               r.Name,
		URLSecretRef:       r.URLSecretRef,
		UserAgent:          r.UserAgent,
		SyncCron:           r.SyncCron,
		FilterIncludeRegex: r.FilterIncludeRegex,
		FilterExcludeRegex: r.FilterExcludeRegex,
		NamePrefix:         r.NamePrefix,
		DefaultTier:        r.DefaultTier,
		UploadBytes:        r.UploadBytes,
		DownloadBytes:      r.DownloadBytes,
		TotalBytes:         r.TotalBytes,
		ExpireAt:           r.ExpireAt,
		LastSyncedAt:       r.LastSyncedAt,
		LastError:          r.LastError,
		TotalNodeCount:     r.TotalNodeCount,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	}
}

func proxyNodeRecordToDTO(r store.ProxyNodeRecord) ProxyNode {
	var tags []string
	if strings.TrimSpace(r.TagsJSON) != "" {
		_ = json.Unmarshal([]byte(r.TagsJSON), &tags)
	}
	if tags == nil {
		tags = []string{}
	}
	return ProxyNode{
		ID:                r.ID,
		Name:              r.Name,
		SourceType:        r.SourceType,
		HostID:            r.HostID,
		SubscriptionID:    r.SubscriptionID,
		StableFingerprint: r.StableFingerprint,
		Protocol:          r.Protocol,
		Server:            r.Server,
		Port:              r.Port,
		ConfigJSON:        r.ConfigJSON,
		SecretRef:         r.SecretRef,
		DetourNodeID:      r.DetourNodeID,
		Tier:              r.Tier,
		TierLocked:        r.TierLocked,
		IsPrimary:         r.IsPrimary,
		Region:            r.Region,
		Multiplier:        r.Multiplier,
		Tags:              tags,
		IPQualitySummary:  r.IPQualitySummary,
		RTTMs:             r.RTTMs,
		ThroughputMbps:    r.ThroughputMbps,
		Status:            r.Status,
		LastTestedAt:      r.LastTestedAt,
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}
}

type persistedL0Envelope struct {
	RoutingBaseline
	V4Initialized   bool              `json:"v4Initialized,omitempty"`
	PolicyGroups    []PolicyGroupSpec `json:"policyGroups,omitempty"`
	ScenarioPresets []ScenarioPreset  `json:"scenarioPresets,omitempty"`
}

func routingProfileRecordToDTO(r store.RoutingProfileRecord) RoutingProfile {
	var env persistedL0Envelope
	if strings.TrimSpace(r.L0BaselineJSON) != "" {
		_ = json.Unmarshal([]byte(r.L0BaselineJSON), &env)
	}
	if env.MobileMTU <= 0 {
		env.MobileMTU = DefaultMobileMTU
	}
	if r.ID == OfficialRoutingProfileID && !env.V4Initialized {
		env.EnableFakeIP = true
		env.ECSEvaluate = true
		env.PredefinedNoErrorAAAA = true
		env.RejectQUIC = true
		env.RuleSetBootstrapDirect = true
		if len(env.PolicyGroups) == 0 {
			env.PolicyGroups = DefaultOfficialPolicyGroups()
		}
		if len(env.ScenarioPresets) == 0 {
			env.ScenarioPresets = DefaultOfficialScenarioPresets()
		}
	}
	if env.PolicyGroups == nil {
		env.PolicyGroups = []PolicyGroupSpec{}
	}
	if env.ScenarioPresets == nil {
		env.ScenarioPresets = []ScenarioPreset{}
	}
	var l1 []RoutingRule
	if strings.TrimSpace(r.L1CustomRulesJSON) != "" {
		_ = json.Unmarshal([]byte(r.L1CustomRulesJSON), &l1)
	}
	if l1 == nil {
		l1 = []RoutingRule{}
	}
	var l2 []RuleSetPreset
	if strings.TrimSpace(r.L2RuleSetsJSON) != "" {
		_ = json.Unmarshal([]byte(r.L2RuleSetsJSON), &l2)
	}
	if l2 == nil {
		l2 = []RuleSetPreset{}
	}
	nameEn := ""
	descEn := ""
	if r.ID == OfficialRoutingProfileID {
		nameEn = "Official Tiered Recommendation"
		descEn = "Cross-platform tiered routing: Claude -> Strict, Mainstream AI & Global -> Quality, Dev Registries -> Download, CN -> Direct, Fallback -> Proxy (Mobile TUN MTU 1400)."
	}
	return RoutingProfile{
		ID:                 r.ID,
		Name:               r.Name,
		NameEN:             nameEn,
		IsBuiltin:          r.IsBuiltin,
		Description:        r.Description,
		DescriptionEN:      descEn,
		PolicyGroups:       env.PolicyGroups,
		L0Baseline:         env.RoutingBaseline,
		ScenarioPresets:    env.ScenarioPresets,
		L1CustomRules:      l1,
		L2RuleSets:         l2,
		FinalSlot:          firstNonEmpty(r.FinalSlot, "proxy"),
		CustomTemplatePath: r.CustomTemplatePath,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	}
}

func subProfileRecordToDTO(r store.SubscriptionProfileRecord) SubscriptionProfile {
	var f SubscriptionNodeFilter
	if strings.TrimSpace(r.NodeFilterJSON) != "" {
		_ = json.Unmarshal([]byte(r.NodeFilterJSON), &f)
	}
	return SubscriptionProfile{
		ID:                     r.ID,
		Name:                   r.Name,
		TargetFormat:           r.TargetFormat,
		RoutingProfileID:       r.RoutingProfileID,
		NodeFilter:             f,
		StrictGuard:            r.StrictGuard,
		RegionAutoGroups:       r.RegionAutoGroups,
		RemoteQuotaHeaderMode:  firstNonEmpty(r.RemoteQuotaHeaderMode, "auto"),
		InjectRemoteQuotaNodes: r.InjectRemoteQuotaNodes,
		PublishMode:            r.PublishMode,
		PublishHostID:          r.PublishHostID,
		PublicBaseURL:          r.PublicBaseURL,
		RemoteDir:              r.RemoteDir,
		FileSlug:               r.FileSlug,
		CloudflareConnectorID:  firstNonEmpty(r.CloudflareConnectorID, DefaultCloudflareConnectorID),
		CloudflareWorkerName:   firstNonEmpty(r.CloudflareWorkerName, DefaultCloudflareWorkerName),
		CloudflareCustomDomain: r.CloudflareCustomDomain,
		PublishVersion:         r.PublishVersion,
		TokenSecretRef:         r.TokenSecretRef,
		LastPublishedAt:        r.LastPublishedAt,
		LastSHA256:             r.LastSHA256,
		LastError:              r.LastError,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

func publishLogRecordToDTO(r store.PublishLogRecord) PublishLog {
	return PublishLog{
		ID:            r.ID,
		ProfileID:     r.ProfileID,
		Action:        r.Action,
		Status:        r.Status,
		NodeCount:     r.NodeCount,
		SHA256:        r.SHA256,
		VerifyStatus:  r.VerifyStatus,
		VerifyMessage: r.VerifyMessage,
		ErrorText:     r.ErrorText,
		CreatedAt:     r.CreatedAt,
	}
}
