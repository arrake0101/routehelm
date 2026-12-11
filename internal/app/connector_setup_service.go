package app

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"

	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/agent"
	"routehelm/internal/config"
	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/probe"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

const (
	connectorHealthCooldown = 12 * time.Hour
	connectorExpireWarnDays = 7 * 24 * time.Hour
	defaultVerifyTimeout    = 12 * time.Second
)

var (
	reStripAuthPrefix = lazyre.Regexp{Pattern: `(?i)^(?:bearer|token)\s+`}
	reCFGlobalAPIKey  = lazyre.Regexp{Pattern: `^[a-fA-F0-9]{37}$`}
	reProxyURLPrefix  = lazyre.Regexp{Pattern: `(?i)^(?:https?|socks5?h?)://`}
)

// SetupInboxItem represents one external connector item inside SetupInboxStatus.
type SetupInboxItem struct {
	ID             string                               `json:"id"`
	Kind           string                               `json:"kind"` // "connector"
	Builtin        bool                                 `json:"builtin"`
	Name           string                               `json:"name"`
	NameEn         string                               `json:"nameEn,omitempty"`
	Category       string                               `json:"category,omitempty"`
	BaseURL        string                               `json:"baseUrl"`
	Status         string                               `json:"status"` // "ready"|"partial"|"expired"|"unreachable"|"unconfigured"
	AccountLabel   string                               `json:"accountLabel,omitempty"`
	Scopes         []string                             `json:"scopes"`
	MissingScopes  []string                             `json:"missingScopes"`
	ExpiresOn      string                               `json:"expiresOn,omitempty"`
	ExpiringSoon   bool                                 `json:"expiringSoon"`
	LastVerifiedAt string                               `json:"lastVerifiedAt,omitempty"`
	LastError      string                               `json:"lastError,omitempty"`
	KeyVersion     int                                  `json:"keyVersion,omitempty"`
	Desc           string                               `json:"desc"`
	DescEn         string                               `json:"descEn,omitempty"`
	ConsoleURL     string                               `json:"consoleUrl,omitempty"`
	ConsoleLabel   string                               `json:"consoleLabel,omitempty"`
	ConsoleLabelEn string                               `json:"consoleLabelEn,omitempty"`
	FormatHint     string                               `json:"formatHint,omitempty"`
	FormatHintEn   string                               `json:"formatHintEn,omitempty"`
	GuideSteps     []string                             `json:"guideSteps"`
	GuideStepsEn   []string                             `json:"guideStepsEn"`
	QuickActions   []config.BuiltinConnectorQuickAction `json:"quickActions"`
}

// SetupProbePanelStatus describes Probe Hub deployment status and eligible/excluded hosts.
type SetupProbePanelStatus struct {
	Configured    bool                         `json:"configured"`
	ActiveBackend string                       `json:"activeBackend"` // "cloudflare"|"cfsm"|"host"|"none"
	TargetLabel   string                       `json:"targetLabel,omitempty"`
	Endpoint      string                       `json:"endpoint,omitempty"`
	EligibleHosts []probe.PanelHostEligibility `json:"eligibleHosts"`
	ExcludedHosts []probe.PanelHostEligibility `json:"excludedHosts"`
}

// SetupInboxStatus is the canonical response for SettingsService.GetSetupInboxStatus,
// RefreshConnectorHealth, ClearConnectorKey, and Agent `/init` / `system_init_check`.
type SetupInboxStatus struct {
	LLMReady     bool                  `json:"llmReady"`
	LLMProvider  string                `json:"llmProvider,omitempty"`
	PendingCount int                   `json:"pendingCount"`
	ExpiredCount int                   `json:"expiredCount"`
	Items        []SetupInboxItem      `json:"items"`
	ProbePanel   SetupProbePanelStatus `json:"probePanel"`
}

// VerifyConnectorKeyInput is the RPC input for SettingsService.VerifyAndSaveConnectorKey.
type VerifyConnectorKeyInput struct {
	ID                   string `json:"id"`
	Secret               string `json:"secret"`
	SessionID            string `json:"sessionId,omitempty"`
	UseLocalProxy        bool   `json:"useLocalProxy,omitempty"`
	AcceptPartialScopes  bool   `json:"acceptPartialScopes,omitempty"`
	ConfirmAccountSwitch bool   `json:"confirmAccountSwitch,omitempty"`
	SaveAsNew            bool   `json:"saveAsNew,omitempty"`
}

// OpenSetupSessionInput is the RPC input for AgentService.OpenOrResumeSetupSession.
type OpenSetupSessionInput struct {
	TargetKind string `json:"targetKind"` // "connector" | "probe_panel"
	TargetID   string `json:"targetId"`
	Mode       string `json:"mode,omitempty"`   // "setup" | "rotate" | "migrate"
	Locale     string `json:"locale,omitempty"` // "zh-CN" | "en-US"
}

// OpenSetupSessionResult is the RPC response for AgentService.OpenOrResumeSetupSession.
type OpenSetupSessionResult struct {
	SessionID string              `json:"sessionId"`
	Created   bool                `json:"created"`
	Resumed   bool                `json:"resumed"`
	SetupKey  string              `json:"setupKey"`
	Session   agent.SessionDetail `json:"session"`
}

// SetupWizardCardPayload is embedded as the `result` of `toolName="setup_wizard_card"`
// tool-result parts inside reusable `setup` sessions.
type SetupWizardCardPayload struct {
	TargetKind  string                 `json:"targetKind"` // "connector" | "probe_panel"
	TargetID    string                 `json:"targetId"`
	Mode        string                 `json:"mode"`   // "setup" | "rotate" | "migrate"
	Status      string                 `json:"status"` // "active" | "completed" | "cleared" | "superseded"
	Outcome     string                 `json:"outcome,omitempty"`
	Summary     string                 `json:"summary,omitempty"`
	SummaryEn   string                 `json:"summaryEn,omitempty"`
	CompletedAt string                 `json:"completedAt,omitempty"`
	Item        *SetupInboxItem        `json:"item,omitempty"`
	ProbePanel  *SetupProbePanelStatus `json:"probePanel,omitempty"`
}

