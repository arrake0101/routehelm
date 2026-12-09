package probe

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"

	"sort"
	"strings"
	"time"

	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

const (
	VaultRefCFSMAPISecret   = "vault://probe/cfsm_api_secret"
	VaultRefCFSMAppPassword = "vault://probe/cfsm_app_password"
	VaultRefCFDeployToken   = "vault://probe/cf_deploy_token"

	defaultCFSMWorkerName  = "cf-server-monitor"
	defaultCFSMD1Name      = "server-monitor-db"
	cfsmUpstreamTarballURL = "https://github.com/huilang-me/CF-Server-Monitor/archive/refs/heads/main.tar.gz"
	cfTokenTemplateName    = "RouteHelm-CF-Server-Monitor-Deploy"
	maxCFSMTarballBytes    = 64 << 20 // 64 MiB safety cap
	cfsmOnlineThreshold    = 5 * time.Minute
)

// CloudflareTokenPermission describes a single permission item shown in the Feishu-style pre-filled review UI.
type CloudflareTokenPermission struct {
	Key      string `json:"key"`
	Type     string `json:"type"` // "edit" | "read"
	LabelZh  string `json:"labelZh"`
	LabelEn  string `json:"labelEn"`
	ReasonZh string `json:"reasonZh"`
	ReasonEn string `json:"reasonEn"`
}

// CloudflareTokenTemplate carries the pre-filled Cloudflare Dashboard API Token creation URL and transparent scope list.
type CloudflareTokenTemplate struct {
	URL                 string                      `json:"url"`
	Name                string                      `json:"name"`
	IncludeCustomDomain bool                        `json:"includeCustomDomain"`
	Permissions         []CloudflareTokenPermission `json:"permissions"`
}

// CloudflareAccountInfo summarizes a Cloudflare account accessible by a verified token.
type CloudflareAccountInfo struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	WorkersSubdomain string `json:"workersSubdomain,omitempty"`
}

// CloudflareZoneInfo summarizes a Cloudflare DNS zone accessible by a verified token.
type CloudflareZoneInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// VerifyCloudflareTokenResult reports live Cloudflare token verification, accounts, workers.dev subdomains, and zones.
type VerifyCloudflareTokenResult struct {
	Valid               bool                    `json:"valid"`
	Status              string                  `json:"status"`
	Accounts            []CloudflareAccountInfo `json:"accounts"`
	Zones               []CloudflareZoneInfo    `json:"zones"`
	HasCustomDomainPerm bool                    `json:"hasCustomDomainPerm"`
	Error               string                  `json:"error,omitempty"`
}

// DeployCFServerMonitorRequest configures automated one-click upstream huilang-me/CF-Server-Monitor deployment.
type DeployCFServerMonitorRequest struct {
	APIToken        string `json:"apiToken,omitempty"`
	TokenSecretRef  string `json:"tokenSecretRef,omitempty"`
	AccountID       string `json:"accountId,omitempty"`
	WorkerName      string `json:"workerName,omitempty"`
	CustomDomain    string `json:"customDomain,omitempty"`
	APISecret       string `json:"apiSecret,omitempty"`
	APISecretRef    string `json:"apiSecretRef,omitempty"`
	KeepDeployToken bool   `json:"keepDeployToken,omitempty"`
	ThemeURL        string `json:"themeUrl,omitempty"`
}

// DeployCFServerMonitorResult summarizes a completed upstream CF-Server-Monitor Cloudflare deployment.
type DeployCFServerMonitorResult struct {
	OK                   bool            `json:"ok"`
	PanelURL             string          `json:"panelUrl"`
	WorkersDevURL        string          `json:"workersDevUrl,omitempty"`
	WorkerName           string          `json:"workerName"`
	AccountID            string          `json:"accountId"`
	D1DatabaseID         string          `json:"d1DatabaseId"`
	APISecretRef         string          `json:"apiSecretRef"`
	DeployTokenRef       string          `json:"deployTokenRef,omitempty"`
	CustomDomainBound    bool            `json:"customDomainBound"`
	CustomDomainWarning  string          `json:"customDomainWarning,omitempty"`
	AutoDiscoveryEnabled bool            `json:"autoDiscoveryEnabled"`
	HealthOK             bool            `json:"healthOk"`
	AppliedThemeURL      string          `json:"appliedThemeUrl,omitempty"`
	Message              string          `json:"message"`
	Status               *ProbeHubStatus `json:"status,omitempty"`
}

// ConnectCFServerMonitorRequest connects RouteHelm to an existing upstream CF-Server-Monitor panel.
type ConnectCFServerMonitorRequest struct {
	PanelURL       string `json:"panelUrl"`
	APISecret      string `json:"apiSecret,omitempty"`
	APISecretRef   string `json:"apiSecretRef,omitempty"`
	AppPassword    string `json:"appPassword,omitempty"`
	AppPasswordRef string `json:"appPasswordRef,omitempty"`
}

// ConnectCFServerMonitorResult reports verification & connection outcome for an existing CF-Server-Monitor panel.
type ConnectCFServerMonitorResult struct {
	OK           bool            `json:"ok"`
	PanelURL     string          `json:"panelUrl"`
	APISecretRef string          `json:"apiSecretRef,omitempty"`
	LatencyMs    int64           `json:"latencyMs"`
	ServerCount  int             `json:"serverCount"`
	OnlineCount  int             `json:"onlineCount"`
	AuthMode     string          `json:"authMode"` // "public" | "app_password" | "admin_jwt"
	Message      string          `json:"message"`
	Status       *ProbeHubStatus `json:"status,omitempty"`
}

// ClearDeployCFTokenResult summarizes removal of temporary Cloudflare deployment tokens from Vault & settings.
type ClearDeployCFTokenResult struct {
	OK           bool   `json:"ok"`
	ClearedCount int    `json:"clearedCount"`
	Message      string `json:"message"`
}

// CFPanelServerDTO represents a live server entry fetched from CF-Server-Monitor enriched with RouteHelm host binding.
type CFPanelServerDTO struct {
	ServerID      string        `json:"serverId"`
	Name          string        `json:"name"`
	IP            string        `json:"ip,omitempty"`
	OS            string        `json:"os,omitempty"`
	Arch          string        `json:"arch,omitempty"`
	AgentVersion  string        `json:"agentVersion,omitempty"`
	Online        bool          `json:"online"`
	CPUPct        float64       `json:"cpuPct"`
	MemPct        float64       `json:"memPct"`
	MemUsedMB     int64         `json:"memUsedMb"`
	MemTotalMB    int64         `json:"memTotalMb"`
	DiskUsedPct   float64       `json:"diskUsedPct"`
	NetInSpeed    int64         `json:"netInSpeed"`
	NetOutSpeed   int64         `json:"netOutSpeed"`
	LastUpdated   string        `json:"lastUpdated,omitempty"`
	BoundHostID   string        `json:"boundHostId,omitempty"`
	BoundHostName string        `json:"boundHostName,omitempty"`
	UptimeSec     int64         `json:"uptimeSec,omitempty"`
	MonthRxBytes  int64         `json:"monthRxBytes,omitempty"`
	MonthTxBytes  int64         `json:"monthTxBytes,omitempty"`
	LossPct       float64       `json:"lossPct,omitempty"`
	CarrierRTTMs  *CarrierRTTMs `json:"carrierRttMs,omitempty"`
	Region        string        `json:"region,omitempty"`
	Provider      string        `json:"provider,omitempty"`
	Tags          []string      `json:"tags,omitempty"`
	NodeCount     int           `json:"nodeCount,omitempty"`
	CPUCores      int           `json:"cpuCores,omitempty"`
	DiskTotalGB   float64       `json:"diskTotalGb,omitempty"`
	DiskUsedGB    float64       `json:"diskUsedGb,omitempty"`
}

