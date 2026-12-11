package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/vault"
)

var (
	ErrSubscriptionSourceNotFound  = errors.New("subscription source not found")
	ErrProxyNodeNotFound           = errors.New("proxy node not found")
	ErrRoutingProfileNotFound      = errors.New("routing profile not found")
	ErrSubscriptionProfileNotFound = errors.New("subscription profile not found")
	ErrBuiltinRoutingImmutable     = errors.New("built-in routing profile cannot be deleted")
)

const BuiltinOfficialRoutingProfileID = "rp_official_tiered"

func (s *Store) getDB() (*sql.DB, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	return s.db, nil
}

// CountProxyNodesByHost returns the node count per non-empty host_id without
// fetching config_json or health_json blobs.
func (s *Store) CountProxyNodesByHost(ctx context.Context) (map[string]int, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `SELECT host_id, COUNT(*) FROM proxy_nodes WHERE host_id != '' GROUP BY host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var hid string
		var cnt int
		if err := rows.Scan(&hid, &cnt); err != nil {
			return nil, err
		}
		if trimmed := strings.TrimSpace(hid); trimmed != "" {
			out[trimmed] += cnt
		}
	}
	return out, rows.Err()
}

// CountProxyNodesBySubscription returns the node count per non-empty subscription_id
// without fetching config_json or health_json blobs.
func (s *Store) CountProxyNodesBySubscription(ctx context.Context) (map[string]int, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	rows, err := s.db.QueryContext(ctx, `SELECT subscription_id, COUNT(*) FROM proxy_nodes WHERE subscription_id != '' GROUP BY subscription_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var sid string
		var cnt int
		if err := rows.Scan(&sid, &cnt); err != nil {
			return nil, err
		}
		if sid != "" {
			out[sid] += cnt
		}
	}
	return out, rows.Err()
}

type SubscriptionSourceRecord struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	URLSecretRef       string `json:"urlSecretRef"`
	UserAgent          string `json:"userAgent"`
	SyncCron           string `json:"syncCron"`
	FilterIncludeRegex string `json:"filterIncludeRegex"`
	FilterExcludeRegex string `json:"filterExcludeRegex"`
	NamePrefix         string `json:"namePrefix"`
	DefaultTier        string `json:"defaultTier"` // strictly "proxy" | "download"
	UploadBytes        int64  `json:"uploadBytes"`
	DownloadBytes      int64  `json:"downloadBytes"`
	TotalBytes         int64  `json:"totalBytes"`
	ExpireAt           string `json:"expireAt"`
	LastSyncedAt       string `json:"lastSyncedAt"`
	LastError          string `json:"lastError"`
	TotalNodeCount     int    `json:"totalNodeCount"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

type ProxyNodeRecord struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	SourceType        string  `json:"sourceType"` // self_hosted | subscription | manual
	HostID            string  `json:"hostId"`
	SubscriptionID    string  `json:"subscriptionId"`
	StableFingerprint string  `json:"stableFingerprint"`
	Protocol          string  `json:"protocol"`
	Server            string  `json:"server"`
	Port              int     `json:"port"`
	ConfigJSON        string  `json:"configJson"`
	SecretRef         string  `json:"secretRef"`
	DetourNodeID      string  `json:"detourNodeId"`
	Tier              string  `json:"tier"`
	TierLocked        bool    `json:"tierLocked"`
	IsPrimary         bool    `json:"isPrimary"`
	Region            string  `json:"region"`
	Multiplier        string  `json:"multiplier"`
	TagsJSON          string  `json:"tagsJson"`
	IPQualitySummary  string  `json:"ipQualitySummary"`
	RTTMs             int     `json:"rttMs"`
	ThroughputMbps    float64 `json:"throughputMbps"`
	Status            string  `json:"status"`
	LastTestedAt      string  `json:"lastTestedAt"`
	CreatedAt         string  `json:"createdAt"`
	UpdatedAt         string  `json:"updatedAt"`
}

type RoutingProfileRecord struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	IsBuiltin          bool   `json:"isBuiltin"`
	Description        string `json:"description"`
	L0BaselineJSON     string `json:"l0BaselineJson"`
	L1CustomRulesJSON  string `json:"l1CustomRulesJson"`
	L2RuleSetsJSON     string `json:"l2RuleSetsJson"`
	FinalSlot          string `json:"finalSlot"`
	CustomTemplatePath string `json:"customTemplatePath"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