// ConnectorScopeCheck reports an individual permission/endpoint check result (e.g. Cloudflare E3).
type ConnectorScopeCheck struct {
	Scope    string `json:"scope"`
	Label    string `json:"label"`
	LabelEn  string `json:"labelEn,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	OK       bool   `json:"ok"`
	Required bool   `json:"required"`
	Detail   string `json:"detail,omitempty"`
	DetailEn string `json:"detailEn,omitempty"`
}

// VerifyConnectorKeyResult is the RPC response for SettingsService.VerifyAndSaveConnectorKey.
type VerifyConnectorKeyResult struct {
	OK                    bool                  `json:"ok"`
	Outcome               string                `json:"outcome"` // "saved"|"saved_partial"|"saved_as_new"|"unchanged"|"format_error"|"auth_failed"|"partial_scopes"|"network_timeout"|"account_conflict"
	Message               string                `json:"message"`
	MessageEn             string                `json:"messageEn,omitempty"`
	StrippedPrefix        bool                  `json:"strippedPrefix,omitempty"`
	ConnectorID           string                `json:"connectorId,omitempty"`
	AccountLabel          string                `json:"accountLabel,omitempty"`
	PrevAccountLabel      string                `json:"prevAccountLabel,omitempty"`
	KeyVersion            int                   `json:"keyVersion,omitempty"`
	ExpiresOn             string                `json:"expiresOn,omitempty"`
	ScopeChecks           []ConnectorScopeCheck `json:"scopeChecks,omitempty"`
	CanRetryViaLocalProxy bool                  `json:"canRetryViaLocalProxy,omitempty"`
	LocalProxyListen      string                `json:"localProxyListen,omitempty"`
	Inbox                 *SetupInboxStatus     `json:"inbox,omitempty"`
}

type connectorVerifyProbe struct {
	authFailed      bool
	explicitExpired bool
	authReason      string
	networkErr      bool
	networkReason   string
	accountLabel    string
	expiresOn       string
	scopes          []string
	missingScopes   []string
	scopeChecks     []ConnectorScopeCheck
	partial         bool
}

// GetSetupInboxStatus returns the current prerequisite LLM gate, merged built-in + custom
// connectors, and Probe Panel deployment/eligibility state with zero external network I/O.
func (s *SettingsService) GetSetupInboxStatus() SetupInboxStatus {
	return s.buildSetupInboxStatus(context.Background())
}

func (s *SettingsService) buildSetupInboxStatus(ctx context.Context) SetupInboxStatus {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return SetupInboxStatus{
			Items: []SetupInboxItem{},
			ProbePanel: SetupProbePanelStatus{
				ActiveBackend: "none",
				EligibleHosts: []probe.PanelHostEligibility{},
				ExcludedHosts: []probe.PanelHostEligibility{},
			},
		}
	}

	cfg := s.deps.Config.Get()
	llmReady, llmProvider := s.evaluateLLMReadiness(ctx, cfg)
	if !llmReady {
		// Strict prerequisite separation: when LLM is not configured, return pendingCount=0 and
		// empty items so frontend shows only the prerequisite gate card.
		return SetupInboxStatus{
			LLMReady:     false,
			LLMProvider:  "",
			PendingCount: 0,
			ExpiredCount: 0,
			Items:        []SetupInboxItem{},
			ProbePanel: SetupProbePanelStatus{
				Configured:    false,
				ActiveBackend: "none",
				EligibleHosts: []probe.PanelHostEligibility{},
				ExcludedHosts: []probe.PanelHostEligibility{},
			},
		}
	}

	now := time.Now().UTC()
	existingByID := make(map[string]config.ConnectorConfig, len(cfg.Connectors))
	for _, c := range cfg.Connectors {
		existingByID[strings.ToLower(strings.TrimSpace(c.ID))] = c
	}

	specs := config.DefaultBuiltinConnectorSpecs()
	seenIDs := make(map[string]bool, len(specs)+len(cfg.Connectors))
	items := make([]SetupInboxItem, 0, len(specs)+len(cfg.Connectors))

	for _, spec := range specs {
		seenIDs[spec.ID] = true
		existing, hasExisting := existingByID[spec.ID]
		items = append(items, s.buildInboxItem(ctx, now, &spec, existing, hasExisting, true))
	}

	// Include any custom or multi-account connectors (e.g. cloudflare-2 from E5 saveAsNew).
	for _, c := range cfg.Connectors {
		cid := strings.ToLower(strings.TrimSpace(c.ID))
		if cid == "" || seenIDs[cid] {
			continue
		}
		seenIDs[cid] = true
		var familyPtr *config.BuiltinConnectorSpec
		if fam, ok := config.MatchBuiltinConnectorFamily(c.ID, c.BaseURL); ok {
			famCopy := fam
			familyPtr = &famCopy
		}
		items = append(items, s.buildInboxItem(ctx, now, familyPtr, c, true, false))
	}

	probePanel := s.buildSetupProbePanelStatus(ctx, cfg)

	pendingCount := 0
	expiredCount := 0
	for _, it := range items {
		switch it.Status {
		case "expired":
			expiredCount++
			pendingCount++
		case "unconfigured":
			if it.Builtin {
				pendingCount++
			}
		}
	}
	if !probePanel.Configured {
		pendingCount++
	}

	return SetupInboxStatus{
		LLMReady:     true,
		LLMProvider:  llmProvider,
		PendingCount: pendingCount,
		ExpiredCount: expiredCount,
		Items:        items,
		ProbePanel:   probePanel,
	}
}

func (s *SettingsService) buildInboxItem(
	ctx context.Context,
	now time.Time,
	spec *config.BuiltinConnectorSpec,
	existing config.ConnectorConfig,
	hasExisting bool,
	isBuiltin bool,
) SetupInboxItem {
	item := SetupInboxItem{
		Kind:          "connector",
		Builtin:       isBuiltin,
		Scopes:        []string{},
		MissingScopes: []string{},
		GuideSteps:    []string{},
		GuideStepsEn:  []string{},
		QuickActions:  []config.BuiltinConnectorQuickAction{},
	}

	if spec != nil {
		item.ID = spec.ID
		item.Name = spec.Name
		item.NameEn = spec.NameEn
		item.Category = spec.Category
		item.BaseURL = spec.BaseURL
		item.Desc = spec.Desc
		item.DescEn = spec.DescEn
		item.ConsoleURL = spec.ConsoleURL
		item.ConsoleLabel = spec.ConsoleLabel
		item.ConsoleLabelEn = spec.ConsoleLabelEn
		item.FormatHint = spec.FormatHint
		item.FormatHintEn = spec.FormatHintEn
		item.GuideSteps = append([]string{}, spec.GuideSteps...)
		item.GuideStepsEn = append([]string{}, spec.GuideStepsEn...)
		item.QuickActions = append([]config.BuiltinConnectorQuickAction{}, spec.QuickActions...)
	}

	if hasExisting {
		item.ID = existing.ID
		if strings.TrimSpace(existing.Name) != "" {
			item.Name = existing.Name
		}
		if strings.TrimSpace(existing.BaseURL) != "" {
			item.BaseURL = existing.BaseURL
		}
		if item.Desc == "" {
			item.Desc = strings.TrimSpace(existing.Notes)
		}
		item.AccountLabel = strings.TrimSpace(existing.AccountLabel)
		if len(existing.Scopes) > 0 {
			item.Scopes = append([]string{}, existing.Scopes...)
		}
		if len(existing.MissingScopes) > 0 {
			item.MissingScopes = append([]string{}, existing.MissingScopes...)
		}
		item.ExpiresOn = strings.TrimSpace(existing.ExpiresOn)
		item.LastVerifiedAt = strings.TrimSpace(existing.LastVerifiedAt)
		item.LastError = strings.TrimSpace(existing.LastError)
		item.KeyVersion = existing.KeyVersion
	}

	hasSecret := hasExisting && s.hasConfiguredConnectorAuth(ctx, existing)
	if !hasSecret {
		item.Status = "unconfigured"
		item.KeyVersion = 0
		item.ExpiringSoon = false
	} else {
		st := config.NormalizeConnectorHealthStatus(existing.HealthStatus)
		if st == "" || st == "unconfigured" {
			st = "ready"
		}
		item.Status = st
		if item.KeyVersion <= 0 {
			item.KeyVersion = 1
		}
		item.ExpiringSoon = isTimestampExpiringSoon(item.ExpiresOn, now, connectorExpireWarnDays)
	}

	if item.Status != "unconfigured" && len(item.Scopes) == 0 && spec != nil {
		switch spec.ID {
		case config.BuiltinConnectorNarwhal:
			item.Scopes = []string{"vps:list", "nat:ports", "billing:read"}
		case config.BuiltinConnectorWebshare:
			item.Scopes = []string{"proxy:config", "proxy:list"}
		case config.BuiltinConnectorCloudflare:
			if item.Status == "ready" {
				item.Scopes = []string{"tokens:verify", "zone:dns", "account:workers"}
			}
		}
	}

	return item
}

func (s *SettingsService) buildSetupProbePanelStatus(ctx context.Context, cfg config.Settings) SetupProbePanelStatus {
	out := SetupProbePanelStatus{
		Configured:    false,
		ActiveBackend: "none",
		EligibleHosts: []probe.PanelHostEligibility{},
		ExcludedHosts: []probe.PanelHostEligibility{},
	}

	hostMap := make(map[string]probe.PanelHostEligibility)
	if s.deps.Store != nil {
		if hosts, err := s.deps.Store.ListHosts(ctx); err == nil {
			for _, h := range hosts {
				elig := probe.EvaluatePanelHostEligibility(h)
				hostMap[h.ID] = elig
				if elig.Eligible {
					out.EligibleHosts = append(out.EligibleHosts, elig)
				} else {
					out.ExcludedHosts = append(out.ExcludedHosts, elig)
				}
			}
		}
	}

	if s.deps.ProbeHub != nil {
		hubSt := s.deps.ProbeHub.GetHubStatus()
		backend := strings.ToLower(strings.TrimSpace(hubSt.ActiveBackend))
		if backend == "" {
			backend = "none"
		}
		out.ActiveBackend = backend
		if backend != "none" && strings.ToLower(strings.TrimSpace(cfg.ProbeHub.Mode)) != "disabled" {
			out.Configured = true
			out.Endpoint = strings.TrimSpace(hubSt.ActiveEndpoint)
			if out.Endpoint == "" {
				out.Endpoint = strings.TrimSpace(hubSt.PanelURL)
			}
			switch backend {
			case "cloudflare", "cfsm":
				if out.Endpoint != "" {
					out.TargetLabel = "Cloudflare Workers · " + out.Endpoint
				} else {
					out.TargetLabel = "Cloudflare Workers"
				}
			case "host":
				fbID := strings.TrimSpace(cfg.ProbeHub.FallbackHostID)
				if elig, ok := hostMap[fbID]; ok {
					out.TargetLabel = elig.Name
					if out.Endpoint != "" {
						out.TargetLabel += " · " + out.Endpoint
					}
				} else if out.Endpoint != "" {
					out.TargetLabel = out.Endpoint
				} else {
					out.TargetLabel = "Host Probe Hub"
				}
			default:
				out.TargetLabel = backend
			}
		}
	}
	return out
}

func (s *SettingsService) evaluateLLMReadiness(ctx context.Context, cfg config.Settings) (bool, string) {
	providers := cfg.Agent.Providers
	if len(providers) == 0 {
		return false, ""
	}
	type cand struct {
		id  string
		cfg config.ProviderConfig
	}
	seen := make(map[string]bool, len(providers))
	ordered := make([]cand, 0, len(providers))
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		if p, ok := providers[id]; ok {
			seen[id] = true
			ordered = append(ordered, cand{id: id, cfg: p})
		}
	}
	add(cfg.Agent.Routing.Primary)
	add(cfg.Agent.Routing.Fallback)

	var rest []cand
	for id, p := range providers {
		if !seen[id] {
			rest = append(rest, cand{id: id, cfg: p})
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		if rest[i].cfg.Priority != rest[j].cfg.Priority {
			return rest[i].cfg.Priority < rest[j].cfg.Priority
		}
		return rest[i].id < rest[j].id
	})
	ordered = append(ordered, rest...)

	magpieLive := s.deps.Agent != nil && s.deps.Agent.HasDetectedMagpie()

	for _, c := range ordered {
		p := c.cfg
		if !p.Enabled {
			continue
		}
		ep := strings.TrimSpace(p.Endpoint)
		if ep == "" {
			continue
		}
		hasModel := false
		hasNonDefaultMagpieModel := false
		for _, m := range p.Models {
			mt := strings.TrimSpace(m)
			if mt != "" {
				hasModel = true
				if mt != "magpie-default" {
					hasNonDefaultMagpieModel = true
				}
			}
		}
		hasSecret := s.hasResolvedVaultSecret(ctx, p.SecretRef)

		if strings.EqualFold(p.Kind, "magpie") {
			if magpieLive || hasSecret || hasNonDefaultMagpieModel || !isDefaultMagpieURL(ep) {
				return true, c.id
			}
			continue
		}
		if isLocalLoopbackEndpoint(ep) {
			if hasModel || hasSecret {
				return true, c.id
			}
			continue
		}
		// Remote/cloud LLM provider requires at least one model and a valid non-empty Vault secretRef.
		if hasModel && hasSecret {
			return true, c.id
		}
	}
	return false, ""
}

func isDefaultMagpieURL(raw string) bool {
	trimmed := strings.TrimRight(strings.ToLower(strings.TrimSpace(raw)), "/")
	return trimmed == strings.TrimRight(strings.ToLower(config.DefaultMagpieEndpoint), "/") ||
		trimmed == "http://localhost:3425/v1"
}

func isLocalLoopbackEndpoint(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (s *SettingsService) hasResolvedVaultSecret(ctx context.Context, ref string) bool {
	clean := strings.TrimSpace(ref)
	if clean == "" || !vault.IsValidVaultRef(clean) {
		return false
	}
	if s == nil || s.deps == nil || s.deps.Vault == nil {
		return true
	}
	payload, _, err := s.deps.Vault.Resolve(ctx, clean)
	if err != nil {
		return false
	}
	return strings.TrimSpace(payload.Secret) != ""
}

func (s *SettingsService) hasConfiguredConnectorAuth(ctx context.Context, c config.ConnectorConfig) bool {
	if strings.EqualFold(strings.TrimSpace(c.AuthType), "none") {
		return c.Enabled
	}
	return s.hasResolvedVaultSecret(ctx, c.SecretRef)
}

func isTimestampExpiringSoon(raw string, now time.Time, window time.Duration) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	var exp time.Time
	var err error
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		exp, err = time.Parse(layout, s)
		if err == nil {
			break
		}
	}
	if err != nil {
		return false
	}
	return exp.Sub(now) <= window
}

func sha256HexPrefix16(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])[:16]
}

// RefreshConnectorHealth checks configured built-in connectors via lightweight read-only endpoints.
// Respects a 12h cooldown per connector when force=false.
// CRITICAL: marks status="expired" ONLY on explicit HTTP 401 or Cloudflare status=="expired"|"disabled";
// marks "unreachable" on timeout/DNS/5xx — NEVER falsely marks expired!
func (s *SettingsService) RefreshConnectorHealth(force bool) (SetupInboxStatus, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil || s.deps.Vault == nil {
		return SetupInboxStatus{}, errors.New("settings service unavailable")
	}
	ctx := context.Background()
	cfg := s.deps.Config.Get()
	now := time.Now().UTC()
	changed := false

	for _, c := range cfg.Connectors {
		spec, ok := config.MatchBuiltinConnectorFamily(c.ID, c.BaseURL)
		if !ok {
			continue
		}
		if !s.hasResolvedVaultSecret(ctx, c.SecretRef) {
			continue
		}
		if !force && shouldSkipHealthRefresh(c, now) {
			continue
		}
		payload, _, err := s.deps.Vault.Resolve(ctx, c.SecretRef)
		if err != nil || strings.TrimSpace(payload.Secret) == "" {
			continue
		}
		secret := payload.Secret
		baseURL := s.effectiveVerifyBaseURL(spec.ID, c.BaseURL)
		probeRes := s.runConnectorVerify(ctx, spec.ID, baseURL, secret, false)
		secret = ""
		payload.Secret = ""

		nowStr := now.Format(time.RFC3339)
		var upd config.ConnectorHealthUpdate
		switch {
		case probeRes.explicitExpired:
			upd.HealthStatus = "expired"
			upd.LastVerifiedAt = &nowStr
			errMsg := s.deps.Vault.ScrubText(probeRes.authReason)
			upd.LastError = &errMsg
		case probeRes.authFailed:
			// Non-401 auth/permission response (e.g. HTTP 403): record warning without falsely marking expired.
			upd.HealthStatus = "partial"
			upd.LastVerifiedAt = &nowStr
			errMsg := s.deps.Vault.ScrubText(probeRes.authReason)
			upd.LastError = &errMsg
		case probeRes.networkErr:
			// NEVER mark expired on timeout / DNS / 5xx!
			upd.HealthStatus = "unreachable"
			errMsg := s.deps.Vault.ScrubText(probeRes.networkReason)
			upd.LastError = &errMsg
		default:
			if probeRes.partial {
				upd.HealthStatus = "partial"
			} else {
				upd.HealthStatus = "ready"
			}
			upd.LastVerifiedAt = &nowStr
			emptyErr := ""
			upd.LastError = &emptyErr
			if probeRes.accountLabel != "" {
				al := probeRes.accountLabel
				upd.AccountLabel = &al
			}
			if probeRes.expiresOn != "" {
				eo := probeRes.expiresOn
				upd.ExpiresOn = &eo
			}
			if len(probeRes.scopes) > 0 {
				sc := append([]string{}, probeRes.scopes...)
				upd.Scopes = &sc
			}
			ms := append([]string{}, probeRes.missingScopes...)
			upd.MissingScopes = &ms
		}

		s.setupMu.Lock()
		latestCfg := s.deps.Config.Get()
		stillMatches := false
		for _, cur := range latestCfg.Connectors {
			if strings.EqualFold(cur.ID, c.ID) {
				stillMatches = cur.SecretRef == c.SecretRef &&
					cur.KeyVersion == c.KeyVersion &&
					cur.KeyFingerprint == c.KeyFingerprint
				break
			}
		}
		var nextSettings config.Settings
		var rev uint64
		var uerr error
		if stillMatches {
			nextSettings, _, rev, uerr = s.deps.Config.UpdateConnectorHealthWithRev(c.ID, upd)
		}
		s.setupMu.Unlock()
		if stillMatches && uerr == nil {
			changed = true
			s.deps.emitSettingsUpdated(rev, nextSettings)
		}
	}

	inbox := s.buildSetupInboxStatus(ctx)
	if changed {
		s.deps.Emit("setup:updated", inbox)
	}
	return inbox, nil
}

func shouldSkipHealthRefresh(c config.ConnectorConfig, now time.Time) bool {
	if strings.TrimSpace(c.LastVerifiedAt) == "" {
		return false
	}
	st := config.NormalizeConnectorHealthStatus(c.HealthStatus)
	if st == "expired" || st == "unreachable" {
		return false
	}
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(c.LastVerifiedAt))
	if err != nil {
		last, err = time.Parse(time.RFC3339Nano, strings.TrimSpace(c.LastVerifiedAt))
		if err != nil {
			return false
		}
	}
	return now.Sub(last) < connectorHealthCooldown
}

// MarkConnectorExpired is the passive E7 callback handler invoked when ConnectorRuntime observes
// an explicit HTTP 401 (or Cloudflare expired/disabled status) at runtime.
// Never touches Vault secrets, hosts, proxy_nodes, or the running local proxy.
func (s *SettingsService) MarkConnectorExpired(connectorID, reason string) {
	if s == nil || s.deps == nil || s.deps.Config == nil {
		return
	}
	cleanID := strings.ToLower(strings.TrimSpace(connectorID))
	if cleanID == "" {
		return
	}
	c, ok := s.deps.Config.GetConnector(cleanID)
	if !ok {
		return
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "HTTP 401 Unauthorized"
	}
	if s.deps.Vault != nil {
		cleanReason = s.deps.Vault.ScrubText(cleanReason)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	nextSettings, _, rev, err := s.deps.Config.UpdateConnectorHealthWithRev(c.ID, config.ConnectorHealthUpdate{
		HealthStatus:   "expired",
		LastVerifiedAt: &nowStr,
		LastError:      &cleanReason,
	})
	if err != nil {
		return
	}
	s.deps.emitSettingsUpdated(rev, nextSettings)
	inbox := s.buildSetupInboxStatus(context.Background())
	s.deps.Emit("setup:updated", inbox)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategoryConfig, "warn", "connector.auth", fmt.Sprintf("Connector %s marked expired after runtime auth rejection (%s)", c.ID, cleanReason), map[string]any{
			"connectorId": c.ID,
		})
	}
}

// VerifyAndSaveConnectorKey implements the full E1–E8 API key validation & atomic save state machine.
func (s *SettingsService) VerifyAndSaveConnectorKey(req VerifyConnectorKeyInput) (VerifyConnectorKeyResult, error) {
	cleaned := ""
	defer func() {
		req.Secret = ""
		cleaned = ""
	}()

	if s == nil || s.deps == nil || s.deps.Config == nil || s.deps.Vault == nil {
		return VerifyConnectorKeyResult{
			OK:        false,
			Outcome:   "error",
			Message:   "配置服务尚未就绪。",
			MessageEn: "Settings service unavailable.",
		}, errors.New("settings service unavailable")
	}

	// E8: serialize verification/save operations to prevent concurrent double-submit races.
	s.setupMu.Lock()
	defer s.setupMu.Unlock()

	ctx := context.Background()
	targetID := strings.ToLower(strings.TrimSpace(req.ID))
	if targetID == "" {
		return VerifyConnectorKeyResult{
			OK:        false,
			Outcome:   "format_error",
			Message:   "未指定要配置的连接器 ID。",
			MessageEn: "Connector id is required.",
		}, nil
	}

	existing, hasExisting := s.deps.Config.GetConnector(targetID)
	spec, isBuiltinFamily := config.MatchBuiltinConnectorFamily(targetID, existing.BaseURL)
	if !isBuiltinFamily && !hasExisting {
		return VerifyConnectorKeyResult{
			OK:        false,
			Outcome:   "format_error",
			Message:   fmt.Sprintf("未找到连接器 %q。", targetID),
			MessageEn: fmt.Sprintf("Connector %q not found.", targetID),
		}, nil
	}

	// E1-A: Trim whitespace/newlines and strip accidental "Bearer " / "Token " prefix.
	raw := strings.NewReplacer("\r", "", "\n", "").Replace(req.Secret)
	raw = strings.TrimSpace(raw)
	strippedPrefix := false
	if reStripAuthPrefix.MatchString(raw) {
		raw = strings.TrimSpace(reStripAuthPrefix.ReplaceAllString(raw, ""))
		strippedPrefix = true
	}
	cleaned = raw

	// E1-B: Local format pre-check (0 HTTP calls!).
	familyID := ""
	if isBuiltinFamily {
		familyID = spec.ID
	}
	if zhErr, enErr := validateConnectorSecretFormat(familyID, cleaned); zhErr != "" {
		return VerifyConnectorKeyResult{
			OK:             false,
			Outcome:        "format_error",
			Message:        zhErr,
			MessageEn:      enErr,
			StrippedPrefix: strippedPrefix,
			ConnectorID:    targetID,
		}, nil
	}

	fp := sha256HexPrefix16(cleaned)
	hasExistingSecret := hasExisting && s.hasResolvedVaultSecret(ctx, existing.SecretRef)

	// E6: Identical key fingerprint dedup + read-only health recheck when already ready.
	existingStatus := config.NormalizeConnectorHealthStatus(existing.HealthStatus)
	if existingStatus == "" && hasExistingSecret {
		existingStatus = "ready"
	}
	if hasExisting && hasExistingSecret && existingStatus == "ready" && !req.SaveAsNew {
		existingFP := strings.TrimSpace(existing.KeyFingerprint)
		if existingFP == "" && existing.SecretRef != "" {
			if prevPayload, _, rerr := s.deps.Vault.Resolve(ctx, existing.SecretRef); rerr == nil && prevPayload.Secret != "" {
				existingFP = sha256HexPrefix16(prevPayload.Secret)
				prevPayload.Secret = ""
			}
		}
		if existingFP != "" && len(existingFP) == len(fp) && subtle.ConstantTimeCompare([]byte(existingFP), []byte(fp)) == 1 {
			ver := existing.KeyVersion
			if ver <= 0 {
				ver = 1
			}
			if isBuiltinFamily {
				baseURL := s.effectiveVerifyBaseURL(spec.ID, existing.BaseURL)
				probeRes := s.runConnectorVerify(ctx, spec.ID, baseURL, cleaned, req.UseLocalProxy)
				if probeRes.networkErr {
					running, listen := s.localProxyStatus()
					return VerifyConnectorKeyResult{
						OK:                    false,
						Outcome:               "network_timeout",
						Message:               "与当前密钥一致，但只读健康复检网络超时（并非密钥错误），原配置保持不变。",
						MessageEn:             "Key matches active secret, but read-only health recheck timed out (not a bad key). Existing config preserved.",
						StrippedPrefix:        strippedPrefix,
						ConnectorID:           existing.ID,
						AccountLabel:          existing.AccountLabel,
						KeyVersion:            ver,
						CanRetryViaLocalProxy: running && listen != "",
						LocalProxyListen:      listen,
					}, nil
				}
				if probeRes.authFailed {
					return VerifyConnectorKeyResult{
						OK:             false,
						Outcome:        "auth_failed",
						Message:        "与当前密钥一致，但服务端返回鉴权失败（HTTP 401/403），请前往平台重新生成新密钥。",
						MessageEn:      "Matches current secret, but upstream rejected it (HTTP 401/403). Please generate a new key.",
						StrippedPrefix: strippedPrefix,
						ConnectorID:    existing.ID,
						AccountLabel:   existing.AccountLabel,
						KeyVersion:     ver,
					}, nil
				}
				nowStr := time.Now().UTC().Format(time.RFC3339)
				emptyErr := ""
				upd := config.ConnectorHealthUpdate{
					HealthStatus:   "ready",
					LastVerifiedAt: &nowStr,
					LastError:      &emptyErr,
					KeyFingerprint: &fp,
				}
				if probeRes.partial {
					upd.HealthStatus = "partial"
				}
				if probeRes.accountLabel != "" {
					al := probeRes.accountLabel
					upd.AccountLabel = &al
				}
				if probeRes.expiresOn != "" {
					eo := probeRes.expiresOn
					upd.ExpiresOn = &eo
				}
				if len(probeRes.scopes) > 0 {
					sc := append([]string{}, probeRes.scopes...)
					upd.Scopes = &sc
				}
				ms := append([]string{}, probeRes.missingScopes...)
				upd.MissingScopes = &ms
				if nextSettings, updatedConn, rev, uerr := s.deps.Config.UpdateConnectorHealthWithRev(existing.ID, upd); uerr == nil {
					existing = updatedConn
					s.deps.emitSettingsUpdated(rev, nextSettings)
				}
			}
			inbox := s.buildSetupInboxStatus(ctx)
			s.deps.Emit("setup:updated", inbox)
			return VerifyConnectorKeyResult{
				OK:             true,
				Outcome:        "unchanged",
				Message:        "与当前正在使用的密钥一致，已跳过重复写盘并完成只读健康复检。",
				MessageEn:      "Matches the active key. Skipped duplicate write and passed read-only health recheck.",
				StrippedPrefix: strippedPrefix,
				ConnectorID:    existing.ID,
				AccountLabel:   existing.AccountLabel,
				KeyVersion:     ver,
				ExpiresOn:      existing.ExpiresOn,
				Inbox:          &inbox,
			}, nil
		}
	}

	// E2 / E3 / E4: In-memory verification BEFORE mutating Vault or settings.json!
	var probeRes connectorVerifyProbe
	if isBuiltinFamily {
		baseURL := s.effectiveVerifyBaseURL(spec.ID, existing.BaseURL)
		probeRes = s.runConnectorVerify(ctx, spec.ID, baseURL, cleaned, req.UseLocalProxy)

		if probeRes.networkErr {
			running, listen := s.localProxyStatus()
			msgZh := "直连目标 API 超时或网络不可达（并非密钥错误），原旧密钥已完好保留。"
			msgEn := "Network timeout or unreachable upstream (not a bad key). Existing key preserved."
			if req.UseLocalProxy {
				if !running || listen == "" {
					msgZh = "本机代理当前未运行，无法经由本机代理重试验通；原旧密钥已完好保留。"
					msgEn = "Local proxy is not running; cannot retry via local proxy. Existing key preserved."
				} else {
					msgZh = fmt.Sprintf("经由本机代理 (%s) 验通仍超时或不可达，请检查代理节点后重试；原旧密钥已完好保留。", listen)
					msgEn = fmt.Sprintf("Verification via local proxy (%s) still timed out. Existing key preserved.", listen)
				}
			}
			return VerifyConnectorKeyResult{
				OK:                    false,
				Outcome:               "network_timeout",
				Message:               msgZh,
				MessageEn:             msgEn,
				StrippedPrefix:        strippedPrefix,
				ConnectorID:           targetID,
				CanRetryViaLocalProxy: running && listen != "",
				LocalProxyListen:      listen,
			}, nil
		}

		if probeRes.authFailed {
			msgZh := "密钥验通失败（服务端返回鉴权拒绝），原有有效密钥已完好保留未覆盖。"
			msgEn := "Authentication failed (upstream rejected the key). Previous valid key was preserved untouched."
			if !hasExistingSecret {
				msgZh = "密钥验通失败（服务端返回鉴权拒绝），未写入无效密钥。"
				msgEn = "Authentication failed (upstream rejected the key). Nothing was saved."
			}
			return VerifyConnectorKeyResult{
				OK:             false,
				Outcome:        "auth_failed",
				Message:        msgZh,
				MessageEn:      msgEn,
				StrippedPrefix: strippedPrefix,
				ConnectorID:    targetID,
				KeyVersion:     existing.KeyVersion,
			}, nil
		}

		if probeRes.partial && !req.AcceptPartialScopes {
			return VerifyConnectorKeyResult{
				OK:             false,
				Outcome:        "partial_scopes",
				Message:        "Token 有效，但缺少 Workers/D1 等部分权限。可先按现有权限保存，或补全权限后重贴。",
				MessageEn:      "Token is valid but missing optional scopes (e.g. Workers/D1). Save with current scopes or update permissions.",
				StrippedPrefix: strippedPrefix,
				ConnectorID:    targetID,
				AccountLabel:   probeRes.accountLabel,
				ExpiresOn:      probeRes.expiresOn,
				ScopeChecks:    probeRes.scopeChecks,
			}, nil
		}
	}

	// E5: Cross-account conflict detection when rotating an existing configured connector.
	verifiedAcct := strings.TrimSpace(probeRes.accountLabel)
	prevAcct := strings.TrimSpace(existing.AccountLabel)
	if hasExisting && hasExistingSecret && prevAcct != "" && verifiedAcct != "" &&
		!strings.EqualFold(prevAcct, verifiedAcct) &&
		!req.ConfirmAccountSwitch && !req.SaveAsNew {
		return VerifyConnectorKeyResult{
			OK:               false,
			Outcome:          "account_conflict",
			Message:          fmt.Sprintf("检测到跨账号变更（%s -> %s），请确认覆盖主账号或另存为独立连接器。", prevAcct, verifiedAcct),
			MessageEn:        fmt.Sprintf("Account mismatch detected (%s -> %s). Confirm overwrite or save as an independent connector.", prevAcct, verifiedAcct),
			StrippedPrefix:   strippedPrefix,
			ConnectorID:      existing.ID,
			AccountLabel:     verifiedAcct,
			PrevAccountLabel: prevAcct,
			ExpiresOn:        probeRes.expiresOn,
			ScopeChecks:      probeRes.scopeChecks,
		}, nil
	}

	// Determine target connector ID / name / keyVersion (overwrite vs saveAsNew).
	saveID := targetID
	saveName := ""
	nextVersion := 1
	var mergeBase *config.ConnectorConfig
	if req.SaveAsNew {
		basePrefix := targetID
		if isBuiltinFamily {
			basePrefix = spec.ID
		}
		saveID, saveName = s.allocateNextConnectorID(ctx, basePrefix, spec.Name, existing.Name)
		nextVersion = 1
	} else {
		if hasExisting {
			mergeBase = &existing
			saveName = existing.Name
			if existing.KeyVersion > 0 {
				nextVersion = existing.KeyVersion + 1
			} else if hasExistingSecret {
				nextVersion = 2
			}
		}
	}

	targetRef := "vault://connector/" + saveID
	if !req.SaveAsNew && hasExisting && strings.HasPrefix(strings.TrimSpace(existing.SecretRef), "vault://connector/") {
		targetRef = strings.TrimSpace(existing.SecretRef)
	}

	healthStatus := "ready"
	outcome := "saved"
	if probeRes.partial {
		healthStatus = "partial"
		outcome = "saved_partial"
	}
	if req.SaveAsNew {
		outcome = "saved_as_new"
	}

	var nextConn config.ConnectorConfig
	if isBuiltinFamily {
		nextConn = config.BuildConnectorConfigFromBuiltin(spec, saveID, saveName, targetRef, mergeBase)
		if req.SaveAsNew {
			// Ensure saveAsNew preserves any test-overridden baseUrl when running against local mocks.
			if existing.BaseURL != "" && s.allowLoopbackVerifyForTest {
				nextConn.BaseURL = existing.BaseURL
				nextConn.AllowedHosts = append([]string(nil), existing.AllowedHosts...)
			}
		}
	} else {
		nextConn = existing
		nextConn.ID = saveID
		if saveName != "" {
			nextConn.Name = saveName
		}
		nextConn.SecretRef = targetRef
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	nextConn.Enabled = true
	nextConn.HealthStatus = healthStatus
	if verifiedAcct != "" {
		nextConn.AccountLabel = verifiedAcct
	} else if !req.SaveAsNew && hasExisting {
		nextConn.AccountLabel = existing.AccountLabel
	}
	nextConn.Scopes = append([]string(nil), probeRes.scopes...)
	nextConn.MissingScopes = append([]string(nil), probeRes.missingScopes...)
	nextConn.ExpiresOn = strings.TrimSpace(probeRes.expiresOn)
	nextConn.LastVerifiedAt = nowStr
	nextConn.LastError = ""
	nextConn.KeyFingerprint = fp
	nextConn.KeyVersion = nextVersion

	// E8: Atomic write Vault + settings.json with full rollback on failure!
	var prevSecretPayload vault.SecretPayload
	var prevSecretMeta vault.CredentialMeta
	hadPrevSecret := false
	if p, m, rerr := s.deps.Vault.Resolve(ctx, targetRef); rerr == nil {
		prevSecretPayload = p
		prevSecretMeta = m
		hadPrevSecret = true
	}
	defer func() {
		prevSecretPayload.Secret = ""
		prevSecretPayload.Passphrase = ""
	}()

	meta, verr := s.deps.Vault.StoreWithRef(ctx, targetRef, agent.FormatConnectorSecretLabel(nextConn.Name), vault.KindConnectorSecret, "", vault.SecretPayload{
		Secret: cleaned,
	})
	if verr != nil {
		return VerifyConnectorKeyResult{
			OK:        false,
			Outcome:   "error",
			Message:   "写入本地凭据保险箱失败：" + s.deps.Vault.ScrubText(verr.Error()),
			MessageEn: "Failed to store key in local Vault: " + s.deps.Vault.ScrubText(verr.Error()),
		}, s.deps.scrubErr(verr)
	}
	nextConn.SecretRef = meta.Ref

	nextSettings, savedConn, rev, serr := s.deps.Config.UpsertConnectorWithRev(nextConn)
	if serr != nil {
		// Roll back Vault cleanly so failed persist leaves zero dirty data!
		if hadPrevSecret {
			_, _ = s.deps.Vault.StoreWithRef(ctx, targetRef, prevSecretMeta.Label, prevSecretMeta.Kind, "", prevSecretPayload)
		} else {
			_ = s.deps.Vault.Delete(ctx, meta.Ref)
		}
		return VerifyConnectorKeyResult{
			OK:        false,
			Outcome:   "error",
			Message:   "保存连接器配置失败，已自动回滚凭据：" + s.deps.Vault.ScrubText(serr.Error()),
			MessageEn: "Failed to persist connector config (Vault rolled back): " + s.deps.Vault.ScrubText(serr.Error()),
		}, s.deps.scrubErr(serr)
	}

	s.deps.Emit("vault:updated", map[string]string{"credRef": savedConn.SecretRef, "connectorId": savedConn.ID})
	s.deps.emitSettingsUpdated(rev, nextSettings)
	inbox := s.buildSetupInboxStatus(ctx)
	s.deps.Emit("setup:updated", inbox)
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategoryConfig, "info", "connector.setup", fmt.Sprintf("Verified and saved connector %s (outcome=%s, keyVersion=%d)", savedConn.ID, outcome, savedConn.KeyVersion), map[string]any{
			"connectorId": savedConn.ID,
			"outcome":     outcome,
			"keyVersion":  savedConn.KeyVersion,
		})
	}

	msgZh := "只读验通成功，密钥已原子封存至本地 Vault。"
	msgEn := "Verified via read-only check and saved atomically to local Vault."
	switch outcome {
	case "saved_partial":
		msgZh = "已按现有权限原子保存至本地 Vault，稍后可随时补全缺失权限。"
		msgEn = "Saved atomically with current scopes to local Vault. You can add missing scopes anytime."
	case "saved_as_new":
		msgZh = fmt.Sprintf("已保留原账号，并将新账号独立封存为 %s。", savedConn.ID)
		msgEn = fmt.Sprintf("Original account preserved. Saved new account as independent connector %s.", savedConn.ID)
	}

	if cleanSessID := strings.TrimSpace(req.SessionID); cleanSessID != "" {
		s.recordSetupSessionVerifyAudit(ctx, cleanSessID, targetID, savedConn, outcome, msgZh, msgEn, inbox)
	}

	return VerifyConnectorKeyResult{
		OK:             true,
		Outcome:        outcome,
		Message:        msgZh,
		MessageEn:      msgEn,
		StrippedPrefix: strippedPrefix,
		ConnectorID:    savedConn.ID,
		AccountLabel:   savedConn.AccountLabel,
		KeyVersion:     savedConn.KeyVersion,
		ExpiresOn:      savedConn.ExpiresOn,
		ScopeChecks:    probeRes.scopeChecks,
		Inbox:          &inbox,
	}, nil
}

// ClearConnectorKey deletes vault://connector/<id> and resets/removes connector auth WITHOUT
// touching hosts, proxy_nodes, subscriptions, or the running local proxy.
// When sessionID is non-empty, marks the active setup_wizard_card cleared and appends a sanitized audit note.
func (s *SettingsService) ClearConnectorKey(id string, sessionID string) (SetupInboxStatus, error) {
	if s == nil || s.deps == nil || s.deps.Config == nil || s.deps.Vault == nil {
		return SetupInboxStatus{}, errors.New("settings service unavailable")
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()

	ctx := context.Background()
	cleanID := strings.ToLower(strings.TrimSpace(id))
	if cleanID == "" {
		return s.buildSetupInboxStatus(ctx), fmt.Errorf("%w: connector id is required", ErrInvalidInput)
	}

	existing, hasExisting := s.deps.Config.GetConnector(cleanID)
	vaultRef := "vault://connector/" + cleanID
	if hasExisting && strings.HasPrefix(strings.TrimSpace(existing.SecretRef), "vault://connector/") {
		vaultRef = strings.TrimSpace(existing.SecretRef)
	}

	if hasExisting {
		if config.IsBuiltinConnectorID(existing.ID) {
			// Preserve learned endpoints / playbookSkill / docUrl on built-in connectors while resetting auth state.
			cleared := existing
			cleared.SecretRef = ""
			cleared.Enabled = false
			cleared.HealthStatus = "unconfigured"
			cleared.AccountLabel = ""
			cleared.Scopes = nil
			cleared.MissingScopes = nil
			cleared.ExpiresOn = ""
			cleared.LastVerifiedAt = ""
			cleared.LastError = ""
			cleared.KeyFingerprint = ""
			cleared.KeyVersion = 0
			nextSettings, _, rev, err := s.deps.Config.UpsertConnectorWithRev(cleared)
			if err != nil {
				return s.buildSetupInboxStatus(ctx), s.deps.scrubErr(err)
			}
			s.deps.emitSettingsUpdated(rev, nextSettings)
		} else {
			nextSettings, _, rev, err := s.deps.Config.DeleteConnectorWithRev(existing.ID)
			if err != nil {
				return s.buildSetupInboxStatus(ctx), s.deps.scrubErr(err)
			}
			s.deps.emitSettingsUpdated(rev, nextSettings)
		}
	}

	if derr := s.deps.Vault.Delete(ctx, vaultRef); derr == nil {
		s.deps.Emit("vault:updated", map[string]string{"deleted": vaultRef, "connectorId": cleanID})
	}

	inbox := s.buildSetupInboxStatus(ctx)
	s.deps.Emit("setup:updated", inbox)
	if cleanSessID := strings.TrimSpace(sessionID); cleanSessID != "" {
		s.recordSetupSessionClearAudit(ctx, cleanSessID, cleanID, inbox)
	}
	if s.deps.Logs != nil {
		s.deps.Logs.Publish(CategoryConfig, "info", "connector.clear", fmt.Sprintf("Cleared connector key for %s (hosts and local proxy untouched)", cleanID), map[string]any{
			"connectorId": cleanID,
		})
	}
	return inbox, nil
}

func (s *SettingsService) allocateNextConnectorID(ctx context.Context, baseID, specName, existingName string) (string, string) {
	baseLabel := strings.TrimSpace(specName)
	if baseLabel == "" {
		baseLabel = strings.TrimSpace(existingName)
	}
	if baseLabel == "" {
		baseLabel = baseID
	}
	for n := 2; n < 1000; n++ {
		candID := fmt.Sprintf("%s-%d", baseID, n)
		if _, exists := s.deps.Config.GetConnector(candID); exists {
			continue
		}
		if s.deps.Vault != nil {
			if _, _, err := s.deps.Vault.Resolve(ctx, "vault://connector/"+candID); err == nil {
				continue
			}
		}
		return candID, fmt.Sprintf("%s #%d", baseLabel, n)
	}
	return fmt.Sprintf("%s-%d", baseID, time.Now().Unix()%10000), baseLabel
}

func validateConnectorSecretFormat(familyID, cleaned string) (zhErr, enErr string) {
	if cleaned == "" {
		return "API Key 不能为空，请粘贴有效密钥。", "API Key cannot be empty."
	}
	if strings.ContainsAny(cleaned, " \t") {
		return "检测到密钥中间包含空格，请确认只复制了纯 API Key。", "Whitespace detected inside the key. Paste only the raw API Key."
	}
	switch familyID {
	case config.BuiltinConnectorCloudflare:
		if strings.Contains(cleaned, "://") || strings.Contains(cleaned, "@") {
			return "这看起来像网址或邮箱，不是 Cloudflare API Token。请回到 API Tokens 页面复制刚创建的自定义 Token。",
				"This looks like a URL or email, not a Cloudflare API Token. Copy the custom token from API Tokens."
		}
		if reCFGlobalAPIKey.MatchString(cleaned) {
			return "检测到这是 Cloudflare Global API Key（37 位十六进制）。为保障安全，请改用最小权限的自定义 API Token。",
				"Detected a 37-character Cloudflare Global API Key. Use a least-privilege custom API Token instead."
		}
		if len(cleaned) < 16 {
			return "长度过短，请确认复制了完整的 Cloudflare API Token（通常约 40 位）。",
				"Token is too short. Copy the full Cloudflare API Token (typically ~40 characters)."
		}
	case config.BuiltinConnectorWebshare:
		if reProxyURLPrefix.MatchString(cleaned) || (strings.Contains(cleaned, "@") && strings.Contains(cleaned, ":")) {
			return "检测到你贴的是单条代理链接（如 http://user:pass@ip:port），而不是 Webshare API Token。请到 Webshare 后台 API → Keys 复制 API Token。",
				"Detected a proxy URL instead of a Webshare API Token. Copy the API Token from Webshare API -> Keys."
		}
		if len(cleaned) < 12 {
			return "长度过短，请确认复制了完整的 Webshare API Token。",
				"Token is too short. Copy the full Webshare API Token."
		}
	case config.BuiltinConnectorNarwhal:
		if strings.HasPrefix(cleaned, "eyJ") && strings.Count(cleaned, ".") == 2 {
			return "检测到这是短期登录 JWT 令牌，很快会过期。请到独角鲸云「个人资料 → API Key」复制以 rnm_ 开头的长期 API Key。",
				"Detected a short-lived login JWT token. Copy the long-lived API Key starting with rnm_ from Profile -> API Key."
		}
		if !strings.HasPrefix(cleaned, "rnm_") {
			return "独角鲸云 API Key 必须以 rnm_ 开头，请检查是否复制错了字段。",
				"Narwhal Cloud API Key must start with rnm_. Please verify you copied the right field."
		}
		if len(cleaned) < 8 {
			return "独角鲸云 API Key 长度过短，请确认已完整复制。",
				"Narwhal Cloud API Key is too short. Please copy the complete key."
		}
	default:
		if len(cleaned) < 4 {
			return "API Key 长度过短，请检查后重试。", "API Key is too short."
		}
	}
	return "", ""
}

func (s *SettingsService) effectiveVerifyBaseURL(familyID, existingBaseURL string) string {
	if s != nil && len(s.builtinBaseURLOverrides) > 0 {
		if ov := strings.TrimSpace(s.builtinBaseURLOverrides[familyID]); ov != "" {
			return strings.TrimRight(ov, "/")
		}
	}
	if strings.TrimSpace(existingBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(existingBaseURL), "/")
	}
	if spec, ok := config.FindBuiltinConnectorSpec(familyID); ok {
		return strings.TrimRight(spec.BaseURL, "/")
	}
	return ""
}

func (s *SettingsService) localProxyStatus() (bool, string) {
	if s != nil && s.localProxyStatusOverride != nil {
		return s.localProxyStatusOverride()
	}
	if s == nil || s.deps == nil {
		return false, ""
	}
	if s.deps.Proxy != nil && s.deps.Proxy.IsRunning() {
		st := s.deps.Proxy.Status()
		listen := strings.TrimSpace(st.MixedListen)
		if listen == "" {
			lp := s.deps.Config.Get().LocalProxy
			host := strings.TrimSpace(lp.MixedHost)
			if host == "" {
				host = "127.0.0.1"
			}
			port := lp.MixedPort
			if port <= 0 {
				port = 7897
			}
			listen = net.JoinHostPort(host, strconv.Itoa(port))
		}
		return true, listen
	}
	return false, ""
}

func normalizeLoopbackProxyListen(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	scheme := ""
	hostPort := trimmed
	if idx := strings.Index(trimmed, "://"); idx > 0 {
		scheme = trimmed[:idx+3]
		hostPort = trimmed[idx+3:]
	}
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		return trimmed
	}
	cleanHost := strings.TrimSpace(host)
	if cleanHost == "" || cleanHost == "0.0.0.0" || cleanHost == "::" || cleanHost == "*" {
		return scheme + net.JoinHostPort("127.0.0.1", port)
	}
	return trimmed
}

func (s *SettingsService) buildVerifyHTTPClient(useLocalProxy bool) (*http.Client, error) {
	timeout := defaultVerifyTimeout
	if s != nil && s.verifyTimeout > 0 {
		timeout = s.verifyTimeout
	}
	allowLoop := s != nil && s.allowLoopbackVerifyForTest

	if !useLocalProxy {
		return netsec.NewSafeHTTPClient(timeout, allowLoop, []string{"Authorization"}, nil), nil
	}

	running, listen := s.localProxyStatus()
	if !running || strings.TrimSpace(listen) == "" {
		return nil, errors.New("local proxy is not running")
	}
	proxyRaw := normalizeLoopbackProxyListen(listen)
	if !strings.Contains(proxyRaw, "://") {
		proxyRaw = "http://" + proxyRaw
	}
	proxyU, err := url.Parse(proxyRaw)
	if err != nil || proxyU.Host == "" {
		return nil, fmt.Errorf("invalid local proxy listen address %q", listen)
	}

	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxyU),
		DialContext:           (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 15 * time.Second}).DialContext,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	safeRT := &explicitProxySafeRoundTripper{
		allowLoopback: allowLoop,
		base:          tr,
	}
	return &http.Client{
		Transport: safeRT,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if req.URL != nil {
				if _, verr := netsec.ValidatePublicURL(req.URL.String(), allowLoop); verr != nil {
					return verr
				}
			}
			netsec.StripSensitiveHeadersOnRedirect(req, via, []string{"Authorization"})
			return nil
		},
	}, nil
}

type explicitProxySafeRoundTripper struct {
	allowLoopback bool
	base          http.RoundTripper
}

func (rt *explicitProxySafeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, netsec.ErrSSRFBlocked
	}
	if _, err := netsec.ValidatePublicURL(req.URL.String(), rt.allowLoopback); err != nil {
		return nil, err
	}
	return rt.base.RoundTrip(req)
}

func (s *SettingsService) runConnectorVerify(ctx context.Context, familyID, baseURL, secret string, useLocalProxy bool) connectorVerifyProbe {
	client, err := s.buildVerifyHTTPClient(useLocalProxy)
	if err != nil {
		return connectorVerifyProbe{networkErr: true, networkReason: err.Error()}
	}
	switch familyID {
	case config.BuiltinConnectorCloudflare:
		return verifyCloudflareToken(ctx, client, baseURL, secret)
	case config.BuiltinConnectorWebshare:
		return verifyWebshareToken(ctx, client, baseURL, secret)
	case config.BuiltinConnectorNarwhal:
		return verifyNarwhalToken(ctx, client, baseURL, secret)
	default:
		return connectorVerifyProbe{}
	}
}

func doVerifyGET(ctx context.Context, client *http.Client, targetURL, authHeader string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "RouteHelm-Verify/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if rerr != nil {
		return resp.StatusCode, nil, rerr
	}
	return resp.StatusCode, body, nil
}

func verifyCloudflareToken(ctx context.Context, client *http.Client, baseURL, token string) connectorVerifyProbe {
	auth := "Bearer " + token
	code, body, err := doVerifyGET(ctx, client, baseURL+"/user/tokens/verify", auth)
	if err != nil {
		return connectorVerifyProbe{networkErr: true, networkReason: err.Error()}
	}
	if code >= 500 || code == http.StatusTooManyRequests {
		return connectorVerifyProbe{networkErr: true, networkReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code == http.StatusUnauthorized {
		return connectorVerifyProbe{authFailed: true, explicitExpired: true, authReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code == http.StatusForbidden {
		return connectorVerifyProbe{authFailed: true, explicitExpired: false, authReason: fmt.Sprintf("HTTP %d", code)}
	}

	var verifyResp struct {
		Success bool `json:"success"`
		Result  struct {
			ID        string `json:"id"`
			Status    string `json:"status"`
			ExpiresOn string `json:"expires_on"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &verifyResp); err != nil {
		if code >= 200 && code < 300 {
			return connectorVerifyProbe{networkErr: true, networkReason: "unexpected non-JSON response from /user/tokens/verify"}
		}
		return connectorVerifyProbe{authFailed: true, authReason: fmt.Sprintf("HTTP %d", code)}
	}
	st := strings.ToLower(strings.TrimSpace(verifyResp.Result.Status))
	if !verifyResp.Success || st == "expired" || st == "disabled" || st == "revoked" || (st != "" && st != "active") {
		reason := fmt.Sprintf("Cloudflare token status=%q", st)
		if st == "" {
			reason = "Cloudflare /user/tokens/verify rejected token"
		}
		isExpired := st == "expired" || st == "disabled" || st == "revoked"
		return connectorVerifyProbe{authFailed: true, explicitExpired: isExpired, authReason: reason}
	}

	expiresOn := strings.TrimSpace(verifyResp.Result.ExpiresOn)
	checks := []ConnectorScopeCheck{
		{
			Scope:    "tokens:verify",
			Label:    "/user/tokens/verify",
			LabelEn:  "/user/tokens/verify",
			Endpoint: "GET /user/tokens/verify",
			OK:       true,
			Required: true,
			Detail:   "令牌有效未过期",
			DetailEn: "Token active and valid",
		},
	}

	// Step 2: Check Zone / DNS scope via GET /zones?per_page=5
	zonesOK := false
	zoneCount := 0
	firstZoneName := ""
	if zCode, zBody, zErr := doVerifyGET(ctx, client, baseURL+"/zones?per_page=5", auth); zErr == nil && zCode >= 200 && zCode < 300 {
		var zResp struct {
			Success bool `json:"success"`
			Result  []struct {
				Name string `json:"name"`
			} `json:"result"`
		}
		if json.Unmarshal(zBody, &zResp) == nil && zResp.Success {
			zonesOK = true
			zoneCount = len(zResp.Result)
			if zoneCount > 0 {
				firstZoneName = strings.TrimSpace(zResp.Result[0].Name)
			}
		}
	}
	zoneDetailZh := "未授权域名解析读取权限"
	zoneDetailEn := "Missing Zone/DNS read permission"
	if zonesOK {
		if firstZoneName != "" {
			zoneDetailZh = fmt.Sprintf("已授权（可访问 %s 等 %d 个域名）", firstZoneName, zoneCount)
			zoneDetailEn = fmt.Sprintf("Authorized (%d zone(s), e.g. %s)", zoneCount, firstZoneName)
		} else {
			zoneDetailZh = "已授权域名解析管理"
			zoneDetailEn = "Authorized for Zone/DNS management"
		}
	}
	checks = append(checks, ConnectorScopeCheck{
		Scope:    "zone:dns",
		Label:    "Zone / DNS",
		LabelEn:  "Zone / DNS",
		Endpoint: "GET /zones",
		OK:       zonesOK,
		Required: false,
		Detail:   zoneDetailZh,
		DetailEn: zoneDetailEn,
	})

	// Step 3: Check Account & Workers/D1 scope via GET /accounts?per_page=5 + /accounts/{id}/workers/scripts
	accountsOK := false
	workersOK := false
	accountID := ""
	accountName := ""
	if aCode, aBody, aErr := doVerifyGET(ctx, client, baseURL+"/accounts?per_page=5", auth); aErr == nil && aCode >= 200 && aCode < 300 {
		var aResp struct {
			Success bool `json:"success"`
			Result  []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"result"`
		}
		if json.Unmarshal(aBody, &aResp) == nil && aResp.Success && len(aResp.Result) > 0 {
			accountsOK = true
			accountID = strings.TrimSpace(aResp.Result[0].ID)
			accountName = strings.TrimSpace(aResp.Result[0].Name)
		}
	}
	if accountsOK && accountID != "" {
		wCode, wBody, wErr := doVerifyGET(ctx, client, baseURL+"/accounts/"+url.PathEscape(accountID)+"/workers/scripts", auth)
		if wErr == nil && wCode >= 200 && wCode < 300 {
			var wResp struct {
				Success bool `json:"success"`
			}
			if json.Unmarshal(wBody, &wResp) == nil && wResp.Success {
				workersOK = true
			}
		}
	}

	workersGranted := accountsOK && workersOK
	wDetailZh := "未授权（暂无法一键部署探针面板到 Cloudflare Workers）"
	wDetailEn := "Missing (cannot deploy Probe Hub to Cloudflare Workers yet)"
	if workersGranted {
		wDetailZh = "已授权（可部署探针面板到 Workers/D1）"
		wDetailEn = "Authorized for Workers/D1 Probe Hub deployment"
	}
	checks = append(checks, ConnectorScopeCheck{
		Scope:    "account:workers",
		Label:    "Account / Workers & D1",
		LabelEn:  "Account / Workers & D1",
		Endpoint: "GET /accounts",
		OK:       workersGranted,
		Required: false,
		Detail:   wDetailZh,
		DetailEn: wDetailEn,
	})

	scopes := []string{"tokens:verify"}
	var missing []string
	if zonesOK {
		scopes = append(scopes, "zone:dns")
	} else {
		missing = append(missing, "zone:dns")
	}
	if workersGranted {
		scopes = append(scopes, "account:workers")
	} else {
		missing = append(missing, "account:workers")
	}

	acctLabel := accountName
	if acctLabel == "" && firstZoneName != "" {
		acctLabel = firstZoneName
	}
	if acctLabel == "" && verifyResp.Result.ID != "" {
		idShort := verifyResp.Result.ID
		if len(idShort) > 8 {
			idShort = idShort[:8]
		}
		acctLabel = "cf-token:" + idShort
	}

	return connectorVerifyProbe{
		accountLabel:  acctLabel,
		expiresOn:     expiresOn,
		scopes:        scopes,
		missingScopes: missing,
		scopeChecks:   checks,
		partial:       len(missing) > 0,
	}
}

func verifyWebshareToken(ctx context.Context, client *http.Client, baseURL, token string) connectorVerifyProbe {
	code, body, err := doVerifyGET(ctx, client, baseURL+"/proxy/config/", "Token "+token)
	if err != nil {
		return connectorVerifyProbe{networkErr: true, networkReason: err.Error()}
	}
	if code >= 500 || code == http.StatusTooManyRequests {
		return connectorVerifyProbe{networkErr: true, networkReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code == http.StatusUnauthorized {
		return connectorVerifyProbe{authFailed: true, explicitExpired: true, authReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code == http.StatusForbidden {
		return connectorVerifyProbe{authFailed: true, explicitExpired: false, authReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code < 200 || code >= 300 {
		return connectorVerifyProbe{networkErr: true, networkReason: fmt.Sprintf("HTTP %d", code)}
	}

	var raw map[string]any
	acctLabel := "webshare-account"
	if json.Unmarshal(body, &raw) == nil {
		// Extract ONLY safe non-secret identifiers (NEVER proxy_list_download_token or password!).
		for _, k := range []string{"email", "username"} {
			if v, ok := raw[k].(string); ok && strings.TrimSpace(v) != "" {
				acctLabel = strings.TrimSpace(v)
				break
			}
		}
		if acctLabel == "webshare-account" {
			if idVal, ok := raw["id"]; ok && idVal != nil {
				switch tv := idVal.(type) {
				case float64:
					acctLabel = fmt.Sprintf("webshare#%d", int64(tv))
				case string:
					if strings.TrimSpace(tv) != "" {
						acctLabel = "webshare#" + strings.TrimSpace(tv)
					}
				}
			}
		}
	}

	return connectorVerifyProbe{
		accountLabel: acctLabel,
		scopes:       []string{"proxy:config", "proxy:list"},
		scopeChecks: []ConnectorScopeCheck{
			{
				Scope:    "proxy:config",
				Label:    "/proxy/config/",
				LabelEn:  "/proxy/config/",
				Endpoint: "GET /proxy/config/",
				OK:       true,
				Required: true,
				Detail:   "Webshare API Token 验通有效",
				DetailEn: "Webshare API Token verified",
			},
		},
	}
}

func verifyNarwhalToken(ctx context.Context, client *http.Client, baseURL, token string) connectorVerifyProbe {
	code, body, err := doVerifyGET(ctx, client, baseURL+"/user/me", "Bearer "+token)
	if err != nil {
		return connectorVerifyProbe{networkErr: true, networkReason: err.Error()}
	}
	if code >= 500 || code == http.StatusTooManyRequests {
		return connectorVerifyProbe{networkErr: true, networkReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code == http.StatusUnauthorized {
		return connectorVerifyProbe{authFailed: true, explicitExpired: true, authReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code == http.StatusForbidden {
		return connectorVerifyProbe{authFailed: true, explicitExpired: false, authReason: fmt.Sprintf("HTTP %d", code)}
	}
	if code < 200 || code >= 300 {
		return connectorVerifyProbe{networkErr: true, networkReason: fmt.Sprintf("HTTP %d", code)}
	}

	acctLabel := "narwhal-account"
	var raw map[string]any
	if json.Unmarshal(body, &raw) == nil {
		extractFrom := func(m map[string]any) string {
			for _, k := range []string{"email", "username", "name", "nickname"} {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
			if idVal, ok := m["id"]; ok && idVal != nil {
				switch tv := idVal.(type) {
				case float64:
					return fmt.Sprintf("narwhal#%d", int64(tv))
				case string:
					if strings.TrimSpace(tv) != "" {
						return "narwhal#" + strings.TrimSpace(tv)
					}
				}
			}
			return ""
		}
		if dataMap, ok := raw["data"].(map[string]any); ok {
			if userMap, ok := dataMap["user"].(map[string]any); ok {
				if lbl := extractFrom(userMap); lbl != "" {
					acctLabel = lbl
				}
			}
			if acctLabel == "narwhal-account" {
				if lbl := extractFrom(dataMap); lbl != "" {
					acctLabel = lbl
				}
			}
		}
		if acctLabel == "narwhal-account" {
			if lbl := extractFrom(raw); lbl != "" {
				acctLabel = lbl
			}
		}
	}

	return connectorVerifyProbe{
		accountLabel: acctLabel,
		scopes:       []string{"vps:list", "nat:ports", "billing:read"},
		scopeChecks: []ConnectorScopeCheck{
			{
				Scope:    "user:me",
				Label:    "/user/me",
				LabelEn:  "/user/me",
				Endpoint: "GET /user/me",
				OK:       true,
				Required: true,
				Detail:   "独角鲸云 API Key 验通有效",
				DetailEn: "Narwhal Cloud API Key verified",
			},
		},
	}
}

// agentInitStatusPortBridge adapts SettingsService to agent.InitStatusPort without circular imports.
type agentInitStatusPortBridge struct {
	deps *Deps
}

func (b agentInitStatusPortBridge) GetSetupInboxStatus(ctx context.Context) (any, error) {
	if b.deps == nil || b.deps.Settings == nil {
		return nil, errors.New("settings service unavailable")
	}
	return b.deps.Settings.buildSetupInboxStatus(ctx), nil
}

// --- Option A: Per-Item Reusable Setup Sessions ---

func (s *SettingsService) resolveSetupWizardSnapshot(
	ctx context.Context,
	targetKind, targetID string,
) (*SetupInboxItem, *SetupProbePanelStatus, string, string, error) {
	cfg := s.deps.Config.Get()
	now := time.Now().UTC()

	if targetKind == "probe_panel" {
		panel := s.buildSetupProbePanelStatus(ctx, cfg)
		return nil, &panel, "探针监控面板", "Probe Panel", nil
	}

	existing, hasExisting := s.deps.Config.GetConnector(targetID)
	spec, hasSpec := config.FindBuiltinConnectorSpec(targetID)
	var specPtr *config.BuiltinConnectorSpec
	isBuiltin := false
	if hasSpec {
		specCopy := spec
		specPtr = &specCopy
		isBuiltin = true
	} else if hasExisting {
		if fam, ok := config.MatchBuiltinConnectorFamily(existing.ID, existing.BaseURL); ok {
			famCopy := fam
			specPtr = &famCopy
		}
	}
	if !hasSpec && !hasExisting {
		return nil, nil, "", "", fmt.Errorf("%w: unknown setup connector %q", ErrInvalidInput, targetID)
	}

	item := s.buildInboxItem(ctx, now, specPtr, existing, hasExisting, isBuiltin)
	nameZh := item.Name
	if nameZh == "" {
		nameZh = item.ID
	}
	nameEn := item.NameEn
	if nameEn == "" {
		nameEn = nameZh
	}
	return &item, nil, nameZh, nameEn, nil
}

func (d *Deps) openOrResumeSetupSession(ctx context.Context, in OpenSetupSessionInput) (OpenSetupSessionResult, error) {
	if d == nil || d.Store == nil || d.Agent == nil || d.Settings == nil || d.Config == nil {
		return OpenSetupSessionResult{}, errors.New("setup session dependencies unavailable")
	}
	d.Settings.setupMu.Lock()
	defer d.Settings.setupMu.Unlock()

	targetKind := strings.ToLower(strings.TrimSpace(in.TargetKind))
	if targetKind == "" {
		targetKind = "connector"
	}
	switch targetKind {
	case "connector", "probe_panel":
	default:
		return OpenSetupSessionResult{}, fmt.Errorf("%w: unsupported targetKind %q", ErrInvalidInput, in.TargetKind)
	}

	targetID := strings.ToLower(strings.TrimSpace(in.TargetID))
	if targetKind == "probe_panel" {
		if targetID == "" {
			targetID = "probe_panel"
		}
	} else if targetID == "" {
		return OpenSetupSessionResult{}, fmt.Errorf("%w: targetId is required for connector setup", ErrInvalidInput)
	}

	item, probePanel, nameZh, nameEn, err := d.Settings.resolveSetupWizardSnapshot(ctx, targetKind, targetID)
	if err != nil {
		return OpenSetupSessionResult{}, err
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	switch mode {
	case "setup", "rotate", "migrate":
	case "":
		if targetKind == "probe_panel" {
			if probePanel != nil && probePanel.Configured {
				mode = "migrate"
			} else {
				mode = "setup"
			}
		} else if item != nil && item.Status != "unconfigured" {
			mode = "rotate"
		} else {
			mode = "setup"
		}
	default:
		mode = "setup"
	}

	loc := strings.TrimSpace(in.Locale)
	if loc == "" && d.I18n != nil {
		loc = d.I18n.ResolveEffectiveUILocale(d.Config.Get().UI.Locale, "zh-CN")
	}
	isZh := strings.HasPrefix(strings.ToLower(loc), "zh")

	setupKey := fmt.Sprintf("setup:%s:%s", targetKind, targetID)
	title := fmt.Sprintf("[Setup] %s", nameEn)
	if isZh {
		title = fmt.Sprintf("[配置] %s", nameZh)
	}

	card := SetupWizardCardPayload{
		TargetKind: targetKind,
		TargetID:   targetID,
		Mode:       mode,
		Status:     "active",
		Item:       item,
		ProbePanel: probePanel,
	}
	greeting := formatSetupSessionGreeting(targetKind, nameZh, nameEn, mode, isZh)

	existingSess, found, err := d.Store.FindActiveSetupSessionByKey(ctx, setupKey)
	if err != nil {
		return OpenSetupSessionResult{}, err
	}

	if !found {
		dto, cerr := d.Agent.CreateSession(ctx, agent.CreateSessionInput{
			Title:    title,
			Category: store.CategorySetup,
			SetupKey: setupKey,
		})
		if cerr != nil {
			return OpenSetupSessionResult{}, cerr
		}
		if err := d.appendSetupWizardMessage(ctx, dto.ID, card, greeting); err != nil {
			return OpenSetupSessionResult{}, err
		}
		detail, gerr := d.Agent.GetSession(ctx, dto.ID)
		if gerr != nil {
			return OpenSetupSessionResult{}, gerr
		}
		d.Emit("agent:session_updated", agent.SessionUpdatedEvent{
			SessionID: detail.Session.ID,
			Title:     detail.Session.Title,
			UpdatedAt: detail.Session.UpdatedAt,
			Source:    "agent",
		})
		return OpenSetupSessionResult{
			SessionID: detail.Session.ID,
			Created:   true,
			Resumed:   false,
			SetupKey:  setupKey,
			Session:   detail,
		}, nil
	}

	// Resume existing session with Option A idempotency:
	// If the latest message already carries an active setup_wizard_card for the exact same
	// (targetKind, targetId, mode), refresh its snapshot in place without appending duplicates!
	msgs, merr := d.Store.ListChatMessages(ctx, existingSess.ID, true)
	if merr != nil {
		return OpenSetupSessionResult{}, merr
	}
	if len(msgs) > 0 {
		lastMsg := msgs[len(msgs)-1]
		if updated, matched := refreshMatchingActiveWizardCard(lastMsg, card); matched {
			_ = d.Store.UpdateChatMessage(ctx, d.Vault, updated)
			detail, gerr := d.Agent.GetSession(ctx, existingSess.ID)
			if gerr != nil {
				return OpenSetupSessionResult{}, gerr
			}
			d.Emit("agent:session_updated", agent.SessionUpdatedEvent{
				SessionID: detail.Session.ID,
				Title:     detail.Session.Title,
				UpdatedAt: detail.Session.UpdatedAt,
				Source:    "agent",
			})
			return OpenSetupSessionResult{
				SessionID: detail.Session.ID,
				Created:   false,
				Resumed:   true,
				SetupKey:  setupKey,
				Session:   detail,
			}, nil
		}
		// Supersede any older active setup_wizard_card before appending a fresh one.
		d.markActiveWizardCardsStatus(ctx, msgs, "superseded", "", "", "", nil)
	}

	if err := d.appendSetupWizardMessage(ctx, existingSess.ID, card, greeting); err != nil {
		return OpenSetupSessionResult{}, err
	}
	detail, gerr := d.Agent.GetSession(ctx, existingSess.ID)
	if gerr != nil {
		return OpenSetupSessionResult{}, gerr
	}
	d.Emit("agent:session_updated", agent.SessionUpdatedEvent{
		SessionID: detail.Session.ID,
		Title:     detail.Session.Title,
		UpdatedAt: detail.Session.UpdatedAt,
		Source:    "agent",
	})
	return OpenSetupSessionResult{
		SessionID: detail.Session.ID,
		Created:   false,
		Resumed:   true,
		SetupKey:  setupKey,
		Session:   detail,
	}, nil
}

func formatSetupSessionGreeting(targetKind, nameZh, nameEn, mode string, isZh bool) string {
	if targetKind == "probe_panel" {
		if isZh {
			if mode == "migrate" {
				return "已打开 **探针监控面板** 迁移向导（先在新目标部署并验通，再切换指向）。请从下方卡片选择 Cloudflare Workers 或达标公网主机，也可以直接在下方对话框提问。"
			}
			return "已打开 **探针监控面板** 部署向导（强制遵守公网 IP + ≥512MB 内存 + ≥1.5GB 盘护栏，自动排除 NAT 与低配小鸡）。请从下方卡片选择目标，或直接在此追问。"
		}
		if mode == "migrate" {
			return "Opened the **Probe Panel** migration wizard (deploy and verify target first before switching). Choose Cloudflare Workers or an eligible public-IP host below, or ask a question here."
		}
		return "Opened the **Probe Panel** deployment wizard (enforces public IP + >=512MB RAM + >=1.5GB free disk). Pick a target below or ask a question here."
	}
	if isZh {
		if mode == "rotate" {
			return fmt.Sprintf("已打开 **%s** 安全更换密钥向导。请直接将新密钥粘贴到下方本地加密卡片中（先在内存验通，失败绝不覆盖原旧密钥），如需排查权限或步骤可直接在此追问。", nameZh)
		}
		return fmt.Sprintf("已打开 **%s** 配置向导（接口地址、端点清单与 Playbook 已预设完毕）。按下方步骤获取密钥并粘贴到加密输入栏即可，切勿在普通聊天文本中直接发送明文密钥。", nameZh)
	}
	if mode == "rotate" {
		return fmt.Sprintf("Opened the **%s** key rotation wizard. Paste the new key into the local encrypted card below (verified in memory before writing; previous key stays intact on failure), or ask questions here.", nameEn)
	}
	return fmt.Sprintf("Opened the **%s** setup wizard (endpoints and Playbook Skill are pre-loaded). Follow the steps below and paste your API key into the local encrypted card — never send plaintext keys in regular chat text.", nameEn)
}

func (d *Deps) appendSetupWizardMessage(ctx context.Context, sessionID string, card SetupWizardCardPayload, greeting string) error {
	parts := []agent.UIMessagePart{
		{
			Type:       "tool-result",
			ToolCallID: "setup_wiz_" + uuid.NewString()[:8],
			ToolName:   "setup_wizard_card",
			Status:     "ok",
			Result:     card,
			ReadOnly:   true,
		},
		{
			Type: "text",
			Text: greeting,
		},
	}
	scrubbed := parts
	if d.Vault != nil {
		if sc, ok := d.Vault.ScrubAny(parts).([]agent.UIMessagePart); ok {
			scrubbed = sc
		}
	}
	b, err := json.Marshal(scrubbed)
	if err != nil {
		return err
	}
	_, err = d.Store.AppendChatMessage(ctx, d.Vault, store.ChatMessageRecord{
		SessionID: sessionID,
		Role:      "assistant",
		PartsJSON: string(b),
		PlainText: greeting,
	})
	return err
}

func refreshMatchingActiveWizardCard(msg store.ChatMessageRecord, fresh SetupWizardCardPayload) (store.ChatMessageRecord, bool) {
	if msg.Role != "assistant" || strings.TrimSpace(msg.PartsJSON) == "" {
		return msg, false
	}
	var parts []agent.UIMessagePart
	if json.Unmarshal([]byte(msg.PartsJSON), &parts) != nil {
		return msg, false
	}
	matched := false
	for i := range parts {
		if parts[i].Type != "tool-result" || parts[i].ToolName != "setup_wizard_card" {
			continue
		}
		raw, err := json.Marshal(parts[i].Result)
		if err != nil {
			continue
		}
		var cur SetupWizardCardPayload
		if json.Unmarshal(raw, &cur) != nil {
			continue
		}
		if cur.Status == "active" &&
			strings.EqualFold(cur.TargetKind, fresh.TargetKind) &&
			strings.EqualFold(cur.TargetID, fresh.TargetID) &&
			strings.EqualFold(cur.Mode, fresh.Mode) {
			cur.Item = fresh.Item
			cur.ProbePanel = fresh.ProbePanel
			parts[i].Result = cur
			matched = true
		}
	}
	if !matched {
		return msg, false
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return msg, false
	}
	msg.PartsJSON = string(b)
	return msg, true
}

func (d *Deps) markActiveWizardCardsStatus(
	ctx context.Context,
	msgs []store.ChatMessageRecord,
	newStatus, outcome, summaryZh, summaryEn string,
	updatedItem *SetupInboxItem,
) {
	nowStr := time.Now().UTC().Format(time.RFC3339)
	for _, msg := range msgs {
		if msg.Role != "assistant" || strings.TrimSpace(msg.PartsJSON) == "" {
			continue
		}
		var parts []agent.UIMessagePart
		if json.Unmarshal([]byte(msg.PartsJSON), &parts) != nil {
			continue
		}
		changed := false
		for i := range parts {
			if parts[i].Type != "tool-result" || parts[i].ToolName != "setup_wizard_card" {
				continue
			}
			raw, err := json.Marshal(parts[i].Result)
			if err != nil {
				continue
			}
			var cur SetupWizardCardPayload
			if json.Unmarshal(raw, &cur) != nil {
				continue
			}
			if cur.Status != "active" {
				continue
			}
			cur.Status = newStatus
			if outcome != "" {
				cur.Outcome = outcome
			}
			if summaryZh != "" {
				cur.Summary = summaryZh
			}
			if summaryEn != "" {
				cur.SummaryEn = summaryEn
			}
			if newStatus == "completed" || newStatus == "cleared" {
				cur.CompletedAt = nowStr
			}
			if updatedItem != nil {
				cur.Item = updatedItem
			}
			parts[i].Result = cur
			changed = true
		}
		if changed {
			if b, err := json.Marshal(parts); err == nil {
				msg.PartsJSON = string(b)
				_ = d.Store.UpdateChatMessage(ctx, d.Vault, msg)
			}
		}
	}
}

func (s *SettingsService) recordSetupSessionVerifyAudit(
	ctx context.Context,
	sessionID string,
	origTargetID string,
	saved config.ConnectorConfig,
	outcome, msgZh, msgEn string,
	inbox SetupInboxStatus,
) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return
	}
	sess, err := s.deps.Store.GetChatSession(ctx, sessionID)
	if err != nil {
		return
	}
	var updatedItem *SetupInboxItem
	for i := range inbox.Items {
		if strings.EqualFold(inbox.Items[i].ID, saved.ID) || strings.EqualFold(inbox.Items[i].ID, origTargetID) {
			cp := inbox.Items[i]
			updatedItem = &cp
			if strings.EqualFold(inbox.Items[i].ID, saved.ID) {
				break
			}
		}
	}

	if msgs, merr := s.deps.Store.ListChatMessages(ctx, sess.ID, true); merr == nil {
		s.deps.markActiveWizardCardsStatus(ctx, msgs, "completed", outcome, msgZh, msgEn, updatedItem)
	}

	loc := "zh-CN"
	if s.deps.I18n != nil && s.deps.Config != nil {
		loc = s.deps.I18n.ResolveEffectiveUILocale(s.deps.Config.Get().UI.Locale, "zh-CN")
	}
	isZh := strings.HasPrefix(strings.ToLower(loc), "zh")
	acctPart := ""
	if strings.TrimSpace(saved.AccountLabel) != "" {
		if isZh {
			acctPart = fmt.Sprintf("，账号：%s", saved.AccountLabel)
		} else {
			acctPart = fmt.Sprintf(", account: %s", saved.AccountLabel)
		}
	}
	var note string
	if isZh {
		note = fmt.Sprintf("已完成 **%s** (`%s`) 密钥验通并原子写入本地 Vault（Key v%d%s，结果：`%s`）。%s",
			saved.Name, saved.ID, saved.KeyVersion, acctPart, outcome, msgZh)
	} else {
		note = fmt.Sprintf("Verified and saved **%s** (`%s`) to local Vault (Key v%d%s, outcome: `%s`). %s",
			saved.Name, saved.ID, saved.KeyVersion, acctPart, outcome, msgEn)
	}
	if s.deps.Vault != nil {
		note = s.deps.Vault.ScrubText(note)
	}
	parts := []agent.UIMessagePart{{Type: "text", Text: note}}
	b, _ := json.Marshal(parts)
	_, _ = s.deps.Store.AppendChatMessage(ctx, s.deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(b),
		PlainText: note,
	})
	if refreshed, rerr := s.deps.Store.GetChatSession(ctx, sess.ID); rerr == nil {
		sess = refreshed
	}
	s.deps.Emit("agent:session_updated", agent.SessionUpdatedEvent{
		SessionID: sess.ID,
		Title:     sess.Title,
		UpdatedAt: sess.UpdatedAt,
		Source:    "agent",
	})
}

func (s *SettingsService) recordSetupSessionClearAudit(
	ctx context.Context,
	sessionID string,
	connectorID string,
	inbox SetupInboxStatus,
) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return
	}
	sess, err := s.deps.Store.GetChatSession(ctx, sessionID)
	if err != nil {
		return
	}
	var updatedItem *SetupInboxItem
	for i := range inbox.Items {
		if strings.EqualFold(inbox.Items[i].ID, connectorID) {
			cp := inbox.Items[i]
			updatedItem = &cp
			break
		}
	}
	summaryZh := "已清除本地 Vault 中的连接器密钥，既有主机、节点池与本机代理未受影响。"
	summaryEn := "Cleared connector key from local Vault; existing hosts, proxy nodes, and local proxy were untouched."
	if msgs, merr := s.deps.Store.ListChatMessages(ctx, sess.ID, true); merr == nil {
		s.deps.markActiveWizardCardsStatus(ctx, msgs, "cleared", "cleared", summaryZh, summaryEn, updatedItem)
	}

	loc := "zh-CN"
	if s.deps.I18n != nil && s.deps.Config != nil {
		loc = s.deps.I18n.ResolveEffectiveUILocale(s.deps.Config.Get().UI.Locale, "zh-CN")
	}
	isZh := strings.HasPrefix(strings.ToLower(loc), "zh")
	note := fmt.Sprintf("Cleared `%s` key from local Vault (`unconfigured`). Existing hosts, proxy nodes, and local proxy were untouched.", connectorID)
	if isZh {
		note = fmt.Sprintf("已清除 `%s` 的本地 Vault 密钥（已退回待配置状态）。原有主机、节点与运行中的本机代理未受任何影响。", connectorID)
	}
	parts := []agent.UIMessagePart{{Type: "text", Text: note}}
	b, _ := json.Marshal(parts)
	_, _ = s.deps.Store.AppendChatMessage(ctx, s.deps.Vault, store.ChatMessageRecord{
		SessionID: sess.ID,
		Role:      "assistant",
		PartsJSON: string(b),
		PlainText: note,
	})
	if refreshed, rerr := s.deps.Store.GetChatSession(ctx, sess.ID); rerr == nil {
		sess = refreshed
	}
	s.deps.Emit("agent:session_updated", agent.SessionUpdatedEvent{
		SessionID: sess.ID,
		Title:     sess.Title,
		UpdatedAt: sess.UpdatedAt,
		Source:    "agent",
	})
}