// GetCloudflareTokenTemplate returns the Feishu-style pre-filled Cloudflare API Token creation URL and
// human-readable permission list. Users review every scoped permission directly in Cloudflare Dashboard.
func GetCloudflareTokenTemplate(includeCustomDomain bool) CloudflareTokenTemplate {
	perms := []CloudflareTokenPermission{
		{
			Key:      "workers_scripts",
			Type:     "edit",
			LabelZh:  "Workers 脚本：编辑",
			LabelEn:  "Workers Scripts: Edit",
			ReasonZh: "部署与更新 CF-Server-Monitor Worker 及实时 WebSocket Durable Object",
			ReasonEn: "Deploy and update CF-Server-Monitor Worker and live WebSocket Durable Object",
		},
		{
			Key:      "d1",
			Type:     "edit",
			LabelZh:  "D1 数据库：编辑",
			LabelEn:  "D1 Database: Edit",
			ReasonZh: "自动创建并绑定 server-monitor-db 监控存储数据库",
			ReasonEn: "Create and bind the server-monitor-db monitoring D1 database",
		},
		{
			Key:      "workers_routes",
			Type:     "edit",
			LabelZh:  "Workers 路由：编辑",
			LabelEn:  "Workers Routes: Edit",
			ReasonZh: "配置 Worker 访问路由与自定义域名映射",
			ReasonEn: "Configure Worker routing and custom domain bindings",
		},
		{
			Key:      "account_settings",
			Type:     "read",
			LabelZh:  "账户设置：只读",
			LabelEn:  "Account Settings: Read",
			ReasonZh: "读取 Cloudflare Account ID 与默认 *.workers.dev 子域",
			ReasonEn: "Read Cloudflare Account ID and default *.workers.dev subdomain",
		},
	}
	if includeCustomDomain {
		perms = append(perms,
			CloudflareTokenPermission{
				Key:      "zone",
				Type:     "read",
				LabelZh:  "域名区域 (Zone)：只读",
				LabelEn:  "Zone: Read",
				ReasonZh: "列出名下 Cloudflare 托管域名以校验自定义域名归属",
				ReasonEn: "List Cloudflare-managed zones to verify custom domain ownership",
			},
			CloudflareTokenPermission{
				Key:      "dns",
				Type:     "edit",
				LabelZh:  "DNS 记录：编辑",
				LabelEn:  "DNS: Edit",
				ReasonZh: "自动检查冲突并为 Workers Custom Domain 配置安全 HTTPS 记录",
				ReasonEn: "Check for DNS collisions and bind Workers Custom Domain HTTPS routing",
			},
		)
	}

	type rawKey struct {
		Key  string `json:"key"`
		Type string `json:"type"`
	}
	rawKeys := make([]rawKey, 0, len(perms))
	for _, p := range perms {
		rawKeys = append(rawKeys, rawKey{Key: p.Key, Type: p.Type})
	}
	keysJSON, _ := json.Marshal(rawKeys)

	q := url.Values{}
	q.Set("permissionGroupKeys", string(keysJSON))
	q.Set("accountId", "*")
	if includeCustomDomain {
		q.Set("zoneId", "all")
	}
	q.Set("name", cfTokenTemplateName)

	return CloudflareTokenTemplate{
		URL:                 "https://dash.cloudflare.com/profile/api-tokens?" + q.Encode(),
		Name:                cfTokenTemplateName,
		IncludeCustomDomain: includeCustomDomain,
		Permissions:         perms,
	}
}

// GenerateCFSMHexSecret creates a 32-char lowercase hex API_SECRET (zero URL/shell-special chars like %).
func GenerateCFSMHexSecret() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate CFSM API secret: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func resolveTokenOrRef(ctx context.Context, v *vault.Vault, rawOrRef string) (string, error) {
	trimmed := strings.TrimSpace(rawOrRef)
	if trimmed == "" {
		return "", nil
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "vault://") {
		if !vault.IsValidVaultRef(trimmed) || !vault.HasScopePrefix(trimmed, vault.ScopeProbe, vault.ScopeConnector) {
			return "", fmt.Errorf("%w: secret handle must use vault://probe/ or vault://connector/ scope", ErrInvalidProbeInput)
		}
		if v == nil {
			return "", errors.New("vault unavailable to resolve secret handle")
		}
		p, _, err := v.Resolve(ctx, trimmed)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(p.Secret), nil
	}
	return trimmed, nil
}

func unmarshalCFResult(raw []byte, dst any) error {
	var env struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if !env.Success && len(env.Errors) > 0 {
		return fmt.Errorf("cloudflare API error %d: %s", env.Errors[0].Code, env.Errors[0].Message)
	}
	if len(env.Result) == 0 || string(env.Result) == "null" {
		return nil
	}
	return json.Unmarshal(env.Result, dst)
}

// VerifyCloudflareToken verifies a transient (or Vault-referenced) Cloudflare API Token against
// /user/tokens/verify, /accounts, /accounts/{id}/workers/subdomain, and optional /zones.
func VerifyCloudflareToken(ctx context.Context, deps *HubDeployDeps, rawTokenOrRef string) (VerifyCloudflareTokenResult, error) {
	out := VerifyCloudflareTokenResult{
		Accounts: []CloudflareAccountInfo{},
		Zones:    []CloudflareZoneInfo{},
	}
	var v *vault.Vault
	if deps != nil {
		v = deps.Vault
	}
	token, err := resolveTokenOrRef(ctx, v, rawTokenOrRef)
	if err != nil {
		out.Error = scrubCFSMVerifyErr(v, err.Error(), "")
		return out, nil
	}
	defer func() { token = "" }()
	if token == "" {
		out.Error = "Cloudflare API Token is required"
		return out, nil
	}

	apiBase := deps.cfAPIBase()
	if _, verr := netsec.ValidatePublicURL(apiBase, allowLoopbackProbeHub()); verr != nil {
		out.Error = verr.Error()
		return out, nil
	}
	client := deps.httpClient()

	// 1. Verify token status (/user/tokens/verify; fall back cleanly to /accounts if token lacks User Read)
	var verifyData struct {
		Status string `json:"status"`
	}
	verifyRaw, verifyErr := cfAPIRequest(ctx, client, http.MethodGet, apiBase+"/user/tokens/verify", token, "", nil, v)
	if verifyErr == nil {
		if uerr := unmarshalCFResult(verifyRaw, &verifyData); uerr == nil {
			out.Status = strings.TrimSpace(verifyData.Status)
			if strings.EqualFold(out.Status, "active") {
				out.Valid = true
			}
		}
	}

	// 2. List accounts accessible by this token
	accRaw, accErr := cfAPIRequest(ctx, client, http.MethodGet, apiBase+"/accounts?per_page=50", token, "", nil, v)
	if accErr != nil {
		if !out.Valid {
			out.Status = "invalid"
			out.Error = scrubCFSMVerifyErr(v, accErr.Error(), token)
			return out, nil
		}
	} else {
		var accList []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if unmarshalCFResult(accRaw, &accList) == nil {
			for _, a := range accList {
				info := CloudflareAccountInfo{
					ID:   strings.TrimSpace(a.ID),
					Name: strings.TrimSpace(a.Name),
				}
				if info.ID == "" {
					continue
				}
				// Best-effort workers.dev subdomain lookup
				subURL := fmt.Sprintf("%s/accounts/%s/workers/subdomain", apiBase, url.PathEscape(info.ID))
				if subRaw, serr := cfAPIRequest(ctx, client, http.MethodGet, subURL, token, "", nil, v); serr == nil {
					var subObj struct {
						Subdomain string `json:"subdomain"`
					}
					if unmarshalCFResult(subRaw, &subObj) == nil {
						info.WorkersSubdomain = strings.TrimSpace(subObj.Subdomain)
					}
				}
				out.Accounts = append(out.Accounts, info)
			}
			if len(out.Accounts) > 0 && !out.Valid {
				out.Valid = true
				out.Status = "active"
			}
		}
	}

	if !out.Valid {
		if out.Status == "" {
			out.Status = "invalid"
		}
		if out.Error == "" && verifyErr != nil {
			out.Error = scrubCFSMVerifyErr(v, verifyErr.Error(), token)
		}
		return out, nil
	}

	// 3. Optional zones list (determines custom domain capability)
	if zRaw, zErr := cfAPIRequest(ctx, client, http.MethodGet, apiBase+"/zones?per_page=50&status=active", token, "", nil, v); zErr == nil {
		var zList []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Status string `json:"status"`
		}
		if unmarshalCFResult(zRaw, &zList) == nil {
			for _, z := range zList {
				if strings.TrimSpace(z.ID) == "" || strings.TrimSpace(z.Name) == "" {
					continue
				}
				out.Zones = append(out.Zones, CloudflareZoneInfo{
					ID:     strings.TrimSpace(z.ID),
					Name:   strings.TrimSpace(z.Name),
					Status: strings.TrimSpace(z.Status),
				})
			}
			if len(out.Zones) > 0 {
				out.HasCustomDomainPerm = true
			}
		}
	}

	return out, nil
}