type SubscriptionProfileRecord struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	TargetFormat           string `json:"targetFormat"`
	RoutingProfileID       string `json:"routingProfileId"`
	NodeFilterJSON         string `json:"nodeFilterJson"`
	StrictGuard            bool   `json:"strictGuard"`
	PublishMode            string `json:"publishMode"`
	PublishHostID          string `json:"publishHostId"`
	PublicBaseURL          string `json:"publicBaseUrl"`
	RemoteDir              string `json:"remoteDir"`
	FileSlug               string `json:"fileSlug"`
	TokenSecretRef         string `json:"tokenSecretRef"`
	LastPublishedAt        string `json:"lastPublishedAt"`
	LastSHA256             string `json:"lastSha256"`
	LastError              string `json:"lastError"`
	RegionAutoGroups       bool   `json:"regionAutoGroups"`
	RemoteQuotaHeaderMode  string `json:"remoteQuotaHeaderMode"`
	InjectRemoteQuotaNodes bool   `json:"injectRemoteQuotaNodes"`
	CloudflareConnectorID  string `json:"cloudflareConnectorId"`
	CloudflareWorkerName   string `json:"cloudflareWorkerName"`
	CloudflareCustomDomain string `json:"cloudflareCustomDomain"`
	PublishVersion         int    `json:"publishVersion"`
	CreatedAt              string `json:"createdAt"`
	UpdatedAt              string `json:"updatedAt"`
}

type PublishLogRecord struct {
	ID            string `json:"id"`
	ProfileID     string `json:"profileId"`
	Action        string `json:"action"`
	Status        string `json:"status"`
	NodeCount     int    `json:"nodeCount"`
	SHA256        string `json:"sha256"`
	VerifyStatus  string `json:"verifyStatus"`
	VerifyMessage string `json:"verifyMessage"`
	ErrorText     string `json:"errorText"`
	CreatedAt     string `json:"createdAt"`
}

// SeedBuiltinRoutingProfile ensures rp_official_tiered exists without overwriting user clones.
func (s *Store) SeedBuiltinRoutingProfile(ctx context.Context) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	return seedBuiltinRoutingProfileDB(ctx, db)
}

func seedBuiltinRoutingProfileDB(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errStoreClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	const l0 = `{"blockAAAA":true,"blockHttpsSvcb":true,"mobileMtu":1400,"dnsSplitBySlot":true}`
	const l1 = `[]`
	const l2 = `[` +
		`{"id":"rs_claude","name":"Claude AI","nameEn":"Claude AI","description":"Anthropic / Claude 严选防风控","descriptionEn":"Anthropic / Claude strict anti-risk pool","enabled":true,"slot":"strict","ruleSetTags":["geosite-anthropic"]},` +
		`{"id":"rs_ai_main","name":"OpenAI / Gemini / Google / X / Telegram","nameEn":"OpenAI / Gemini / Google / X / Telegram","description":"主流 AI 与高频国际服务走优质槽位","descriptionEn":"Mainstream AI and global services via Quality slot","enabled":true,"slot":"quality","ruleSetTags":["geosite-openai","geosite-google-gemini","geosite-google","geosite-twitter","geosite-telegram","geoip-telegram"]},` +
		`{"id":"rs_dev_dl","name":"GitHub / Docker / HuggingFace / PyPI / npm","nameEn":"GitHub / Docker / HuggingFace / PyPI / npm","description":"大流量拉取与软件源分流至下载槽位","descriptionEn":"High-bandwidth registries and downloads via Download slot","enabled":true,"slot":"download","ruleSetTags":["geosite-github","geosite-docker","geosite-huggingface","geosite-python","geosite-npm"]},` +
		`{"id":"rs_cn","name":"中国大陆直连","nameEn":"China Direct","description":"国内站点与大陆 IP 走本机直连","descriptionEn":"Mainland China domains and IPs go direct","enabled":true,"slot":"direct","ruleSetTags":["geosite-cn","geoip-cn"]}` +
		`]`
	_, err := db.ExecContext(ctx, `
INSERT OR IGNORE INTO routing_profiles (
	id, name, is_builtin, description, l0_baseline_json, l1_custom_rules_json,
	l2_rule_sets_json, final_slot, custom_template_path, created_at, updated_at
) VALUES (?, ?, 1, ?, ?, ?, ?, 'proxy', '', ?, ?)`,
		BuiltinOfficialRoutingProfileID,
		"官方分级推荐方案",
		"移动/桌面双端通用分级分流：Claude→严选，主流 AI 与国际服务→优质，代码仓库与大文件下载→下载，国内直连，兜底→普通（移动 TUN MTU 1400）。",
		l0, l1, l2, now, now,
	)
	return err
}