// DeployCFServerMonitor downloads & builds official upstream huilang-me/CF-Server-Monitor inside
// <cacheDir>/cfsm-deploy/, creates/reuses D1 `server-monitor-db`, deploys via `npx wrangler deploy --keep-vars`,
// pushes API_SECRET over stdin (`wrangler secret put API_SECRET`), enables Auto-Discovery, seals API_SECRET
// into Vault (`vault://probe/cfsm_api_secret`), and persists settings.ProbeHub.
func DeployCFServerMonitor(
	ctx context.Context,
	deps *HubDeployDeps,
	cacheDir string,
	req DeployCFServerMonitorRequest,
) (DeployCFServerMonitorResult, error) {
	if deps == nil || deps.Config == nil || deps.Vault == nil {
		return DeployCFServerMonitorResult{}, errors.New("probe hub dependencies unavailable")
	}

	logStep := func(level, msg string) {
		if deps.LogFn != nil {
			deps.LogFn("probe", level, "probe.cfsm_deploy", deps.Vault.ScrubText(msg), nil)
		}
	}

	// 1. Check Node.js / npm / npx toolchain
	for _, tool := range []string{"node", "npm", "npx"} {
		if _, err := exec.LookPath(tool); err != nil {
			return DeployCFServerMonitorResult{}, fmt.Errorf("%s is required to build & deploy CF-Server-Monitor (please install Node.js 20+): %w", tool, err)
		}
	}

	// 2. Resolve transient or Vault-referenced Cloudflare deploy token
	curCfg := deps.Config.Get().ProbeHub
	rawTokSource := strings.TrimSpace(req.APIToken)
	if rawTokSource == "" {
		rawTokSource = strings.TrimSpace(req.TokenSecretRef)
	}
	if rawTokSource == "" {
		rawTokSource = strings.TrimSpace(curCfg.CFTokenSecretRef)
	}
	cfToken, err := resolveTokenOrRef(ctx, deps.Vault, rawTokSource)
	if err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("resolve Cloudflare API token: %w", err)
	}
	defer func() { cfToken = "" }()
	if cfToken == "" {
		return DeployCFServerMonitorResult{}, fmt.Errorf("%w: Cloudflare API token is required", ErrInvalidProbeInput)
	}

	// 3. Verify token, discover account & workers.dev subdomain & zones
	logStep("info", "Verifying Cloudflare API token and discovering account / zones...")
	verified, err := VerifyCloudflareToken(ctx, deps, cfToken)
	if err != nil {
		return DeployCFServerMonitorResult{}, err
	}
	if !verified.Valid {
		return DeployCFServerMonitorResult{}, fmt.Errorf("Cloudflare API token invalid (%s): %s", verified.Status, verified.Error)
	}
	if len(verified.Accounts) == 0 {
		return DeployCFServerMonitorResult{}, errors.New("Cloudflare token has no accessible accounts (Account Settings: Read required)")
	}

	accountID := strings.TrimSpace(req.AccountID)
	workersSubdomain := ""
	if accountID == "" {
		accountID = verified.Accounts[0].ID
		workersSubdomain = verified.Accounts[0].WorkersSubdomain
	} else {
		for _, a := range verified.Accounts {
			if a.ID == accountID {
				workersSubdomain = a.WorkersSubdomain
				break
			}
		}
	}

	workerName := strings.ToLower(strings.TrimSpace(req.WorkerName))
	if workerName == "" {
		workerName = defaultCFSMWorkerName
	}
	if !reCFWorkerSlug.MatchString(workerName) {
		return DeployCFServerMonitorResult{}, fmt.Errorf("%w: invalid workerName %q", ErrInvalidProbeInput, workerName)
	}

	// 4. Evaluate optional Custom Domain safety (zone ownership + non-colliding DNS check)
	cleanCustomDomain := sanitizeCustomDomainHost(req.CustomDomain)
	bindCustomDomain := false
	customDomainWarn := ""
	if cleanCustomDomain != "" {
		if err := netsec.ValidatePublicHost(cleanCustomDomain, false); err != nil {
			return DeployCFServerMonitorResult{}, fmt.Errorf("%w: invalid customDomain %q: %v", ErrInvalidProbeInput, cleanCustomDomain, err)
		}
		matchedZone := matchZoneForHost(verified.Zones, cleanCustomDomain)
		if !verified.HasCustomDomainPerm || matchedZone == nil {
			customDomainWarn = fmt.Sprintf("Cloudflare token lacks Zone/DNS access for %s; deployed to workers.dev instead", cleanCustomDomain)
		} else {
			collision, cerr := checkCustomDomainDNSCollision(ctx, deps, cfToken, matchedZone.ID, cleanCustomDomain)
			if cerr != nil {
				customDomainWarn = fmt.Sprintf("Could not inspect DNS records for %s (%s); deployed to workers.dev instead", cleanCustomDomain, scrubCFSMVerifyErr(deps.Vault, cerr.Error(), cfToken))
			} else if collision != "" {
				customDomainWarn = fmt.Sprintf("Existing DNS record collision on %s (%s); deployed to workers.dev to avoid overwriting existing record", cleanCustomDomain, collision)
			} else {
				bindCustomDomain = true
			}
		}
	}

	// 5. Create or reuse D1 database `server-monitor-db`
	logStep("info", fmt.Sprintf("Ensuring Cloudflare D1 database %q exists...", defaultCFSMD1Name))
	d1ID, err := ensureCFSMD1Database(ctx, deps, cfToken, accountID, defaultCFSMD1Name)
	if err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("ensure D1 database: %w", err)
	}

	// 6. Fetch & extract upstream huilang-me/CF-Server-Monitor source into <cacheDir>/cfsm-deploy/
	baseCache := strings.TrimSpace(cacheDir)
	if baseCache == "" {
		baseCache = filepath.Join(os.TempDir(), "routehelm-cache")
	}
	workDir := filepath.Join(baseCache, "cfsm-deploy")
	repoDir := filepath.Join(workDir, "repo")
	logStep("info", "Downloading official huilang-me/CF-Server-Monitor release source...")
	if err := fetchAndExtractCFSMRepo(ctx, deps.httpClient(), repoDir); err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("fetch upstream CF-Server-Monitor source: %w", err)
	}

	// 7. Patch wrangler.toml with workerName, D1 database_id, and optional custom_domain route
	tomlPath := filepath.Join(repoDir, "wrangler.toml")
	if err := patchCFSMWranglerToml(tomlPath, workerName, defaultCFSMD1Name, d1ID, cleanCustomDomain, bindCustomDomain); err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("patch wrangler.toml: %w", err)
	}

	// 8. Build frontend assets (`npm install` + `npm run build:frontend`)
	//    Route npm/npx cache inside workDir (on user's local cache drive) so an unrelated full drive never breaks deploy.
	npmCacheDir := filepath.Join(workDir, "npm-cache")
	_ = os.MkdirAll(npmCacheDir, 0o755)
	npmEnv := []string{
		"npm_config_cache=" + npmCacheDir,
		"NPM_CONFIG_CACHE=" + npmCacheDir,
	}
	logStep("info", "Installing dependencies and building CF-Server-Monitor frontend...")
	if out, err := runScrubbedCmd(ctx, repoDir, npmEnv, "", deps.Vault, []string{cfToken}, "npm", "install", "--no-audit", "--no-fund"); err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("npm install failed: %v (%s)", err, trimDeployTail(out, 400))
	}
	if out, err := runScrubbedCmd(ctx, repoDir, npmEnv, "", deps.Vault, []string{cfToken}, "npm", "run", "build:frontend"); err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("npm run build:frontend failed: %v (%s)", err, trimDeployTail(out, 400))
	}

	// 9. Deploy Worker + D1 + Durable Objects (`wrangler deploy --keep-vars`)
	//    Disable Wrangler telemetry (`WRANGLER_SEND_METRICS=false`) and invoke local wrangler.js directly
	//    via `node` when installed in node_modules to avoid Windows npx.cmd wrapper / exit-handle hangs.
	cfEnv := append([]string{
		"CLOUDFLARE_API_TOKEN=" + cfToken,
		"CLOUDFLARE_ACCOUNT_ID=" + accountID,
		"CI=true",
		"WRANGLER_SEND_METRICS=false",
	}, npmEnv...)
	wranglerCmd, wranglerBaseArgs := resolveWranglerInvocation(repoDir)
	logStep("info", fmt.Sprintf("Deploying Worker %q to Cloudflare (customDomain=%v)...", workerName, bindCustomDomain))
	deployOut, err := runScrubbedCmd(ctx, repoDir, cfEnv, "", deps.Vault, []string{cfToken}, wranglerCmd, append(append([]string(nil), wranglerBaseArgs...), "deploy", "--keep-vars")...)
	if err != nil {
		// If custom_domain route binding failed due to missing DNS Edit scope, gracefully retry without custom domain!
		if bindCustomDomain && isWranglerCustomDomainPermErr(deployOut) {
			bindCustomDomain = false
			customDomainWarn = fmt.Sprintf("Custom domain %s binding rejected by Cloudflare permissions; fell back to workers.dev", cleanCustomDomain)
			_ = patchCFSMWranglerToml(tomlPath, workerName, defaultCFSMD1Name, d1ID, "", false)
			deployOut, err = runScrubbedCmd(ctx, repoDir, cfEnv, "", deps.Vault, []string{cfToken}, wranglerCmd, append(append([]string(nil), wranglerBaseArgs...), "deploy", "--keep-vars")...)
		}
		if err != nil {
			return DeployCFServerMonitorResult{}, fmt.Errorf("wrangler deploy failed: %v (%s)", err, trimDeployTail(deployOut, 500))
		}
	}

	// Extract deployed *.workers.dev URL from wrangler output or account subdomain
	workersDevURL := extractWorkersDevURL(deployOut)
	if workersDevURL == "" && workersSubdomain != "" {
		workersDevURL = fmt.Sprintf("https://%s.%s.workers.dev", workerName, workersSubdomain)
	}
	panelURL := workersDevURL
	if bindCustomDomain && cleanCustomDomain != "" {
		panelURL = "https://" + cleanCustomDomain
	}
	if panelURL == "" {
		return DeployCFServerMonitorResult{}, errors.New("wrangler deploy succeeded but could not determine deployed Worker URL")
	}

	// 10. Generate (or resolve) strong 32-char hex API_SECRET and push via stdin (`wrangler secret put API_SECRET`)
	rawAPISecret := strings.TrimSpace(req.APISecret)
	if rawAPISecret == "" {
		rawAPISecret = strings.TrimSpace(req.APISecretRef)
	}
	apiSecret, err := resolveTokenOrRef(ctx, deps.Vault, rawAPISecret)
	if err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("resolve apiSecret: %w", err)
	}
	if apiSecret == "" {
		apiSecret, err = GenerateCFSMHexSecret()
		if err != nil {
			return DeployCFServerMonitorResult{}, err
		}
	}
	defer func() { apiSecret = "" }()

	logStep("info", "Pushing encrypted API_SECRET to Cloudflare Worker via stdin...")
	if secretOut, serr := runScrubbedCmd(ctx, repoDir, cfEnv, apiSecret+"\n", deps.Vault, []string{cfToken, apiSecret}, wranglerCmd, append(append([]string(nil), wranglerBaseArgs...), "secret", "put", "API_SECRET")...); serr != nil {
		// Guard against Windows post-upload exit-handle linger when Wrangler already confirmed upload success.
		if !strings.Contains(secretOut, "Success! Uploaded secret API_SECRET") {
			return DeployCFServerMonitorResult{}, fmt.Errorf("wrangler secret put API_SECRET failed: %v (%s)", serr, trimDeployTail(secretOut, 400))
		}
	}

	// 11. Wait for live /api/servers HTTP 200, run best-effort /updateDatabase, and enable Auto-Discovery
	logStep("info", fmt.Sprintf("Verifying live panel %s and enabling Auto-Discovery...", panelURL))
	healthOK, activePanelURL := waitForCFSMDeployReady(ctx, deps.httpClient(), panelURL, workersDevURL)
	if activePanelURL != "" && activePanelURL != panelURL {
		// Custom domain TLS still propagating: still save custom domain if bound, but bootstrap admin API via activePanelURL
	}
	bootstrapURL := activePanelURL
	if bootstrapURL == "" {
		bootstrapURL = panelURL
	}
	autoDiscEnabled := false
	appliedThemeURL := ""
	targetThemeURL := strings.TrimSpace(req.ThemeURL)
	if targetThemeURL == "" {
		targetThemeURL = strings.TrimSpace(curCfg.DefaultThemeURL)
	}
	if targetThemeURL != "" {
		if normalized, verr := validateCFSMThemeURL(targetThemeURL); verr == nil {
			targetThemeURL = normalized
		} else {
			logStep("warn", fmt.Sprintf("Skipping invalid deploy themeUrl: %v", verr))
			targetThemeURL = ""
		}
	}
	if healthOK {
		autoDiscEnabled = enableCFSMAutoDiscovery(ctx, deps.httpClient(), bootstrapURL, apiSecret)
		if targetThemeURL != "" {
			if aerr := applyCFSMThemeOnPanel(ctx, deps.httpClient(), bootstrapURL, apiSecret, targetThemeURL, "", nil); aerr != nil {
				logStep("warn", fmt.Sprintf("Panel deployed, but applying theme %s failed: %s", targetThemeURL, scrubCFSMVerifyErr(deps.Vault, aerr.Error(), apiSecret)))
			} else {
				appliedThemeURL = targetThemeURL
			}
		}
	}

	// 12. Seal API_SECRET into DPAPI Vault (`vault://probe/cfsm_api_secret`); least-privilege deploy token handling
	if _, err := deps.Vault.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CF-Server-Monitor API_SECRET", vault.KindProbeSecret, "", vault.SecretPayload{
		Secret: apiSecret,
	}); err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("seal API_SECRET into Vault: %w", err)
	}

	deployTokenRef := ""
	if req.KeepDeployToken {
		if _, err := deps.Vault.StoreWithRef(ctx, VaultRefCFDeployToken, "Cloudflare Deploy API Token (Temporary)", vault.KindAPIKey, "", vault.SecretPayload{
			Secret: cfToken,
		}); err != nil {
			return DeployCFServerMonitorResult{}, fmt.Errorf("seal deploy token into Vault: %w", err)
		}
		deployTokenRef = VaultRefCFDeployToken
	}

	nextCfg := curCfg
	nextCfg.Mode = "cloudflare"
	nextCfg.Endpoint = panelURL
	nextCfg.APISecretRef = VaultRefCFSMAPISecret
	nextCfg.D1DatabaseID = d1ID
	nextCfg.CFAccountID = accountID
	nextCfg.CFWorkerName = workerName
	nextCfg.CFWorkerURL = workersDevURL
	if bindCustomDomain {
		nextCfg.CFCustomDomain = cleanCustomDomain
	} else {
		nextCfg.CFCustomDomain = ""
	}
	if req.KeepDeployToken {
		nextCfg.CFTokenSecretRef = deployTokenRef
	} else {
		nextCfg.CFTokenSecretRef = ""
	}

	if _, _, err := deps.Config.UpdateProbeHubWithRev(nextCfg); err != nil {
		return DeployCFServerMonitorResult{}, fmt.Errorf("persist ProbeHub settings: %w", err)
	}

	msg := fmt.Sprintf("CF-Server-Monitor deployed to %s (D1: %s)", panelURL, d1ID)
	if bindCustomDomain {
		msg = fmt.Sprintf("CF-Server-Monitor deployed and bound to %s (D1: %s)", panelURL, d1ID)
	}
	if healthOK {
		doOK, doReason := checkCFSMDOHealth(ctx, deps.httpClient(), bootstrapURL)
		if doOK {
			msg += " (WebSocket Durable Object ready)"
		} else if doReason != "" {
			logStep("warn", fmt.Sprintf("Durable Object /__do/health not ready (%s); falling back to 5s HTTP polling", doReason))
			msg += fmt.Sprintf(" (warning: WebSocket Durable Object not ready: %s)", doReason)
		}
	}
	logStep("info", msg)

	return DeployCFServerMonitorResult{
		OK:                   true,
		PanelURL:             panelURL,
		WorkersDevURL:        workersDevURL,
		WorkerName:           workerName,
		AccountID:            accountID,
		D1DatabaseID:         d1ID,
		APISecretRef:         VaultRefCFSMAPISecret,
		DeployTokenRef:       deployTokenRef,
		CustomDomainBound:    bindCustomDomain,
		CustomDomainWarning:  customDomainWarn,
		AutoDiscoveryEnabled: autoDiscEnabled,
		HealthOK:             healthOK,
		AppliedThemeURL:      appliedThemeURL,
		Message:              msg,
	}, nil
}

// ConnectCFServerMonitor verifies connectivity to an existing upstream CF-Server-Monitor panel,
// seals API_SECRET (and optional App Password) into Vault, and persists settings.ProbeHub.
func ConnectCFServerMonitor(ctx context.Context, deps *HubDeployDeps, req ConnectCFServerMonitorRequest) (ConnectCFServerMonitorResult, error) {
	res, _, _, _, err := connectCFServerMonitorWithServers(ctx, deps, req)
	return res, err
}

func connectCFServerMonitorWithServers(
	ctx context.Context,
	deps *HubDeployDeps,
	req ConnectCFServerMonitorRequest,
) (ConnectCFServerMonitorResult, []CFPanelServerDTO, string, string, error) {
	if deps == nil || deps.Config == nil || deps.Vault == nil {
		return ConnectCFServerMonitorResult{}, nil, "", "", errors.New("probe hub dependencies unavailable")
	}
	rawURL := strings.TrimSpace(req.PanelURL)
	if rawURL == "" {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("%w: panelUrl is required", ErrInvalidProbeInput)
	}
	cleanURL := normalizeCFSMPanelBaseURL(normalizeEndpointBase(rawURL))
	if cleanURL == "" {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("%w: invalid panelUrl %q", ErrInvalidProbeInput, rawURL)
	}
	if _, err := netsec.ValidatePublicURL(cleanURL+"/api/servers", allowLoopbackProbeHub()); err != nil {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("panelUrl blocked by SSRF policy: %w", err)
	}

	rawAPISecret := strings.TrimSpace(req.APISecret)
	if rawAPISecret == "" {
		rawAPISecret = strings.TrimSpace(req.APISecretRef)
	}
	apiSecret, err := resolveTokenOrRef(ctx, deps.Vault, rawAPISecret)
	if err != nil {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("resolve apiSecret: %w", err)
	}
	defer func() { apiSecret = "" }()

	rawAppPass := strings.TrimSpace(req.AppPassword)
	if rawAppPass == "" {
		rawAppPass = strings.TrimSpace(req.AppPasswordRef)
	}
	appPassword, err := resolveTokenOrRef(ctx, deps.Vault, rawAppPass)
	if err != nil {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("resolve appPassword: %w", err)
	}
	defer func() { appPassword = "" }()

	start := time.Now()
	servers, authMode, jwtTok, ferr := fetchCFSMServersLive(ctx, deps.httpClient(), cleanURL, apiSecret, appPassword)
	latMs := time.Since(start).Milliseconds()
	if ferr != nil {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("connect CF-Server-Monitor %s failed: %s", RedactEndpointForDisplay(cleanURL), scrubCFSMVerifyErr(deps.Vault, ferr.Error(), apiSecret))
	}

	curCfg := deps.Config.Get().ProbeHub
	nextCfg := curCfg
	nextCfg.Mode = "cfsm"
	nextCfg.Endpoint = cleanURL
	if strings.Contains(strings.ToLower(cleanURL), ".workers.dev") {
		nextCfg.CFWorkerURL = cleanURL
	}

	apiSecretRef := strings.TrimSpace(curCfg.APISecretRef)
	if apiSecret != "" {
		if _, serr := deps.Vault.StoreWithRef(ctx, VaultRefCFSMAPISecret, "CF-Server-Monitor API_SECRET", vault.KindProbeSecret, "", vault.SecretPayload{
			Secret: apiSecret,
		}); serr != nil {
			return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("seal API_SECRET into Vault: %w", serr)
		}
		apiSecretRef = VaultRefCFSMAPISecret
		nextCfg.APISecretRef = apiSecretRef
	}
	if appPassword != "" {
		if _, serr := deps.Vault.StoreWithRef(ctx, VaultRefCFSMAppPassword, "CF-Server-Monitor App Password", vault.KindProbeSecret, "", vault.SecretPayload{
			Secret: appPassword,
		}); serr != nil {
			return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("seal App Password into Vault: %w", serr)
		}
		nextCfg.AppPasswordRef = VaultRefCFSMAppPassword
	}

	if _, _, err := deps.Config.UpdateProbeHubWithRev(nextCfg); err != nil {
		return ConnectCFServerMonitorResult{}, nil, "", "", fmt.Errorf("persist ProbeHub settings: %w", err)
	}

	online := 0
	for _, s := range servers {
		if s.Online {
			online++
		}
	}
	return ConnectCFServerMonitorResult{
		OK:           true,
		PanelURL:     cleanURL,
		APISecretRef: apiSecretRef,
		LatencyMs:    latMs,
		ServerCount:  len(servers),
		OnlineCount:  online,
		AuthMode:     authMode,
		Message:      fmt.Sprintf("Connected to CF-Server-Monitor (%dms, %d/%d servers online, auth=%s)", latMs, online, len(servers), authMode),
	}, servers, authMode, jwtTok, nil
}