// SubscriptionVaultRefScanner returns a Vault SettingsRefScanner covering all Vault references
// stored in subscription_sources, proxy_nodes, and subscription_profiles so in-use secrets
// can never be deleted or pruned while referenced.
func (s *Store) SubscriptionVaultRefScanner() vault.SettingsRefScanner {
	return func(ctx context.Context) (map[string][]vault.CredentialRefUsage, error) {
		out := make(map[string][]vault.CredentialRefUsage)
		db, err := s.getDB()
		if err != nil {
			return out, nil
		}
		scan := func(query, ownerType, field string) error {
			rows, qerr := db.QueryContext(ctx, query)
			if qerr != nil {
				return qerr
			}
			defer rows.Close()
			for rows.Next() {
				var ownerID, ref, updatedAt string
				if serr := rows.Scan(&ownerID, &ref, &updatedAt); serr != nil {
					return serr
				}
				ref = strings.TrimSpace(ref)
				if vault.IsValidVaultRef(ref) {
					out[ref] = append(out[ref], vault.CredentialRefUsage{
						CredRef:   ref,
						OwnerType: ownerType,
						OwnerID:   ownerID,
						Field:     field,
						CreatedAt: updatedAt,
					})
				}
			}
			return rows.Err()
		}
		if err := scan(`SELECT id, url_secret_ref, updated_at FROM subscription_sources WHERE url_secret_ref != ''`, "subscription_source", "urlSecretRef"); err != nil {
			return out, err
		}
		if err := scan(`SELECT id, secret_ref, updated_at FROM proxy_nodes WHERE secret_ref != ''`, "proxy_node", "secretRef"); err != nil {
			return out, err
		}
		if err := scan(`SELECT id, token_secret_ref, updated_at FROM subscription_profiles WHERE token_secret_ref != ''`, "subscription_profile", "tokenSecretRef"); err != nil {
			return out, err
		}
		return out, nil
	}
}

// --- Subscription Sources CRUD ---