// ClearDeployCFToken deletes stored temporary Cloudflare deployment tokens from settings and Vault
// so daily monitoring retains ONLY CF-Server-Monitor API_SECRET (least-privilege hygiene).
func ClearDeployCFToken(ctx context.Context, deps *HubDeployDeps) (ClearDeployCFTokenResult, error) {
	if deps == nil || deps.Config == nil || deps.Vault == nil {
		return ClearDeployCFTokenResult{}, errors.New("probe hub dependencies unavailable")
	}
	curCfg := deps.Config.Get().ProbeHub
	oldRef := strings.TrimSpace(curCfg.CFTokenSecretRef)
	refsToDelete := map[string]struct{}{
		VaultRefCFDeployToken: {},
	}
	if oldRef != "" {
		refsToDelete[oldRef] = struct{}{}
		nextCfg := curCfg
		nextCfg.CFTokenSecretRef = ""
		if _, _, err := deps.Config.UpdateProbeHubWithRev(nextCfg); err != nil {
			return ClearDeployCFTokenResult{}, fmt.Errorf("clear cfTokenSecretRef from settings: %w", err)
		}
	}

	cleared := 0
	for ref := range refsToDelete {
		if err := deps.Vault.Delete(ctx, ref); err == nil {
			cleared++
		}
	}
	return ClearDeployCFTokenResult{
		OK:           true,
		ClearedCount: cleared,
		Message:      fmt.Sprintf("Cleared %d temporary Cloudflare deploy token(s) from Vault", cleared),
	}, nil
}

// ListPanelServers fetches live servers from the connected CF-Server-Monitor panel and enriches each
// with matched RouteHelm host bindings.
func ListPanelServers(ctx context.Context, deps *HubDeployDeps) ([]CFPanelServerDTO, error) {
	if deps == nil || deps.Config == nil {
		return []CFPanelServerDTO{}, errors.New("probe hub dependencies unavailable")
	}
	cfg := deps.Config.Get().ProbeHub
	_, endpoint := ResolveActiveHub(cfg)
	if endpoint == "" {
		return []CFPanelServerDTO{}, ErrProbeHubDisabled
	}
	apiSecret, _ := resolveTokenOrRef(ctx, deps.Vault, cfg.APISecretRef)
	defer func() { apiSecret = "" }()
	appPass, _ := resolveTokenOrRef(ctx, deps.Vault, cfg.AppPasswordRef)
	defer func() { appPass = "" }()

	servers, _, _, err := fetchCFSMServersLive(ctx, deps.httpClient(), endpoint, apiSecret, appPass)
	if err != nil {
		return []CFPanelServerDTO{}, fmt.Errorf("list panel servers: %s", scrubCFSMVerifyErr(deps.Vault, err.Error(), apiSecret))
	}

	var hosts []store.HostRecord
	nodeCountByHost := map[string]int{}
	if deps.Store != nil {
		hosts, _ = deps.Store.ListHosts(ctx)
		if nodes, nerr := deps.Store.ListProxyNodes(ctx); nerr == nil {
			for _, n := range nodes {
				if hid := strings.TrimSpace(n.HostID); hid != "" {
					nodeCountByHost[hid]++
				}
			}
		}
	}
	for i := range servers {
		if matched := matchRouteHelmHostForCFSM(hosts, servers[i].ServerID, servers[i].Name, servers[i].IP); matched != nil {
			servers[i].BoundHostID = matched.ID
			servers[i].BoundHostName = matched.Name
			if servers[i].Provider == "" {
				servers[i].Provider = strings.TrimSpace(matched.Provider)
			}
			if servers[i].Region == "" {
				servers[i].Region = strings.TrimSpace(matched.Region)
			}
			servers[i].NodeCount = nodeCountByHost[matched.ID]
			servers[i].Tags = mergeCleanPanelTags(servers[i].Tags, parseHostTagsJSON(matched.TagsJSON))
		}
	}
	return servers, nil
}

// --- Internal CF-Server-Monitor Live Fetch & Deploy Helpers ---

type cfsmLiveServer struct {
	DTO         CFPanelServerDTO
	PingHistory []TelemetrySparkPoint
	Raw         map[string]any
}

func cloneAnyValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneAnyMap(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, it := range tv {
			cp[i] = cloneAnyValue(it)
		}
		return cp
	default:
		return v
	}
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func fetchCFSMServersLive(
	ctx context.Context,
	hc *http.Client,
	baseURL string,
	apiSecret string,
	appPassword string,
) ([]CFPanelServerDTO, string, string, error) {
	items, authMode, jwtTok, err := fetchCFSMServersLiveDetailed(ctx, hc, baseURL, apiSecret, appPassword)
	if err != nil {
		return nil, "", "", err
	}
	out := make([]CFPanelServerDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.DTO)
	}
	return out, authMode, jwtTok, nil
}

func fetchCFSMServersLiveDetailed(
	ctx context.Context,
	hc *http.Client,
	baseURL string,
	apiSecret string,
	appPassword string,
) ([]cfsmLiveServer, string, string, error) {
	items, authMode, jwtTok, _, err := fetchCFSMServersLiveDetailedWithAuthHint(ctx, hc, baseURL, apiSecret, appPassword, "", "")
	return items, authMode, jwtTok, err
}

func fetchCFSMServersLiveDetailedWithAuthHint(
	ctx context.Context,
	hc *http.Client,
	baseURL string,
	apiSecret string,
	appPassword string,
	authModeHint string,
	cachedJWT string,
) ([]cfsmLiveServer, string, string, bool, error) {
	out, _, authMode, jwtTok, authInvalidated, err := fetchCFSMServersLiveFullWithAuthHint(
		ctx, hc, baseURL, apiSecret, appPassword, authModeHint, cachedJWT,
	)
	return out, authMode, jwtTok, authInvalidated, err
}

func fetchCFSMServersLiveFullWithAuthHint(
	ctx context.Context,
	hc *http.Client,
	baseURL string,
	apiSecret string,
	appPassword string,
	authModeHint string,
	cachedJWT string,
) ([]cfsmLiveServer, map[string]any, string, string, bool, error) {
	cleanBase := normalizeCFSMPanelBaseURL(baseURL)
	if _, err := netsec.ValidatePublicURL(cleanBase+"/api/servers", allowLoopbackProbeHub()); err != nil {
		return nil, nil, "", "", false, err
	}

	doGetServers := func(authMode, jwtTok string) ([]byte, int, error) {
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, cleanBase+"/api/servers", nil)
		if err != nil {
			return nil, 0, err
		}
		httpReq.Header.Set("Accept", "application/json")
		switch authMode {
		case "admin_jwt":
			httpReq.Header.Set("Authorization", "Bearer "+jwtTok)
		case "app_password":
			httpReq.Header.Set("X-App-Password", appPassword)
		}
		resp, err := hc.Do(httpReq)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxCFSMMonitorBodyBytes))
		return body, resp.StatusCode, rerr
	}

	authMode := "public"
	var jwtTok string
	var body []byte
	var status int
	var err error
	authInvalidated := false

	if appPassword != "" {
		authMode = "app_password"
		body, status, err = doGetServers("app_password", "")
	} else if authModeHint == "admin_jwt" && strings.TrimSpace(cachedJWT) != "" {
		authMode = "admin_jwt"
		jwtTok = strings.TrimSpace(cachedJWT)
		body, status, err = doGetServers("admin_jwt", jwtTok)
		if err == nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
			authInvalidated = true
			jwtTok = ""
		}
	} else {
		body, status, err = doGetServers("public", "")
	}
	if err != nil {
		return nil, nil, "", "", authInvalidated, err
	}

	if (status == http.StatusUnauthorized || (authInvalidated && status == http.StatusForbidden)) && apiSecret != "" {
		tok, lerr := loginCFSMAdminJWT(ctx, hc, cleanBase, apiSecret)
		if lerr != nil {
			return nil, nil, "", "", true, fmt.Errorf("panel requires auth and admin login failed: %w", lerr)
		}
		jwtTok = tok
		authMode = "admin_jwt"
		body, status, err = doGetServers("admin_jwt", jwtTok)
		if err != nil {
			return nil, nil, "", "", authInvalidated, err
		}
	}
	if status < 200 || status >= 300 {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			authInvalidated = true
		}
		return nil, nil, "", "", authInvalidated, fmt.Errorf("/api/servers returned HTTP %d", status)
	}

	var parsed any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, nil, "", "", authInvalidated, fmt.Errorf("invalid JSON from /api/servers: %w", err)
	}
	var sysConfig map[string]any
	if rootMap, ok := parsed.(map[string]any); ok {
		if sc, ok2 := rootMap["sysConfig"].(map[string]any); ok2 {
			sysConfig = cloneAnyMap(sc)
		}
	}
	rawList := extractCFSMServerList(parsed)
	out := make([]cfsmLiveServer, 0, len(rawList))
	for _, item := range rawList {
		out = append(out, cfsmLiveServer{
			DTO:         cfsmMapToPanelServerDTO(item),
			PingHistory: extractCFSMPingHistorySparkline(item),
			Raw:         cloneAnyMap(item),
		})
	}
	return out, sysConfig, authMode, jwtTok, authInvalidated, nil
}

// extractCFSMPingHistorySparkline maps upstream CF-Server-Monitor's native `ping[]` array
// (`[{ts, ct, cu, cm, ...}]`) into second-precision TelemetrySparkPoints. Entries where all
// probe channels are false/missing (e.g. ping targets disabled) are omitted so live CPU/Rx
// sparklines aren't diluted by empty zero-valued points.
func extractCFSMPingHistorySparkline(item map[string]any) []TelemetrySparkPoint {
	rawPing, ok := item["ping"].([]any)
	if !ok || len(rawPing) == 0 {
		return nil
	}
	pts := make([]TelemetrySparkPoint, 0, len(rawPing))
	for _, entry := range rawPing {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		ts := parseFlexibleCFSMTime(firstNonNil(m["ts"], m["timestamp"]))
		if ts.IsZero() {
			continue
		}
		ct, okCT := cfsmFloat(firstNonNil(m["ct"], m["ping_ct"]))
		cu, okCU := cfsmFloat(firstNonNil(m["cu"], m["ping_cu"]))
		cm, okCM := cfsmFloat(firstNonNil(m["cm"], m["ping_cm"]))
		ctMs := 0
		cuMs := 0
		cmMs := 0
		if okCT && ct > 0 {
			ctMs = int(math.Round(ct))
		}
		if okCU && cu > 0 {
			cuMs = int(math.Round(cu))
		}
		if okCM && cm > 0 {
			cmMs = int(math.Round(cm))
		}
		if ctMs == 0 && cuMs == 0 && cmMs == 0 {
			continue
		}
		pts = append(pts, TelemetrySparkPoint{
			TS: ts.UTC().Truncate(time.Second).Format(time.RFC3339),
			CT: ctMs,
			CU: cuMs,
			CM: cmMs,
		})
	}
	return pts
}

func checkCFSMDOHealth(ctx context.Context, hc *http.Client, baseURL string) (bool, string) {
	cleanBase := normalizeCFSMPanelBaseURL(baseURL)
	if cleanBase == "" {
		return false, "invalid panel URL"
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, cleanBase+"/__do/health", nil)
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return false, err.Error()
	}
	var parsed struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return false, fmt.Sprintf("HTTP %d (non-JSON /__do/health)", resp.StatusCode)
	}
	if parsed.OK {
		return true, ""
	}
	if strings.TrimSpace(parsed.Reason) != "" {
		return false, strings.TrimSpace(parsed.Reason)
	}
	return false, fmt.Sprintf("HTTP %d (ok=false)", resp.StatusCode)
}

const (
	maxCFSMHistoryBodyBytes = 2 << 20 // 2 MiB safety cap
	maxCFSMHistoryPoints    = 120
)

func fetchCFSMServerHistoryRaw(
	ctx context.Context,
	hc *http.Client,
	cleanBase string,
	serverID string,
	hours float64,
	apiSecret string,
	appPass string,
	jwtTok string,
) ([]map[string]any, error) {
	sid := strings.TrimSpace(serverID)
	if cleanBase == "" || sid == "" {
		return nil, nil
	}
	if hours <= 0 {
		hours = 24
	}
	histURL := fmt.Sprintf("%s/api/history/all?id=%s&hours=%g", strings.TrimRight(cleanBase, "/"), url.QueryEscape(sid), hours)
	if _, err := netsec.ValidatePublicURL(histURL, allowLoopbackProbeHub()); err != nil {
		return nil, err
	}

	doFetch := func(tok string) ([]byte, int, error) {
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, histURL, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Accept", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		} else if appPass != "" {
			req.Header.Set("X-App-Password", appPass)
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxCFSMHistoryBodyBytes))
		return body, resp.StatusCode, rerr
	}

	body, status, err := doFetch(jwtTok)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized && jwtTok == "" && apiSecret != "" {
		if tok, lerr := loginCFSMAdminJWT(ctx, hc, cleanBase, apiSecret); lerr == nil && tok != "" {
			body, status, err = doFetch(tok)
			if err != nil {
				return nil, err
			}
		}
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("/api/history/all returned HTTP %d", status)
	}

	var rawItems []map[string]any
	if err := json.Unmarshal(body, &rawItems); err != nil {
		var env struct {
			Data []map[string]any `json:"data"`
		}
		if err2 := json.Unmarshal(body, &env); err2 != nil {
			return nil, err
		}
		rawItems = env.Data
	}
	return rawItems, nil
}