func (s *Store) ListSubscriptionSources(ctx context.Context) ([]SubscriptionSourceRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, name, url_secret_ref, user_agent, sync_cron, filter_include_regex, filter_exclude_regex,
	name_prefix, default_tier, upload_bytes, download_bytes, total_bytes, expire_at,
	last_synced_at, last_error, total_node_count, created_at, updated_at
FROM subscription_sources ORDER BY updated_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SubscriptionSourceRecord, 0)
	for rows.Next() {
		var r SubscriptionSourceRecord
		if err := rows.Scan(
			&r.ID, &r.Name, &r.URLSecretRef, &r.UserAgent, &r.SyncCron, &r.FilterIncludeRegex, &r.FilterExcludeRegex,
			&r.NamePrefix, &r.DefaultTier, &r.UploadBytes, &r.DownloadBytes, &r.TotalBytes, &r.ExpireAt,
			&r.LastSyncedAt, &r.LastError, &r.TotalNodeCount, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetSubscriptionSource(ctx context.Context, id string) (SubscriptionSourceRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return SubscriptionSourceRecord{}, err
	}
	var r SubscriptionSourceRecord
	err = db.QueryRowContext(ctx, `
SELECT id, name, url_secret_ref, user_agent, sync_cron, filter_include_regex, filter_exclude_regex,
	name_prefix, default_tier, upload_bytes, download_bytes, total_bytes, expire_at,
	last_synced_at, last_error, total_node_count, created_at, updated_at
FROM subscription_sources WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&r.ID, &r.Name, &r.URLSecretRef, &r.UserAgent, &r.SyncCron, &r.FilterIncludeRegex, &r.FilterExcludeRegex,
		&r.NamePrefix, &r.DefaultTier, &r.UploadBytes, &r.DownloadBytes, &r.TotalBytes, &r.ExpireAt,
		&r.LastSyncedAt, &r.LastError, &r.TotalNodeCount, &r.CreatedAt, &r.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SubscriptionSourceRecord{}, ErrSubscriptionSourceNotFound
	}
	return r, err
}

func (s *Store) UpsertSubscriptionSource(ctx context.Context, v *vault.Vault, rec SubscriptionSourceRecord) (SubscriptionSourceRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return SubscriptionSourceRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "subsrc_" + uuid.NewString()[:12]
	}
	if rec.DefaultTier != "proxy" && rec.DefaultTier != "download" {
		return SubscriptionSourceRecord{}, fmt.Errorf("invalid source defaultTier %q: must be 'proxy' or 'download'", rec.DefaultTier)
	}
	if strings.TrimSpace(rec.UserAgent) == "" {
		rec.UserAgent = "auto"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	if v != nil {
		rec.LastError = v.ScrubText(rec.LastError)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO subscription_sources (
	id, name, url_secret_ref, user_agent, sync_cron, filter_include_regex, filter_exclude_regex,
	name_prefix, default_tier, upload_bytes, download_bytes, total_bytes, expire_at,
	last_synced_at, last_error, total_node_count, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	url_secret_ref=excluded.url_secret_ref,
	user_agent=excluded.user_agent,
	sync_cron=excluded.sync_cron,
	filter_include_regex=excluded.filter_include_regex,
	filter_exclude_regex=excluded.filter_exclude_regex,
	name_prefix=excluded.name_prefix,
	default_tier=excluded.default_tier,
	upload_bytes=excluded.upload_bytes,
	download_bytes=excluded.download_bytes,
	total_bytes=excluded.total_bytes,
	expire_at=excluded.expire_at,
	last_synced_at=excluded.last_synced_at,
	last_error=excluded.last_error,
	total_node_count=excluded.total_node_count,
	updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.URLSecretRef, rec.UserAgent, rec.SyncCron, rec.FilterIncludeRegex, rec.FilterExcludeRegex,
		rec.NamePrefix, rec.DefaultTier, rec.UploadBytes, rec.DownloadBytes, rec.TotalBytes, rec.ExpireAt,
		rec.LastSyncedAt, rec.LastError, rec.TotalNodeCount, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return SubscriptionSourceRecord{}, err
	}
	return s.GetSubscriptionSource(ctx, rec.ID)
}

func (s *Store) DeleteSubscriptionSource(ctx context.Context, id string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM subscription_sources WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSubscriptionSourceNotFound
	}
	return nil
}

// --- Proxy Nodes CRUD ---

func (s *Store) ListProxyNodes(ctx context.Context) ([]ProxyNodeRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, name, source_type, host_id, subscription_id, stable_fingerprint, protocol, server, port,
	config_json, secret_ref, detour_node_id, tier, tier_locked, is_primary, region, multiplier, tags_json,
	ip_quality_summary, rtt_ms, throughput_mbps, status, last_tested_at, created_at, updated_at
FROM proxy_nodes ORDER BY is_primary DESC, updated_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProxyNodeRecord, 0)
	for rows.Next() {
		r, serr := scanProxyNode(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListProxyNodesBySubscription(ctx context.Context, subID string) ([]ProxyNodeRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, name, source_type, host_id, subscription_id, stable_fingerprint, protocol, server, port,
	config_json, secret_ref, detour_node_id, tier, tier_locked, is_primary, region, multiplier, tags_json,
	ip_quality_summary, rtt_ms, throughput_mbps, status, last_tested_at, created_at, updated_at
FROM proxy_nodes WHERE subscription_id = ? ORDER BY name ASC`, strings.TrimSpace(subID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProxyNodeRecord, 0)
	for rows.Next() {
		r, serr := scanProxyNode(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListProxyNodesByHost(ctx context.Context, hostID string) ([]ProxyNodeRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, name, source_type, host_id, subscription_id, stable_fingerprint, protocol, server, port,
	config_json, secret_ref, detour_node_id, tier, tier_locked, is_primary, region, multiplier, tags_json,
	ip_quality_summary, rtt_ms, throughput_mbps, status, last_tested_at, created_at, updated_at
FROM proxy_nodes WHERE host_id = ? ORDER BY is_primary DESC, protocol ASC`, strings.TrimSpace(hostID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProxyNodeRecord, 0)
	for rows.Next() {
		r, serr := scanProxyNode(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetProxyNode(ctx context.Context, id string) (ProxyNodeRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return ProxyNodeRecord{}, err
	}
	row := db.QueryRowContext(ctx, `
SELECT id, name, source_type, host_id, subscription_id, stable_fingerprint, protocol, server, port,
	config_json, secret_ref, detour_node_id, tier, tier_locked, is_primary, region, multiplier, tags_json,
	ip_quality_summary, rtt_ms, throughput_mbps, status, last_tested_at, created_at, updated_at
FROM proxy_nodes WHERE id = ?`, strings.TrimSpace(id))
	r, err := scanProxyNode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ProxyNodeRecord{}, ErrProxyNodeNotFound
	}
	return r, err
}

func scanProxyNode(sc interface{ Scan(...any) error }) (ProxyNodeRecord, error) {
	var r ProxyNodeRecord
	var tierLocked, isPrimary int
	err := sc.Scan(
		&r.ID, &r.Name, &r.SourceType, &r.HostID, &r.SubscriptionID, &r.StableFingerprint, &r.Protocol, &r.Server, &r.Port,
		&r.ConfigJSON, &r.SecretRef, &r.DetourNodeID, &r.Tier, &tierLocked, &isPrimary, &r.Region, &r.Multiplier, &r.TagsJSON,
		&r.IPQualitySummary, &r.RTTMs, &r.ThroughputMbps, &r.Status, &r.LastTestedAt, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return ProxyNodeRecord{}, err
	}
	r.TierLocked = tierLocked != 0
	r.IsPrimary = isPrimary != 0
	return r, nil
}

func (s *Store) UpsertProxyNode(ctx context.Context, v *vault.Vault, rec ProxyNodeRecord) (ProxyNodeRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return ProxyNodeRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "pnode_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.ConfigJSON) == "" {
		rec.ConfigJSON = "{}"
	}
	if strings.TrimSpace(rec.TagsJSON) == "" {
		rec.TagsJSON = "[]"
	}
	if strings.TrimSpace(rec.Status) == "" {
		rec.Status = "active"
	}
	if strings.TrimSpace(rec.Tier) == "" {
		rec.Tier = "proxy"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	if v != nil {
		rec.ConfigJSON = v.ScrubJSON(rec.ConfigJSON)
		rec.IPQualitySummary = v.ScrubText(rec.IPQualitySummary)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO proxy_nodes (
	id, name, source_type, host_id, subscription_id, stable_fingerprint, protocol, server, port,
	config_json, secret_ref, detour_node_id, tier, tier_locked, is_primary, region, multiplier, tags_json,
	ip_quality_summary, rtt_ms, throughput_mbps, status, last_tested_at, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	source_type=excluded.source_type,
	host_id=excluded.host_id,
	subscription_id=excluded.subscription_id,
	stable_fingerprint=excluded.stable_fingerprint,
	protocol=excluded.protocol,
	server=excluded.server,
	port=excluded.port,
	config_json=excluded.config_json,
	secret_ref=excluded.secret_ref,
	detour_node_id=excluded.detour_node_id,
	tier=excluded.tier,
	tier_locked=excluded.tier_locked,
	is_primary=excluded.is_primary,
	region=excluded.region,
	multiplier=excluded.multiplier,
	tags_json=excluded.tags_json,
	ip_quality_summary=excluded.ip_quality_summary,
	rtt_ms=excluded.rtt_ms,
	throughput_mbps=excluded.throughput_mbps,
	status=excluded.status,
	last_tested_at=excluded.last_tested_at,
	updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.SourceType, rec.HostID, rec.SubscriptionID, rec.StableFingerprint, rec.Protocol, rec.Server, rec.Port,
		rec.ConfigJSON, rec.SecretRef, rec.DetourNodeID, rec.Tier, boolToInt(rec.TierLocked), boolToInt(rec.IsPrimary),
		rec.Region, strings.TrimSpace(rec.Multiplier), rec.TagsJSON, rec.IPQualitySummary, rec.RTTMs, rec.ThroughputMbps, rec.Status, rec.LastTestedAt,
		rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return ProxyNodeRecord{}, err
	}
	return s.GetProxyNode(ctx, rec.ID)
}

// UpsertProxyNodesBatch upserts multiple proxy nodes inside a single SQLite transaction
// using a prepared statement, avoiding per-node commits and discarded follow-up SELECTs.
func (s *Store) UpsertProxyNodesBatch(ctx context.Context, v *vault.Vault, recs []ProxyNodeRecord) error {
	if len(recs) == 0 {
		return nil
	}
	if s == nil {
		return errStoreClosed
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	prepared := make([]ProxyNodeRecord, len(recs))
	for i, rec := range recs {
		if strings.TrimSpace(rec.ID) == "" {
			rec.ID = "pnode_" + uuid.NewString()[:12]
		}
		if strings.TrimSpace(rec.ConfigJSON) == "" {
			rec.ConfigJSON = "{}"
		}
		if strings.TrimSpace(rec.TagsJSON) == "" {
			rec.TagsJSON = "[]"
		}
		if strings.TrimSpace(rec.Status) == "" {
			rec.Status = "active"
		}
		if strings.TrimSpace(rec.Tier) == "" {
			rec.Tier = "proxy"
		}
		if rec.CreatedAt == "" {
			rec.CreatedAt = now
		}
		rec.UpdatedAt = now
		if v != nil {
			rec.ConfigJSON = v.ScrubJSON(rec.ConfigJSON)
			rec.IPQualitySummary = v.ScrubText(rec.IPQualitySummary)
		}
		prepared[i] = rec
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO proxy_nodes (
	id, name, source_type, host_id, subscription_id, stable_fingerprint, protocol, server, port,
	config_json, secret_ref, detour_node_id, tier, tier_locked, is_primary, region, multiplier, tags_json,
	ip_quality_summary, rtt_ms, throughput_mbps, status, last_tested_at, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	source_type=excluded.source_type,
	host_id=excluded.host_id,
	subscription_id=excluded.subscription_id,
	stable_fingerprint=excluded.stable_fingerprint,
	protocol=excluded.protocol,
	server=excluded.server,
	port=excluded.port,
	config_json=excluded.config_json,
	secret_ref=excluded.secret_ref,
	detour_node_id=excluded.detour_node_id,
	tier=excluded.tier,
	tier_locked=excluded.tier_locked,
	is_primary=excluded.is_primary,
	region=excluded.region,
	multiplier=excluded.multiplier,
	tags_json=excluded.tags_json,
	ip_quality_summary=excluded.ip_quality_summary,
	rtt_ms=excluded.rtt_ms,
	throughput_mbps=excluded.throughput_mbps,
	status=excluded.status,
	last_tested_at=excluded.last_tested_at,
	updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, rec := range prepared {
		if _, err := stmt.ExecContext(ctx,
			rec.ID, rec.Name, rec.SourceType, rec.HostID, rec.SubscriptionID, rec.StableFingerprint, rec.Protocol, rec.Server, rec.Port,
			rec.ConfigJSON, rec.SecretRef, rec.DetourNodeID, rec.Tier, boolToInt(rec.TierLocked), boolToInt(rec.IsPrimary),
			rec.Region, strings.TrimSpace(rec.Multiplier), rec.TagsJSON, rec.IPQualitySummary, rec.RTTMs, rec.ThroughputMbps, rec.Status, rec.LastTestedAt,
			rec.CreatedAt, rec.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetHostPrimaryProxyNode(ctx context.Context, hostID, nodeID string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE proxy_nodes SET is_primary = 0, updated_at = ? WHERE host_id = ?`, now, strings.TrimSpace(hostID)); err != nil {
		_ = tx.Rollback()
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE proxy_nodes SET is_primary = 1, updated_at = ? WHERE id = ? AND host_id = ?`, now, strings.TrimSpace(nodeID), strings.TrimSpace(hostID))
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_ = tx.Rollback()
		return ErrProxyNodeNotFound
	}
	return tx.Commit()
}

func (s *Store) DeleteProxyNode(ctx context.Context, id string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	res, err := db.ExecContext(ctx, `DELETE FROM proxy_nodes WHERE id = ?`, cleanID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrProxyNodeNotFound
	}
	_, _ = db.ExecContext(ctx, `
UPDATE proxy_nodes
SET detour_node_id = CASE WHEN protocol IN ('http', 'socks') THEN '__relay_group__' ELSE '' END
WHERE detour_node_id = ?`, cleanID)
	return nil
}

// --- Routing Profiles CRUD ---

func (s *Store) ListRoutingProfiles(ctx context.Context) ([]RoutingProfileRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, name, is_builtin, description, l0_baseline_json, l1_custom_rules_json,
	l2_rule_sets_json, final_slot, custom_template_path, created_at, updated_at
FROM routing_profiles ORDER BY is_builtin DESC, updated_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RoutingProfileRecord, 0)
	for rows.Next() {
		var r RoutingProfileRecord
		var isBuiltin int
		if err := rows.Scan(
			&r.ID, &r.Name, &isBuiltin, &r.Description, &r.L0BaselineJSON, &r.L1CustomRulesJSON,
			&r.L2RuleSetsJSON, &r.FinalSlot, &r.CustomTemplatePath, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.IsBuiltin = isBuiltin != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRoutingProfile(ctx context.Context, id string) (RoutingProfileRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return RoutingProfileRecord{}, err
	}
	var r RoutingProfileRecord
	var isBuiltin int
	err = db.QueryRowContext(ctx, `
SELECT id, name, is_builtin, description, l0_baseline_json, l1_custom_rules_json,
	l2_rule_sets_json, final_slot, custom_template_path, created_at, updated_at
FROM routing_profiles WHERE id = ?`, strings.TrimSpace(id)).Scan(
		&r.ID, &r.Name, &isBuiltin, &r.Description, &r.L0BaselineJSON, &r.L1CustomRulesJSON,
		&r.L2RuleSetsJSON, &r.FinalSlot, &r.CustomTemplatePath, &r.CreatedAt, &r.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return RoutingProfileRecord{}, ErrRoutingProfileNotFound
	}
	r.IsBuiltin = isBuiltin != 0
	return r, err
}

func (s *Store) UpsertRoutingProfile(ctx context.Context, rec RoutingProfileRecord) (RoutingProfileRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return RoutingProfileRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "rp_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.L0BaselineJSON) == "" {
		rec.L0BaselineJSON = `{"blockAAAA":true,"blockHttpsSvcb":true,"mobileMtu":1400,"dnsSplitBySlot":true}`
	}
	if strings.TrimSpace(rec.L1CustomRulesJSON) == "" {
		rec.L1CustomRulesJSON = "[]"
	}
	if strings.TrimSpace(rec.L2RuleSetsJSON) == "" {
		rec.L2RuleSetsJSON = "[]"
	}
	if strings.TrimSpace(rec.FinalSlot) == "" {
		rec.FinalSlot = "proxy"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	_, err = db.ExecContext(ctx, `
INSERT INTO routing_profiles (
	id, name, is_builtin, description, l0_baseline_json, l1_custom_rules_json,
	l2_rule_sets_json, final_slot, custom_template_path, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	description=excluded.description,
	l0_baseline_json=excluded.l0_baseline_json,
	l1_custom_rules_json=excluded.l1_custom_rules_json,
	l2_rule_sets_json=excluded.l2_rule_sets_json,
	final_slot=excluded.final_slot,
	custom_template_path=excluded.custom_template_path,
	updated_at=excluded.updated_at`,
		rec.ID, rec.Name, boolToInt(rec.IsBuiltin), rec.Description, rec.L0BaselineJSON, rec.L1CustomRulesJSON,
		rec.L2RuleSetsJSON, rec.FinalSlot, rec.CustomTemplatePath, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return RoutingProfileRecord{}, err
	}
	return s.GetRoutingProfile(ctx, rec.ID)
}

func (s *Store) DeleteRoutingProfile(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	rec, err := s.GetRoutingProfile(ctx, cleanID)
	if err != nil {
		return err
	}
	if rec.IsBuiltin || cleanID == BuiltinOfficialRoutingProfileID {
		return ErrBuiltinRoutingImmutable
	}
	db, err := s.getDB()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx,
		`UPDATE subscription_profiles SET routing_profile_id = ?, updated_at = ? WHERE routing_profile_id = ?`,
		BuiltinOfficialRoutingProfileID, now, cleanID,
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM routing_profiles WHERE id = ?`, cleanID); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// --- Subscription Profiles CRUD ---

func (s *Store) ListSubscriptionProfiles(ctx context.Context) ([]SubscriptionProfileRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT id, name, target_format, routing_profile_id, node_filter_json, strict_guard,
	publish_mode, publish_host_id, public_base_url, remote_dir, file_slug, token_secret_ref,
	last_published_at, last_sha256, last_error,
	region_auto_groups, remote_quota_header_mode, inject_remote_quota_nodes,
	cloudflare_connector_id, cloudflare_worker_name, cloudflare_custom_domain, publish_version,
	created_at, updated_at
FROM subscription_profiles ORDER BY updated_at DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SubscriptionProfileRecord, 0)
	for rows.Next() {
		r, serr := scanSubProfile(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetSubscriptionProfile(ctx context.Context, id string) (SubscriptionProfileRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return SubscriptionProfileRecord{}, err
	}
	row := db.QueryRowContext(ctx, `
SELECT id, name, target_format, routing_profile_id, node_filter_json, strict_guard,
	publish_mode, publish_host_id, public_base_url, remote_dir, file_slug, token_secret_ref,
	last_published_at, last_sha256, last_error,
	region_auto_groups, remote_quota_header_mode, inject_remote_quota_nodes,
	cloudflare_connector_id, cloudflare_worker_name, cloudflare_custom_domain, publish_version,
	created_at, updated_at
FROM subscription_profiles WHERE id = ?`, strings.TrimSpace(id))
	r, err := scanSubProfile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SubscriptionProfileRecord{}, ErrSubscriptionProfileNotFound
	}
	return r, err
}

func scanSubProfile(sc interface{ Scan(...any) error }) (SubscriptionProfileRecord, error) {
	var r SubscriptionProfileRecord
	var strictGuard, regionAutoGroups, injectRemoteQuotaNodes int
	err := sc.Scan(
		&r.ID, &r.Name, &r.TargetFormat, &r.RoutingProfileID, &r.NodeFilterJSON, &strictGuard,
		&r.PublishMode, &r.PublishHostID, &r.PublicBaseURL, &r.RemoteDir, &r.FileSlug, &r.TokenSecretRef,
		&r.LastPublishedAt, &r.LastSHA256, &r.LastError,
		&regionAutoGroups, &r.RemoteQuotaHeaderMode, &injectRemoteQuotaNodes,
		&r.CloudflareConnectorID, &r.CloudflareWorkerName, &r.CloudflareCustomDomain, &r.PublishVersion,
		&r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return SubscriptionProfileRecord{}, err
	}
	r.StrictGuard = strictGuard != 0
	r.RegionAutoGroups = regionAutoGroups != 0
	r.InjectRemoteQuotaNodes = injectRemoteQuotaNodes != 0
	if strings.TrimSpace(r.RemoteQuotaHeaderMode) == "" {
		r.RemoteQuotaHeaderMode = "auto"
	}
	if strings.TrimSpace(r.CloudflareConnectorID) == "" {
		r.CloudflareConnectorID = "cloudflare"
	}
	if strings.TrimSpace(r.CloudflareWorkerName) == "" {
		r.CloudflareWorkerName = "routehelm-sub"
	}
	return r, nil
}

func (s *Store) UpsertSubscriptionProfile(ctx context.Context, v *vault.Vault, rec SubscriptionProfileRecord) (SubscriptionProfileRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return SubscriptionProfileRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "subprof_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.TargetFormat) == "" {
		rec.TargetFormat = "singbox_mobile"
	}
	if strings.TrimSpace(rec.RoutingProfileID) == "" {
		rec.RoutingProfileID = BuiltinOfficialRoutingProfileID
	}
	if strings.TrimSpace(rec.NodeFilterJSON) == "" {
		rec.NodeFilterJSON = "{}"
	}
	if strings.TrimSpace(rec.PublishMode) == "" {
		rec.PublishMode = "sftp_static"
	}
	if strings.TrimSpace(rec.RemoteDir) == "" {
		rec.RemoteDir = "/srv/routehelm-sub"
	}
	if strings.TrimSpace(rec.FileSlug) == "" {
		rec.FileSlug = "mobile"
	}
	if strings.TrimSpace(rec.RemoteQuotaHeaderMode) == "" {
		rec.RemoteQuotaHeaderMode = "auto"
	}
	if strings.TrimSpace(rec.CloudflareConnectorID) == "" {
		rec.CloudflareConnectorID = "cloudflare"
	}
	if strings.TrimSpace(rec.CloudflareWorkerName) == "" {
		rec.CloudflareWorkerName = "routehelm-sub"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if rec.CreatedAt == "" {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	if v != nil {
		rec.LastError = v.ScrubText(rec.LastError)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO subscription_profiles (
	id, name, target_format, routing_profile_id, node_filter_json, strict_guard,
	publish_mode, publish_host_id, public_base_url, remote_dir, file_slug, token_secret_ref,
	last_published_at, last_sha256, last_error,
	region_auto_groups, remote_quota_header_mode, inject_remote_quota_nodes,
	cloudflare_connector_id, cloudflare_worker_name, cloudflare_custom_domain, publish_version,
	created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name=excluded.name,
	target_format=excluded.target_format,
	routing_profile_id=excluded.routing_profile_id,
	node_filter_json=excluded.node_filter_json,
	strict_guard=excluded.strict_guard,
	publish_mode=excluded.publish_mode,
	publish_host_id=excluded.publish_host_id,
	public_base_url=excluded.public_base_url,
	remote_dir=excluded.remote_dir,
	file_slug=excluded.file_slug,
	token_secret_ref=excluded.token_secret_ref,
	last_published_at=excluded.last_published_at,
	last_sha256=excluded.last_sha256,
	last_error=excluded.last_error,
	region_auto_groups=excluded.region_auto_groups,
	remote_quota_header_mode=excluded.remote_quota_header_mode,
	inject_remote_quota_nodes=excluded.inject_remote_quota_nodes,
	cloudflare_connector_id=excluded.cloudflare_connector_id,
	cloudflare_worker_name=excluded.cloudflare_worker_name,
	cloudflare_custom_domain=excluded.cloudflare_custom_domain,
	publish_version=excluded.publish_version,
	updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.TargetFormat, rec.RoutingProfileID, rec.NodeFilterJSON, boolToInt(rec.StrictGuard),
		rec.PublishMode, rec.PublishHostID, rec.PublicBaseURL, rec.RemoteDir, rec.FileSlug, rec.TokenSecretRef,
		rec.LastPublishedAt, rec.LastSHA256, rec.LastError,
		boolToInt(rec.RegionAutoGroups), strings.TrimSpace(rec.RemoteQuotaHeaderMode), boolToInt(rec.InjectRemoteQuotaNodes),
		strings.TrimSpace(rec.CloudflareConnectorID), strings.TrimSpace(rec.CloudflareWorkerName), strings.TrimSpace(rec.CloudflareCustomDomain), rec.PublishVersion,
		rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		return SubscriptionProfileRecord{}, err
	}
	return s.GetSubscriptionProfile(ctx, rec.ID)
}

func (s *Store) DeleteSubscriptionProfile(ctx context.Context, id string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM subscription_profiles WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSubscriptionProfileNotFound
	}
	return nil
}

// --- Publish Logs ---

func (s *Store) InsertPublishLog(ctx context.Context, v *vault.Vault, rec PublishLogRecord) (PublishLogRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return PublishLogRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "publog_" + uuid.NewString()[:12]
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if v != nil {
		rec.VerifyMessage = v.ScrubText(rec.VerifyMessage)
		rec.ErrorText = v.ScrubText(rec.ErrorText)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO subscription_publish_logs (
	id, profile_id, action, status, node_count, sha256, verify_status, verify_message, error_text, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.ProfileID, rec.Action, rec.Status, rec.NodeCount, rec.SHA256,
		rec.VerifyStatus, rec.VerifyMessage, rec.ErrorText, rec.CreatedAt,
	)
	return rec, err
}

func (s *Store) ListPublishLogs(ctx context.Context, profileID string, limit int) ([]PublishLogRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		rows *sql.Rows
		qerr error
	)
	if pid := strings.TrimSpace(profileID); pid != "" {
		rows, qerr = db.QueryContext(ctx, `
SELECT id, profile_id, action, status, node_count, sha256, verify_status, verify_message, error_text, created_at
FROM subscription_publish_logs WHERE profile_id = ? ORDER BY created_at DESC LIMIT ?`, pid, limit)
	} else {
		rows, qerr = db.QueryContext(ctx, `
SELECT id, profile_id, action, status, node_count, sha256, verify_status, verify_message, error_text, created_at
FROM subscription_publish_logs ORDER BY created_at DESC LIMIT ?`, limit)
	}
	if qerr != nil {
		return nil, qerr
	}
	defer rows.Close()
	out := make([]PublishLogRecord, 0)
	for rows.Next() {
		var r PublishLogRecord
		if err := rows.Scan(
			&r.ID, &r.ProfileID, &r.Action, &r.Status, &r.NodeCount, &r.SHA256,
			&r.VerifyStatus, &r.VerifyMessage, &r.ErrorText, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