func fetchCFSMServerHistory(
	ctx context.Context,
	hc *http.Client,
	cleanBase string,
	serverID string,
	apiSecret string,
	appPass string,
	jwtTok string,
) ([]TelemetrySparkPoint, error) {
	rawItems, err := fetchCFSMServerHistoryRaw(ctx, hc, cleanBase, serverID, 0.5, apiSecret, appPass, jwtTok)
	if err != nil || len(rawItems) == 0 {
		return nil, err
	}

	byTS := make(map[string]TelemetrySparkPoint, len(rawItems))
	for _, row := range rawItems {
		ts := parseFlexibleCFSMTime(firstNonNil(row["timestamp"], row["ts"]))
		if ts.IsZero() {
			continue
		}
		pt := TelemetrySparkPoint{
			TS: ts.UTC().Truncate(time.Second).Format(time.RFC3339),
		}
		hasAny := false
		if v, ok := cfsmFloat(firstNonNil(row["cpu"], row["cpuPct"], row["cpu_usage"])); ok {
			rounded := math.Round(v*10) / 10
			pt.CPUPct = &rounded
			hasAny = true
		}
		if v, ok := cfsmFloat(firstNonNil(row["net_in_speed"], row["netRxBps"])); ok && v >= 0 {
			iv := int64(math.Round(v))
			pt.RxBps = &iv
			hasAny = true
		}
		if v, ok := cfsmFloat(firstNonNil(row["net_out_speed"], row["netTxBps"])); ok && v >= 0 {
			iv := int64(math.Round(v))
			pt.TxBps = &iv
			hasAny = true
		}
		if v, ok := cfsmFloat(row["ping_ct"]); ok && v > 0 {
			pt.CT = int(math.Round(v))
			hasAny = true
		}
		if v, ok := cfsmFloat(row["ping_cu"]); ok && v > 0 {
			pt.CU = int(math.Round(v))
			hasAny = true
		}
		if v, ok := cfsmFloat(row["ping_cm"]); ok && v > 0 {
			pt.CM = int(math.Round(v))
			hasAny = true
		}
		if hasAny {
			byTS[pt.TS] = pt
		}
	}
	if len(byTS) == 0 {
		return nil, nil
	}

	keys := make([]string, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > maxCFSMHistoryPoints {
		keys = keys[len(keys)-maxCFSMHistoryPoints:]
	}
	out := make([]TelemetrySparkPoint, 0, len(keys))
	for _, k := range keys {
		out = append(out, byTS[k])
	}
	return out, nil
}

func cfsmMapToPanelServerDTO(item map[string]any) CFPanelServerDTO {
	sid := firstCFSMString(item, "id", "server_id", "serverId")
	name := firstCFSMString(item, "name", "hostname", "host_name", "label")
	ip := firstCFSMString(item, "ip", "ipv4", "public_ip", "publicIp")
	if ip == "0" || ip == "1" {
		ip = ""
	}
	osName := firstCFSMString(item, "os")
	arch := firstCFSMString(item, "arch")
	agentVer := firstCFSMString(item, "agent_version", "agentVersion")
	cpuPct, memPct := extractCFSMMetrics(item)

	ramUsed, _ := cfsmFloat(firstNonNil(item["ram_used"], item["ramUsed"], item["mem_used"], item["memUsed"]))
	ramTotal, _ := cfsmFloat(firstNonNil(item["ram_total"], item["ramTotal"], item["mem_total"], item["memTotal"]))
	diskUsed, _ := cfsmFloat(firstNonNil(item["disk_used"], item["diskUsed"]))
	diskTotal, _ := cfsmFloat(firstNonNil(item["disk_total"], item["diskTotal"]))
	diskPct := 0.0
	if diskTotal > 0 {
		diskPct = math.Round((diskUsed*100.0/diskTotal)*10) / 10
	}
	diskUsedGB := 0.0
	diskTotalGB := 0.0
	if diskTotal > 0 {
		// Upstream cf-probe reports disk_used / disk_total in MB.
		diskUsedGB = math.Round((diskUsed/1024.0)*100) / 100
		diskTotalGB = math.Round((diskTotal/1024.0)*100) / 100
	}
	netIn, _ := cfsmFloat(firstNonNil(item["net_in_speed"], item["netInSpeed"], item["netRxBps"]))
	netOut, _ := cfsmFloat(firstNonNil(item["net_out_speed"], item["netOutSpeed"], item["netTxBps"]))
	monthRx, _ := cfsmFloat(firstNonNil(item["net_rx_monthly"], item["monthRxBytes"]))
	monthTx, _ := cfsmFloat(firstNonNil(item["net_tx_monthly"], item["monthTxBytes"]))
	cpuCoresF, _ := cfsmFloat(firstNonNil(item["cpu_cores"], item["cpuCores"]))

	var uptimeSec int64
	if upF, ok := cfsmFloat(item["uptime"]); ok && upF > 0 {
		uptimeSec = int64(math.Round(upF))
	} else if bt, ok := cfsmFloat(item["boot_time"]); ok && bt > 1e9 {
		bootSec := int64(bt)
		if bt > 1e12 {
			bootSec = int64(bt / 1000)
		}
		if up := time.Now().Unix() - bootSec; up > 0 {
			uptimeSec = up
		}
	}

	var carrier *CarrierRTTMs
	pingCT, okCT := cfsmFloat(item["ping_ct"])
	pingCU, okCU := cfsmFloat(item["ping_cu"])
	pingCM, okCM := cfsmFloat(item["ping_cm"])
	if (okCT && pingCT > 0) || (okCU && pingCU > 0) || (okCM && pingCM > 0) {
		c := &CarrierRTTMs{}
		if okCT && pingCT > 0 {
			c.CT = int(math.Round(pingCT))
		}
		if okCU && pingCU > 0 {
			c.CU = int(math.Round(pingCU))
		}
		if okCM && pingCM > 0 {
			c.CM = int(math.Round(pingCM))
		}
		carrier = c
	}

	lossPct := 0.0
	lossSum := 0.0
	lossCount := 0
	for _, lk := range []string{"loss_ct", "loss_cu", "loss_cm"} {
		if lv, ok := cfsmFloat(item[lk]); ok && lv >= 0 {
			lossSum += lv
			lossCount++
		}
	}
	if lossCount > 0 {
		lossPct = math.Round((lossSum/float64(lossCount))*10) / 10
	}

	region := strings.TrimSpace(firstCFSMString(item, "region", "country", "location"))
	var panelTags []string
	if rawTags := strings.TrimSpace(firstCFSMString(item, "tags")); rawTags != "" {
		for _, part := range strings.Split(rawTags, ",") {
			if t := strings.TrimSpace(part); t != "" {
				panelTags = append(panelTags, t)
			}
		}
	}

	var ts time.Time
	if rawLU, hasLU := item["last_updated"]; hasLU {
		ts = parseFlexibleCFSMTime(rawLU)
	} else {
		ts = extractNodeTimestamp(item)
	}
	onlineFlag, hasOnlineFlag := extractCFSMOnlineFlag(item)
	online := false
	if hasOnlineFlag {
		online = onlineFlag
	} else if !ts.IsZero() && time.Since(ts) <= cfsmOnlineThreshold {
		online = true
	}
	lastUpd := ""
	if !ts.IsZero() {
		lastUpd = ts.UTC().Format(time.RFC3339)
	}

	return CFPanelServerDTO{
		ServerID:     sid,
		Name:         name,
		IP:           ip,
		OS:           osName,
		Arch:         arch,
		AgentVersion: agentVer,
		Online:       online,
		CPUPct:       cpuPct,
		MemPct:       memPct,
		MemUsedMB:    int64(math.Round(ramUsed)),
		MemTotalMB:   int64(math.Round(ramTotal)),
		DiskUsedPct:  diskPct,
		NetInSpeed:   int64(math.Round(netIn)),
		NetOutSpeed:  int64(math.Round(netOut)),
		LastUpdated:  lastUpd,
		UptimeSec:    uptimeSec,
		MonthRxBytes: int64(math.Round(monthRx)),
		MonthTxBytes: int64(math.Round(monthTx)),
		LossPct:      lossPct,
		CarrierRTTMs: carrier,
		Region:       region,
		Tags:         panelTags,
		CPUCores:     int(math.Round(cpuCoresF)),
		DiskTotalGB:  diskTotalGB,
		DiskUsedGB:   diskUsedGB,
	}
}

func matchRouteHelmHostForCFSM(hosts []store.HostRecord, serverID, serverName, serverIP string) *store.HostRecord {
	wantID := strings.ToLower(strings.TrimSpace(serverID))
	wantName := strings.ToLower(strings.TrimSpace(serverName))
	wantIP := strings.ToLower(strings.TrimSpace(serverIP))
	// Priority 1: Explicit cfsm:<serverId> binding tag persisted by AdoptPanelServer (100% deterministic!)
	if wantID != "" {
		bindTag := "cfsm:" + wantID
		for i := range hosts {
			for _, t := range parseHostTagsJSON(hosts[i].TagsJSON) {
				if strings.EqualFold(strings.TrimSpace(t), bindTag) {
					return &hosts[i]
				}
			}
		}
	}
	// Priority 2: Exact ID / Name / IP match
	for i := range hosts {
		h := &hosts[i]
		if wantID != "" && strings.EqualFold(h.ID, wantID) {
			return h
		}
		if wantName != "" && (strings.EqualFold(h.Name, wantName) || strings.EqualFold(h.ID, wantName) || strings.EqualFold(h.Host, wantName)) {
			return h
		}
		if wantIP != "" && strings.EqualFold(h.Host, wantIP) {
			return h
		}
	}
	return nil
}

func sanitizeCustomDomainHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
	}
	s = strings.TrimRight(s, "/.")
	return strings.ToLower(strings.TrimSpace(s))
}

func matchZoneForHost(zones []CloudflareZoneInfo, host string) *CloudflareZoneInfo {
	cleanHost := strings.ToLower(strings.TrimSpace(host))
	var best *CloudflareZoneInfo
	for i := range zones {
		z := &zones[i]
		zn := strings.ToLower(strings.TrimSpace(z.Name))
		if zn == "" {
			continue
		}
		if cleanHost == zn || strings.HasSuffix(cleanHost, "."+zn) {
			if best == nil || len(zn) > len(best.Name) {
				best = z
			}
		}
	}
	return best
}

func checkCustomDomainDNSCollision(ctx context.Context, deps *HubDeployDeps, cfToken, zoneID, host string) (string, error) {
	apiBase := deps.cfAPIBase()
	recURL := fmt.Sprintf("%s/zones/%s/dns_records?name=%s", apiBase, url.PathEscape(zoneID), url.QueryEscape(host))
	raw, err := cfAPIRequest(ctx, deps.httpClient(), http.MethodGet, recURL, cfToken, "", nil, deps.Vault)
	if err != nil {
		return "", err
	}
	var recs []struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		Content string `json:"content"`
		Comment string `json:"comment"`
	}
	if err := unmarshalCFResult(raw, &recs); err != nil {
		return "", err
	}
	for _, r := range recs {
		if !strings.EqualFold(strings.TrimRight(r.Name, "."), host) {
			continue
		}
		// Workers Custom Domains create an internal AAAA 100:: record; allow idempotent re-deploys on that.
		if strings.EqualFold(r.Type, "AAAA") && strings.TrimSpace(r.Content) == "100::" {
			continue
		}
		return fmt.Sprintf("%s -> %s", r.Type, r.Content), nil
	}
	return "", nil
}

func ensureCFSMD1Database(ctx context.Context, deps *HubDeployDeps, cfToken, accountID, dbName string) (string, error) {
	apiBase := deps.cfAPIBase()
	client := deps.httpClient()
	listURL := fmt.Sprintf("%s/accounts/%s/d1/database?name=%s", apiBase, url.PathEscape(accountID), url.QueryEscape(dbName))
	if raw, err := cfAPIRequest(ctx, client, http.MethodGet, listURL, cfToken, "", nil, deps.Vault); err == nil {
		var dbs []struct {
			UUID string `json:"uuid"`
			Name string `json:"name"`
		}
		if unmarshalCFResult(raw, &dbs) == nil {
			for _, db := range dbs {
				if strings.EqualFold(strings.TrimSpace(db.Name), dbName) && strings.TrimSpace(db.UUID) != "" {
					return strings.TrimSpace(db.UUID), nil
				}
			}
		}
	}

	createURL := fmt.Sprintf("%s/accounts/%s/d1/database", apiBase, url.PathEscape(accountID))
	bodyBytes, _ := json.Marshal(map[string]string{"name": dbName})
	raw, err := cfAPIRequest(ctx, client, http.MethodPost, createURL, cfToken, "application/json", bodyBytes, deps.Vault)
	if err != nil {
		return "", err
	}
	var created struct {
		UUID string `json:"uuid"`
	}
	if err := unmarshalCFResult(raw, &created); err != nil || strings.TrimSpace(created.UUID) == "" {
		return "", fmt.Errorf("unexpected D1 create response: missing uuid")
	}
	return strings.TrimSpace(created.UUID), nil
}

func fetchAndExtractCFSMRepo(ctx context.Context, hc *http.Client, repoDir string) error {
	if _, err := netsec.ValidatePublicURL(cfsmUpstreamTarballURL, allowLoopbackProbeHub()); err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, cfsmUpstreamTarballURL, nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download CF-Server-Monitor tarball returned HTTP %d", resp.StatusCode)
	}

	// Preserve cached node_modules across re-deploys for speed while refreshing all source files.
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return err
	}
	if entries, rerr := os.ReadDir(repoDir); rerr == nil {
		for _, e := range entries {
			if e.Name() == "node_modules" {
				continue
			}
			_ = os.RemoveAll(filepath.Join(repoDir, e.Name()))
		}
	}

	gz, err := gzip.NewReader(io.LimitReader(resp.Body, maxCFSMTarballBytes))
	if err != nil {
		return err
	}
	defer gz.Close()

	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	extracted := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		// Strip top-level GitHub archive prefix (CF-Server-Monitor-main/)
		parts := strings.SplitN(strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./"), "/", 2)
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			continue
		}
		rel := filepath.Clean(filepath.FromSlash(parts[1]))
		if rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			continue
		}
		target := filepath.Join(absRepo, rel)
		if !strings.HasPrefix(target, absRepo+string(os.PathSeparator)) {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(f, io.LimitReader(tr, 16<<20))
			_ = f.Close()
			if cerr != nil {
				return cerr
			}
			extracted++
		}
	}
	if extracted == 0 {
		return errors.New("CF-Server-Monitor archive contained no extractable files")
	}
	return nil
}

var (
	reTomlNameLine   = lazyre.Regexp{Pattern: `(?m)^name\s*=\s*"[^"]*"`}
	reTomlDBNameLine = lazyre.Regexp{Pattern: `(?m)^database_name\s*=\s*"[^"]*"`}
	reTomlDBIDLine   = lazyre.Regexp{Pattern: `(?m)^database_id\s*=\s*"[^"]*"`}
)

func patchCFSMWranglerToml(tomlPath, workerName, dbName, d1ID, customDomain string, bindCustomDomain bool) error {
	raw, err := os.ReadFile(tomlPath)
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")

	// Replace ONLY the top-level Worker `name = "..."` line (before the first [table] section)
	// so nested bindings like `[[durable_objects.bindings]] name = "METRICS_BROADCASTER"` stay intact!
	lines := strings.Split(text, "\n")
	replacedTopName := false
	inTopLevel := true
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inTopLevel = false
		}
		if inTopLevel && reTomlNameLine.MatchString(trimmed) {
			lines[i] = fmt.Sprintf(`name = %q`, workerName)
			replacedTopName = true
			break
		}
	}
	if replacedTopName {
		text = strings.Join(lines, "\n")
	} else {
		text = fmt.Sprintf("name = %q\n", workerName) + text
	}

	if reTomlDBIDLine.MatchString(text) {
		text = reTomlDBIDLine.ReplaceAllString(text, fmt.Sprintf(`database_id = %q`, d1ID))
	} else if reTomlDBNameLine.MatchString(text) {
		text = reTomlDBNameLine.ReplaceAllString(text, fmt.Sprintf("database_name = %q\ndatabase_id = %q", dbName, d1ID))
	} else {
		text += fmt.Sprintf("\n[[d1_databases]]\nbinding = \"DB\"\ndatabase_name = %q\ndatabase_id = %q\n", dbName, d1ID)
	}

	// Remove any previous RouteHelm-managed custom domain block cleanly
	const beginMarker = "# BEGIN ROUTEHELM CUSTOM DOMAIN"
	const endMarker = "# END ROUTEHELM CUSTOM DOMAIN"
	if bi := strings.Index(text, beginMarker); bi >= 0 {
		if ei := strings.Index(text[bi:], endMarker); ei >= 0 {
			text = text[:bi] + text[bi+ei+len(endMarker):]
		}
	}

	if bindCustomDomain && customDomain != "" {
		text = strings.TrimRight(text, "\n") + fmt.Sprintf("\n\n%s\n[[routes]]\npattern = %q\ncustom_domain = true\n%s\n", beginMarker, customDomain, endMarker)
	}

	return os.WriteFile(tomlPath, []byte(text), 0o600)
}

func resolveWranglerInvocation(repoDir string) (string, []string) {
	localWrangler := filepath.Join(repoDir, "node_modules", "wrangler", "bin", "wrangler.js")
	if info, err := os.Stat(localWrangler); err == nil && !info.IsDir() {
		return "node", []string{localWrangler}
	}
	return "npx", []string{"--yes", "wrangler"}
}

func runScrubbedCmd(ctx context.Context, dir string, extraEnv []string, stdinStr string, v *vault.Vault, extraSecrets []string, name string, args ...string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	cmd.Dir = dir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if stdinStr != "" {
		cmd.Stdin = strings.NewReader(stdinStr)
	}
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	err := cmd.Run()
	rawOut := outBuf.String()
	for _, sec := range extraSecrets {
		if len(sec) >= 4 {
			rawOut = strings.ReplaceAll(rawOut, sec, vault.RedactedPlaceholder)
		}
	}
	if v != nil {
		rawOut = v.ScrubText(rawOut, extraSecrets...)
	}
	return rawOut, err
}

var reWorkersDevURL = lazyre.Regexp{Pattern: `https://[a-zA-Z0-9-]+\.[a-zA-Z0-9-]+\.workers\.dev`}

func extractWorkersDevURL(output string) string {
	m := reWorkersDevURL.FindString(output)
	return strings.TrimRight(strings.TrimSpace(m), "/")
}

func isWranglerCustomDomainPermErr(output string) bool {
	low := strings.ToLower(output)
	return strings.Contains(low, "custom_domain") ||
		strings.Contains(low, "workers origin") ||
		strings.Contains(low, "authentication error") ||
		strings.Contains(low, "code: 10000") ||
		strings.Contains(low, "zone") && strings.Contains(low, "permission")
}

func waitForCFSMDeployReady(ctx context.Context, hc *http.Client, primaryURL, fallbackURL string) (bool, string) {
	candidates := []string{primaryURL}
	if fallbackURL != "" && fallbackURL != primaryURL {
		candidates = append(candidates, fallbackURL)
	}
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		for _, base := range candidates {
			reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, strings.TrimRight(base, "/")+"/api/servers", nil)
			if err == nil {
				req.Header.Set("Accept", "application/json")
				resp, rerr := hc.Do(req)
				if rerr == nil {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
					_ = resp.Body.Close()
					cancel()
					if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusUnauthorized {
						return true, base
					}
					continue
				}
			}
			cancel()
		}
		select {
		case <-ctx.Done():
			return false, ""
		case <-time.After(2 * time.Second):
		}
	}
	return false, ""
}

// BootstrapCFSMAutoDiscovery initializes a freshly deployed CF-Server-Monitor D1 schema
// and enables Auto-Discovery + public dashboard visibility using the panel's API_SECRET.
func BootstrapCFSMAutoDiscovery(ctx context.Context, deps *HubDeployDeps, baseURL, apiSecretOrRef string) (bool, error) {
	if deps == nil {
		return false, errors.New("probe hub dependencies unavailable")
	}
	cleanURL := normalizeCFSMPanelBaseURL(normalizeEndpointBase(baseURL))
	if cleanURL == "" {
		return false, fmt.Errorf("%w: invalid panel URL", ErrInvalidProbeInput)
	}
	if _, err := netsec.ValidatePublicURL(cleanURL+"/api/config", allowLoopbackProbeHub()); err != nil {
		return false, err
	}
	sec, err := resolveTokenOrRef(ctx, deps.Vault, apiSecretOrRef)
	if err != nil {
		return false, err
	}
	defer func() { sec = "" }()
	if sec == "" {
		return false, fmt.Errorf("%w: API_SECRET is required", ErrInvalidProbeInput)
	}
	return enableCFSMAutoDiscovery(ctx, deps.httpClient(), cleanURL, sec), nil
}

func enableCFSMAutoDiscovery(ctx context.Context, hc *http.Client, baseURL, apiSecret string) bool {
	// 1. Trigger GET /api/config first so upstream CF-Server-Monitor runs initDatabase(env.DB) on fresh D1.
	{
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+"/api/config", nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
			if resp, rerr := hc.Do(req); rerr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
				_ = resp.Body.Close()
			}
		}
		cancel()
	}

	jwtTok, err := loginCFSMAdminJWT(ctx, hc, baseURL, apiSecret)
	if err != nil || jwtTok == "" {
		return false
	}
	// 2. Best-effort POST /updateDatabase so freshly created D1 schema tables/columns are fully migrated.
	{
		reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/updateDatabase", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+jwtTok)
			if resp, rerr := hc.Do(req); rerr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
				_ = resp.Body.Close()
			}
		}
		cancel()
	}
	// 3. Read existing settings first (redeploy-safe!) so we preserve existing theme_url,
	//    site_title, appearance_options, and password; only seed password on fresh DBs where
	//    password_configured is false.
	existing, _ := fetchCFSMAdminSettings(ctx, hc, baseURL, jwtTok)
	settingsPayload := map[string]any{
		"auto_discovery": "true",
	}
	if v, ok := existing["is_public"]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
		settingsPayload["is_public"] = v
	} else {
		settingsPayload["is_public"] = "true"
	}
	if v, ok := existing["theme_url"]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
		settingsPayload["theme_url"] = v
	}
	pwdConfigured, hasPwdFlag := existing["password_configured"].(bool)
	if !hasPwdFlag || !pwdConfigured {
		settingsPayload["password"] = apiSecret
	}

	bodyBytes, _ := json.Marshal(map[string]any{
		"action":   "save_settings",
		"settings": settingsPayload,
	})
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+"/admin/api", bytes.NewReader(bodyBytes))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+jwtTok)
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func trimDeployTail(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return "..." + s[len(s)-maxLen:]
}
