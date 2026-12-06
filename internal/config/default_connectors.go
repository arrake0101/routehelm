package config

import (
	"net/url"
	"strings"
)

// BuiltinConnectorQuickAction defines a clickable follow-up prompt chip shown on ready connectors.
type BuiltinConnectorQuickAction struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	LabelEn string `json:"labelEn"`
	Prompt  string `json:"prompt"`
}

// BuiltinConnectorSpec defines an out-of-the-box external API connector blueprint used by
// SettingsService.ListConnectors, GetSetupInboxStatus, VerifyAndSaveConnectorKey, and ConnectorRuntime.
type BuiltinConnectorSpec struct {
	ID              string                        `json:"id"`
	Name            string                        `json:"name"`
	NameEn          string                        `json:"nameEn"`
	Category        string                        `json:"category"` // "vps_provider" | "dns_edge" | "proxy_provider"
	BaseURL         string                        `json:"baseUrl"`
	AllowedHosts    []string                      `json:"allowedHosts"`
	AuthType        string                        `json:"authType"`
	AuthDescription string                        `json:"authDescription,omitempty"`
	DefaultHeaders  map[string]string             `json:"defaultHeaders,omitempty"`
	SecretPaths     []string                      `json:"secretPaths,omitempty"`
	DocURL          string                        `json:"docUrl,omitempty"`
	PlaybookSkill   string                        `json:"playbookSkill,omitempty"`
	Endpoints       []ConnectorEndpoint           `json:"endpoints,omitempty"`
	VerifyEndpoint  string                        `json:"verifyEndpoint,omitempty"`
	Notes           string                        `json:"notes,omitempty"`
	Desc            string                        `json:"desc"`
	DescEn          string                        `json:"descEn"`
	ConsoleURL      string                        `json:"consoleUrl"`
	ConsoleLabel    string                        `json:"consoleLabel"`
	ConsoleLabelEn  string                        `json:"consoleLabelEn"`
	FormatHint      string                        `json:"formatHint"`
	FormatHintEn    string                        `json:"formatHintEn"`
	GuideSteps      []string                      `json:"guideSteps"`
	GuideStepsEn    []string                      `json:"guideStepsEn"`
	QuickActions    []BuiltinConnectorQuickAction `json:"quickActions"`
}

const (
	BuiltinConnectorNarwhal    = "narwhal-cloud"
	BuiltinConnectorCloudflare = "cloudflare"
	BuiltinConnectorWebshare   = "webshare"
)

// DefaultBuiltinConnectorSpecs returns fresh cloned copies of the 3 built-in connector blueprints
// (narwhal-cloud, cloudflare, webshare) with complete real API endpoints and Playbook Skills.
func DefaultBuiltinConnectorSpecs() []BuiltinConnectorSpec {
	return []BuiltinConnectorSpec{
		{
			ID:              BuiltinConnectorNarwhal,
			Name:            "独角鲸云",
			NameEn:          "Narwhal Cloud",
			Category:        "vps_provider",
			BaseURL:         "https://api.fuckip.me/api/v1",
			AllowedHosts:    []string{"api.fuckip.me"},
			AuthType:        "bearer",
			AuthDescription: "Authorization: Bearer {{vault://connector/narwhal-cloud}}",
			SecretPaths: []string{
				"data.credentials.password",
				"data.password",
				"data.root_password",
				"data.token",
				"data.api_key",
				"data.agent_token",
				"data.wg_client_private_key",
			},
			DocURL:         "https://api.fuckip.me/openapi.yaml",
			PlaybookSkill:  "narwhal-cloud",
			VerifyEndpoint: "GET /user/me",
			Notes:          "独角鲸云 V2.0 API：使用以 rnm_ 开头的长期 API Key（Bearer 鉴权）。严禁复制短期 JWT。拉取 VM 凭据与重置密码时敏感字段会自动拦截进 Vault；NAT 主机不可部署探针面板。",
			Endpoints: []ConnectorEndpoint{
				{Method: "GET", Path: "/user/me", Summary: "Get current account profile, email, and wallet balance", ResponseHint: "data.{id,email,balance,currency}"},
				{Method: "GET", Path: "/user/apikey", Summary: "Inspect current API key metadata (non-secret status)", ResponseHint: "data.{prefix,created_at,last_used_at}"},
				{Method: "GET", Path: "/plans", Summary: "List purchasable VPS/NAT plans and stock availability", ParamsHint: "region?,category?", ResponseHint: "data[].{id,name,region,cpu,ram_mb,disk_gb,price,stock}"},
				{Method: "GET", Path: "/plans/{id}", Summary: "Inspect detailed specifications and billing cycles for a plan", ParamsHint: "path: id", ResponseHint: "data.{id,name,specs,pricing}"},
				{Method: "GET", Path: "/vms", Summary: "List all owned VPS/NAT instances and runtime statuses", ParamsHint: "status?,page?,per_page?", ResponseHint: "data[].{id,name,status,ip,ipv6,network_mode,region,expires_at}"},
				{Method: "POST", Path: "/vms", Summary: "Provision a new VPS/NAT instance (HITL required; billable)", ParamsHint: "body: {plan_id,os_id,billing_cycle,hostname?}", ResponseHint: "data.{id,status,credentials.password->vault}"},
				{Method: "GET", Path: "/vms/{id}", Summary: "Inspect single VM details, IP, NAT ports, and credentials", ParamsHint: "path: id", ResponseHint: "data.{id,ip,ssh_port,credentials.password->vault}"},
				{Method: "DELETE", Path: "/vms/{id}", Summary: "Destroy/cancel a VM instance (HIGH RISK HITL required)", ParamsHint: "path: id", ResponseHint: "data.{deleted,refund_amount}"},
				{Method: "GET", Path: "/vms/{id}/refund-preview", Summary: "Preview prorated refund amount before canceling a VM", ParamsHint: "path: id", ResponseHint: "data.{eligible,refund_amount,reason}"},
				{Method: "POST", Path: "/vms/{id}/renew", Summary: "Renew VM subscription period (HITL required; billable)", ParamsHint: "path: id; body: {months|billing_cycle}", ResponseHint: "data.{id,expires_at,charged}"},
				{Method: "PATCH", Path: "/vms/{id}/auto-renew", Summary: "Toggle auto-renewal on a VM instance", ParamsHint: "path: id; body: {enabled:bool}", ResponseHint: "data.{id,auto_renew}"},
				{Method: "POST", Path: "/vms/{id}/start", Summary: "Power on a stopped VM instance", ParamsHint: "path: id", ResponseHint: "data.{status}"},
				{Method: "POST", Path: "/vms/{id}/stop", Summary: "Gracefully stop a running VM instance", ParamsHint: "path: id", ResponseHint: "data.{status}"},
				{Method: "POST", Path: "/vms/{id}/restart", Summary: "Reboot a VM instance", ParamsHint: "path: id", ResponseHint: "data.{status}"},
				{Method: "POST", Path: "/vms/{id}/reset-password", Summary: "Reset VM root SSH password (returned password intercepted into Vault)", ParamsHint: "path: id", ResponseHint: "data.credentials.password->vault://ephemeral/"},
				{Method: "POST", Path: "/vms/{id}/reinstall", Summary: "Reinstall VM operating system (DESTRUCTIVE HITL required)", ParamsHint: "path: id; body: {os_id}", ResponseHint: "data.{status,credentials.password->vault}"},
				{Method: "GET", Path: "/vms/{id}/port-forwards", Summary: "List NAT TCP/UDP port forwarding rules for a VM", ParamsHint: "path: id", ResponseHint: "data[].{id,protocol,external_port,internal_port}"},
				{Method: "POST", Path: "/vms/{id}/port-forwards", Summary: "Create a NAT port forwarding rule on a VM", ParamsHint: "path: id; body: {protocol,external_port?,internal_port}", ResponseHint: "data.{id,external_port,internal_port}"},
				{Method: "DELETE", Path: "/vms/{id}/port-forwards/{rule_id}", Summary: "Delete a NAT port forwarding rule", ParamsHint: "path: id, rule_id", ResponseHint: "data.{deleted}"},
				{Method: "GET", Path: "/ip-resources", Summary: "List owned IPv4/IPv6/NAT IP resources and egress status", ResponseHint: "data[].{ip,type,vm_id,region}"},
				{Method: "GET", Path: "/tickets", Summary: "List support tickets and their current statuses", ParamsHint: "status?", ResponseHint: "data[].{id,subject,status,updated_at}"},
				{Method: "POST", Path: "/tickets", Summary: "Create a new support ticket (HITL required)", ParamsHint: "body: {subject,content,vm_id?}", ResponseHint: "data.{id,status}"},
			},
			Desc:           "同步 VPS 主机与 NAT 映射端口、查余额与实例状态",
			DescEn:         "Sync VPS hosts & NAT port mappings, inspect account balance and plans",
			ConsoleURL:     "https://fuckip.me",
			ConsoleLabel:   "打开独角鲸云控制台",
			ConsoleLabelEn: "Open Narwhal Cloud Console",
			FormatHint:     "以 rnm_ 开头的长期 API Key（请勿复制浏览器 Cookie 或短期登录 JWT）",
			FormatHintEn:   "Long-lived API Key starting with rnm_ (do not paste browser cookies or login JWTs)",
			GuideSteps: []string{
				"登录独角鲸云控制台 → 点击右上角「个人资料 → API Key」。",
				"复制以 rnm_ 开头的长期密钥（如尚未创建，点击「生成 API Key」）。",
				"粘贴到下方输入栏，系统会通过 GET /user/me 只读验通；后续拉取主机返回的 SSH 密码会自动拦截封存进本地 Vault。",
			},
			GuideStepsEn: []string{
				"Sign in to Narwhal Cloud Console -> open Profile -> API Key in the top-right menu.",
				"Copy the long-lived API Key starting with rnm_ (or click Generate API Key if none exists).",
				"Paste it below for read-only verification via GET /user/me; SSH passwords returned later are auto-intercepted into Vault.",
			},
			QuickActions: []BuiltinConnectorQuickAction{
				{
					ID:      "sync-vps",
					Label:   "同步 VPS 与 NAT 端口",
					LabelEn: "Sync VPS & NAT Ports",
					Prompt:  "请使用 narwhal-cloud 连接器查询 /vms 实例列表与 /vms/{id}/port-forwards 端口映射，并汇总哪些主机尚未导入 RouteHelm。",
				},
				{
					ID:      "check-balance",
					Label:   "查看余额与实例",
					LabelEn: "Inspect Balance & Instances",
					Prompt:  "请使用 narwhal-cloud 连接器查询 /user/me 账户余额与 /vms 实例状态。",
				},
			},
		},
		{
			ID:              BuiltinConnectorCloudflare,
			Name:            "Cloudflare",
			NameEn:          "Cloudflare",
			Category:        "dns_edge",
			BaseURL:         "https://api.cloudflare.com/client/v4",
			AllowedHosts:    []string{"api.cloudflare.com"},
			AuthType:        "bearer",
			AuthDescription: "Authorization: Bearer {{vault://connector/cloudflare}}",
			SecretPaths: []string{
				"result.value",
				"result.token",
				"result.secret",
			},
			DocURL:         "https://developers.cloudflare.com/api/",
			PlaybookSkill:  "cloudflare",
			VerifyEndpoint: "GET /user/tokens/verify",
			Notes:          "Cloudflare API v4（Bearer 自定义最小权限 Token，严禁使用 37 位 Global API Key）。默认预置 DNS / Workers / 自定义域名 / Secrets / D1 / KV / R2 / Tunnel / SSL / 缓存清理高频接口；Cloudflare 官方文档支持直接返回 Markdown，遇到其余冷门产品接口时按需调用 connector_doc_fetch 现学现存即可，无需一次性灌入全部接口。",
			Endpoints: []ConnectorEndpoint{
				{Method: "GET", Path: "/user/tokens/verify", Summary: "Verify API Token active status and expiration timestamp", ResponseHint: "result.{id,status,expires_on}"},
				{Method: "GET", Path: "/accounts", Summary: "List Cloudflare accounts accessible to this token", ParamsHint: "page?,per_page?", ResponseHint: "result[].{id,name}"},
				{Method: "GET", Path: "/zones", Summary: "List DNS zones (domains) accessible to this token", ParamsHint: "name?,status?,page?,per_page?", ResponseHint: "result[].{id,name,status,account.id}"},
				{Method: "GET", Path: "/zones/{zone_id}/dns_records", Summary: "List DNS records in a zone", ParamsHint: "path: zone_id; query: type?,name?,content?,page?,per_page?", ResponseHint: "result[].{id,type,name,content,proxied,ttl}"},
				{Method: "POST", Path: "/zones/{zone_id}/dns_records", Summary: "Create a DNS record in a zone (HITL required)", ParamsHint: "path: zone_id; body: {type,name,content,ttl?,proxied?}", ResponseHint: "result.{id,type,name,content,proxied}"},
				{Method: "PATCH", Path: "/zones/{zone_id}/dns_records/{record_id}", Summary: "Partially update an existing DNS record (HITL required)", ParamsHint: "path: zone_id, record_id; body: {type?,name?,content?,ttl?,proxied?}", ResponseHint: "result.{id,name,content,proxied}"},
				{Method: "DELETE", Path: "/zones/{zone_id}/dns_records/{record_id}", Summary: "Delete a DNS record from a zone (HITL required)", ParamsHint: "path: zone_id, record_id", ResponseHint: "result.{id}"},
				{Method: "GET", Path: "/zones/{zone_id}/settings/ssl", Summary: "Read SSL/TLS encryption mode for a zone", ParamsHint: "path: zone_id", ResponseHint: "result.{id:'ssl',value:'off|flexible|full|strict'}"},
				{Method: "PATCH", Path: "/zones/{zone_id}/settings/ssl", Summary: "Update SSL/TLS encryption mode for a zone (HITL required)", ParamsHint: "path: zone_id; body: {value:'flexible|full|strict'}", ResponseHint: "result.{id,value}"},
				{Method: "POST", Path: "/zones/{zone_id}/purge_cache", Summary: "Purge cached assets on a zone (HITL required)", ParamsHint: "path: zone_id; body: {purge_everything:true} | {files:[...]}", ResponseHint: "result.{id}"},
				{Method: "GET", Path: "/accounts/{account_id}/workers/scripts", Summary: "List Workers scripts deployed in an account", ParamsHint: "path: account_id", ResponseHint: "result[].{id,etag,modified_on}"},
				{Method: "GET", Path: "/accounts/{account_id}/workers/scripts/{script_name}", Summary: "Inspect a deployed Worker script", ParamsHint: "path: account_id, script_name", ResponseHint: "script source / metadata"},
				{Method: "PUT", Path: "/accounts/{account_id}/workers/scripts/{script_name}", Summary: "Upload or update a Workers script (HITL required)", ParamsHint: "path: account_id, script_name; multipart or JS module body", ResponseHint: "result.{id,etag}"},
				{Method: "DELETE", Path: "/accounts/{account_id}/workers/scripts/{script_name}", Summary: "Delete a Workers script (HITL required)", ParamsHint: "path: account_id, script_name", ResponseHint: "success:true"},
				{Method: "GET", Path: "/accounts/{account_id}/workers/scripts/{script_name}/secrets", Summary: "List secret names bound to a Worker script", ParamsHint: "path: account_id, script_name", ResponseHint: "result[].{name,type}"},
				{Method: "PUT", Path: "/accounts/{account_id}/workers/scripts/{script_name}/secrets", Summary: "Set or rotate an encrypted secret on a Worker script (HITL required)", ParamsHint: "path: account_id, script_name; body: {name,text,type:'secret_text'}", ResponseHint: "result.{name,type}"},
				{Method: "GET", Path: "/accounts/{account_id}/workers/subdomain", Summary: "Read account workers.dev subdomain", ParamsHint: "path: account_id", ResponseHint: "result.{subdomain}"},
				{Method: "POST", Path: "/accounts/{account_id}/workers/subdomain", Summary: "Register or update account workers.dev subdomain (HITL required)", ParamsHint: "path: account_id; body: {subdomain}", ResponseHint: "result.{subdomain}"},
				{Method: "GET", Path: "/accounts/{account_id}/workers/domains", Summary: "List Workers custom domains attached to an account", ParamsHint: "path: account_id; query: zone_id?,hostname?,service?", ResponseHint: "result[].{id,hostname,service,zone_id,environment}"},
				{Method: "PUT", Path: "/accounts/{account_id}/workers/domains", Summary: "Attach a custom domain to a Worker script (HITL required)", ParamsHint: "path: account_id; body: {hostname,service,zone_id,environment:'production'}", ResponseHint: "result.{id,hostname,service}"},
				{Method: "DELETE", Path: "/accounts/{account_id}/workers/domains/{domain_id}", Summary: "Detach a custom domain from a Worker script (HITL required)", ParamsHint: "path: account_id, domain_id", ResponseHint: "success:true"},
				{Method: "GET", Path: "/zones/{zone_id}/workers/routes", Summary: "List Workers custom routes attached to a zone", ParamsHint: "path: zone_id", ResponseHint: "result[].{id,pattern,script}"},
				{Method: "POST", Path: "/zones/{zone_id}/workers/routes", Summary: "Create a Workers route on a zone (HITL required)", ParamsHint: "path: zone_id; body: {pattern,script}", ResponseHint: "result.{id,pattern,script}"},
				{Method: "DELETE", Path: "/zones/{zone_id}/workers/routes/{route_id}", Summary: "Delete a Workers route from a zone (HITL required)", ParamsHint: "path: zone_id, route_id", ResponseHint: "result.{id}"},
				{Method: "GET", Path: "/accounts/{account_id}/d1/database", Summary: "List D1 databases in an account", ParamsHint: "path: account_id; query: name?,page?,per_page?", ResponseHint: "result[].{uuid,name,created_at}"},
				{Method: "POST", Path: "/accounts/{account_id}/d1/database", Summary: "Create a new D1 database (HITL required)", ParamsHint: "path: account_id; body: {name}", ResponseHint: "result.{uuid,name}"},
				{Method: "DELETE", Path: "/accounts/{account_id}/d1/database/{database_id}", Summary: "Delete a D1 database (DESTRUCTIVE HITL required)", ParamsHint: "path: account_id, database_id", ResponseHint: "success:true"},
				{Method: "POST", Path: "/accounts/{account_id}/d1/database/{database_id}/query", Summary: "Execute parameterized SQL query against a D1 database (HITL required)", ParamsHint: "path: account_id, database_id; body: {sql,params?}", ResponseHint: "result[].{results,success,meta}"},
				{Method: "GET", Path: "/accounts/{account_id}/storage/kv/namespaces", Summary: "List Workers KV namespaces in an account", ParamsHint: "path: account_id; query: page?,per_page?", ResponseHint: "result[].{id,title}"},
				{Method: "POST", Path: "/accounts/{account_id}/storage/kv/namespaces", Summary: "Create a Workers KV namespace (HITL required)", ParamsHint: "path: account_id; body: {title}", ResponseHint: "result.{id,title}"},
				{Method: "GET", Path: "/accounts/{account_id}/r2/buckets", Summary: "List R2 object storage buckets in an account", ParamsHint: "path: account_id", ResponseHint: "result.buckets[].{name,creation_date,location}"},
				{Method: "POST", Path: "/accounts/{account_id}/r2/buckets", Summary: "Create an R2 bucket (HITL required)", ParamsHint: "path: account_id; body: {name,locationHint?}", ResponseHint: "result.{name,creation_date}"},
				{Method: "DELETE", Path: "/accounts/{account_id}/r2/buckets/{bucket_name}", Summary: "Delete an empty R2 bucket (DESTRUCTIVE HITL required)", ParamsHint: "path: account_id, bucket_name", ResponseHint: "success:true"},
				{Method: "GET", Path: "/accounts/{account_id}/cfd_tunnel", Summary: "List Cloudflare Tunnels in an account (useful for NAT hosts)", ParamsHint: "path: account_id; query: is_deleted?,name?", ResponseHint: "result[].{id,name,status,connections}"},
				{Method: "POST", Path: "/accounts/{account_id}/cfd_tunnel", Summary: "Create a Cloudflare Tunnel (HITL required)", ParamsHint: "path: account_id; body: {name,config_src:'cloudflare'}", ResponseHint: "result.{id,name,token->vault}"},
				{Method: "GET", Path: "/accounts/{account_id}/cfd_tunnel/{tunnel_id}/token", Summary: "Read Cloudflare Tunnel run token (auto-intercepted to Vault)", ParamsHint: "path: account_id, tunnel_id", ResponseHint: "result->vault://ephemeral/"},
			},
			Desc:           "管理名下域名 DNS 解析、部署探针面板到 Workers/D1、绑定订阅域名",
			DescEn:         "Manage domain DNS records, deploy Probe Hub to Workers/D1, and bind subscription domains",
			ConsoleURL:     "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm",
			ConsoleLabel:   "一键打开 Cloudflare 预填授权页",
			ConsoleLabelEn: "Open Pre-filled Cloudflare Token Setup",
			FormatHint:     "约 40 位自定义 API Token（请勿填 37 位 Global API Key 或账号密码）",
			FormatHintEn:   "~40-char custom API Token (do not use 37-char Global API Key or account password)",
			GuideSteps: []string{
				"点击下方「一键打开 Cloudflare 预填授权页」，将在系统默认浏览器中打开已预勾好 DNS、Workers、D1 最小权限的创建页。",
				"核对权限后点击 Continue to summary → Create Token，Token 仅显示一次，立即复制。",
				"将复制的 API Token 粘贴到下方输入框，系统会自动只读验通并加密封存进本地 Vault。",
			},
			GuideStepsEn: []string{
				"Click \"Open Pre-filled Cloudflare Token Setup\" below to open the Cloudflare token page in your default browser with minimal DNS, Workers, and D1 permissions pre-selected.",
				"Review the pre-checked permissions, click Continue to summary -> Create Token, and copy the token immediately.",
				"Paste the API Token below for read-only verification and encrypted storage in your local Vault.",
			},
			QuickActions: []BuiltinConnectorQuickAction{
				{
					ID:      "list-zones",
					Label:   "查看名下域名",
					LabelEn: "List Domains (Zones)",
					Prompt:  "请使用 cloudflare 连接器列出我名下可管理的域名（GET /zones）及其当前状态。",
				},
				{
					ID:      "manage-dns",
					Label:   "新增/更新 DNS",
					LabelEn: "Add / Update DNS",
					Prompt:  "请通过 cloudflare 连接器帮我查看并管理域名 DNS 解析记录，先列出域名和现有记录。",
				},
				{
					ID:      "deploy-probe-cf",
					Label:   "部署探针面板到 CF",
					LabelEn: "Deploy Probe Hub to CF",
					Prompt:  "请检查我的 Cloudflare Workers/D1 权限并协助将探针监控面板部署到 Cloudflare。",
				},
			},
		},
		{
			ID:              BuiltinConnectorWebshare,
			Name:            "Webshare",
			NameEn:          "Webshare",
			Category:        "proxy_provider",
			BaseURL:         "https://proxy.webshare.io/api/v2",
			AllowedHosts:    []string{"proxy.webshare.io"},
			AuthType:        "header",
			AuthDescription: "Authorization: Token {{vault://connector/webshare}}",
			DefaultHeaders: map[string]string{
				"Authorization": "Token {{vault://connector/webshare}}",
			},
			SecretPaths: []string{
				"results[].password",
				"results[].key",
				"key",
				"password",
				"proxy_password",
				"token",
				"proxy_list_download_token",
			},
			DocURL:         "https://apidocs.webshare.io/",
			PlaybookSkill:  "webshare",
			VerifyEndpoint: "GET /proxy/config/",
			Notes:          "Webshare API v2 全量实用接口已预置；强制使用请求头 Authorization: Token {{vault://connector/webshare}}（禁止改为 Bearer）。响应中的 results[].password、proxy_list_download_token、key 会自动拦截入 Vault；住宅代理入池必须默认绑定中转组（__relay_group__），严禁明文直连暴露。",
			Endpoints: []ConnectorEndpoint{
				{Method: "GET", Path: "/profile/", Summary: "Read Webshare user profile and account metadata", ResponseHint: "{id,email,first_name,last_name,created_at}"},
				{Method: "GET", Path: "/proxy/config/", Summary: "Read Webshare proxy account config, IP whitelist, and download token", ResponseHint: "{id,username,authorized_ips,countries,proxy_list_download_token->vault}"},
				{Method: "PATCH", Path: "/proxy/config/", Summary: "Update Webshare proxy configuration (e.g. auto-replace flags; HITL required)", ParamsHint: "body: {authorized_ips?,...}", ResponseHint: "{id,authorized_ips}"},
				{Method: "GET", Path: "/proxy/list/", Summary: "List allocated static residential/datacenter proxies with pagination", ParamsHint: "mode=direct|backbone (required), page?, page_size?, country_code__in?, valid?", ResponseHint: "results[].{id,username,password->vault,proxy_address,port,country_code,city_name,valid}"},
				{Method: "GET", Path: "/proxy/list/download/{token}/{country_codes}/{protocol}/{authentication_method}/{endpoint_mode}/", Summary: "Download formatted proxy list text using download token", ParamsHint: "path: token, country_codes (e.g. -), protocol (any), authentication_method (username), endpoint_mode (direct|backbone)", ResponseHint: "text/plain ip:port:user:pass list"},
				{Method: "GET", Path: "/proxy/replacement/", Summary: "List recent proxy IP replacement jobs", ParamsHint: "page?, page_size?", ResponseHint: "results[].{id,state,proxies_removed,proxies_added,created_at}"},
				{Method: "POST", Path: "/proxy/replacement/", Summary: "Replace invalid or high-risk proxy IPs (HITL required)", ParamsHint: "body: {to_replace:{type:'ip_address',ip_addresses:[...]},replace_with:[{type:'country',country_code:'US',count:1}],dry_run?:bool}", ResponseHint: "{id,state,proxies_removed,proxies_added}"},
				{Method: "GET", Path: "/proxy/replacement/{id}/", Summary: "Check status of a proxy replacement job by ID", ParamsHint: "path: id", ResponseHint: "{id,state,proxies_removed,proxies_added}"},
				{Method: "GET", Path: "/proxy/replaced/", Summary: "List historically replaced proxy endpoints", ParamsHint: "page?, page_size?", ResponseHint: "results[].{proxy,replaced_with,reason,created_at}"},
				{Method: "GET", Path: "/proxy/ipauthorization/", Summary: "List whitelisted IPs allowed to connect without username/password", ParamsHint: "page?, page_size?", ResponseHint: "results[].{id,ip_address,created_at}"},
				{Method: "POST", Path: "/proxy/ipauthorization/", Summary: "Add an IP address to proxy IP whitelist (HITL required)", ParamsHint: "body: {ip_address}", ResponseHint: "{id,ip_address}"},
				{Method: "DELETE", Path: "/proxy/ipauthorization/{id}/", Summary: "Remove an IP address from proxy IP whitelist (HITL required)", ParamsHint: "path: id", ResponseHint: "204 No Content"},
				{Method: "GET", Path: "/proxy/stats/", Summary: "Inspect proxy usage statistics and bandwidth consumption", ParamsHint: "timestamp__gte?, timestamp__lte?", ResponseHint: "{bandwidth_total,requests_total,error_reasons}"},
				{Method: "GET", Path: "/proxy/status/", Summary: "Check proxy pool operational health and status", ResponseHint: "{status,valid_proxies}"},
				{Method: "GET", Path: "/subscription/plan/", Summary: "Inspect active Webshare subscription plan, bandwidth, and replacement quota", ResponseHint: "results[].{id,proxy_count,bandwidth_limit,proxy_replacements_available}"},
				{Method: "GET", Path: "/subscription/available_assets/", Summary: "Inspect available proxy countries and inventory pools", ResponseHint: "{countries,asns}"},
				{Method: "GET", Path: "/subscription/pricing/", Summary: "Query Webshare plan pricing calculator", ParamsHint: "proxy_count?,bandwidth_limit?,proxy_type?", ResponseHint: "{price,currency}"},
				{Method: "GET", Path: "/apikey/", Summary: "List Webshare API keys (key values auto-intercepted into Vault)", ResponseHint: "results[].{id,label,key->vault,created_at}"},
			},
			Desc:           "拉取静态住宅代理（自动绑定中转组），解锁严选流媒体与 AI 槽位",
			DescEn:         "Pull static residential proxies (auto-bound to relay groups) for strict AI & streaming slots",
			ConsoleURL:     "https://dashboard.webshare.io/userapi/keys",
			ConsoleLabel:   "打开 Webshare API Keys 页面",
			ConsoleLabelEn: "Open Webshare API Keys",
			FormatHint:     "纯字母数字 API Token（请勿粘贴 http://user:pass@ip:port 单条代理链接）",
			FormatHintEn:   "Alphanumeric API Token (do not paste an http://user:pass@ip:port proxy URL)",
			GuideSteps: []string{
				"登录 Webshare 后台 → 左侧导航点击 API → Keys。",
				"复制页面上方的 API Token（如果还没有，点击 Create New Key 创建）。",
				"将 API Token 粘贴到下方；后续拉取住宅代理时，响应中的代理密码会自动拦截进本地 Vault，入池默认绑定中转组。",
			},
			GuideStepsEn: []string{
				"Sign in to Webshare Dashboard -> open API -> Keys in the left sidebar.",
				"Copy your API Token (or click Create New Key if none exists yet).",
				"Paste the API Token below; proxy passwords fetched later are auto-intercepted into Vault and bound to relay groups.",
			},
			QuickActions: []BuiltinConnectorQuickAction{
				{
					ID:      "sync-proxies",
					Label:   "同步住宅代理到节点池",
					LabelEn: "Sync Residential Proxies",
					Prompt:  "请使用 webshare 连接器调用 GET /proxy/list/?mode=direct 拉取我的静态住宅代理列表（响应密码自动封存进 Vault），并汇总准备同步到节点池且默认绑定中转组。",
				},
				{
					ID:      "check-quota",
					Label:   "查看配额",
					LabelEn: "Check Plan & Quota",
					Prompt:  "请使用 webshare 连接器查询 GET /proxy/config/ 与 GET /subscription/plan/ 的当前配置、带宽与剩余替换配额。",
				},
				{
					ID:      "replace-ip",
					Label:   "更换失效 IP",
					LabelEn: "Replace Bad Proxy IP",
					Prompt:  "请使用 webshare 连接器检查当前住宅代理列表与可替换配额，协助更换不可用的代理 IP。",
				},
			},
		},
	}
}

// FindBuiltinConnectorSpec looks up one of the 3 canonical built-in connector specs by exact ID.
func FindBuiltinConnectorSpec(id string) (BuiltinConnectorSpec, bool) {
	clean := strings.ToLower(strings.TrimSpace(id))
	if clean == "" {
		return BuiltinConnectorSpec{}, false
	}
	for _, spec := range DefaultBuiltinConnectorSpecs() {
		if spec.ID == clean {
			return spec, true
		}
	}
	return BuiltinConnectorSpec{}, false
}

// IsBuiltinConnectorID reports whether id matches one of the 3 canonical built-in connectors.
func IsBuiltinConnectorID(id string) bool {
	_, ok := FindBuiltinConnectorSpec(id)
	return ok
}

// MatchBuiltinConnectorFamily matches an exact built-in ID, a suffixed multi-account copy
// (e.g. "cloudflare-2"), or a connector whose baseUrl targets a built-in API host.
func MatchBuiltinConnectorFamily(id, baseURL string) (BuiltinConnectorSpec, bool) {
	cleanID := strings.ToLower(strings.TrimSpace(id))
	specs := DefaultBuiltinConnectorSpecs()
	for _, spec := range specs {
		if cleanID == spec.ID {
			return spec, true
		}
	}
	for _, spec := range specs {
		if strings.HasPrefix(cleanID, spec.ID+"-") {
			return spec, true
		}
	}
	if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil && u.Hostname() != "" {
		h := strings.ToLower(strings.TrimSpace(u.Hostname()))
		for _, spec := range specs {
			for _, ah := range spec.AllowedHosts {
				if strings.EqualFold(h, ah) {
					return spec, true
				}
			}
		}
	}
	return BuiltinConnectorSpec{}, false
}

// MergeBuiltinConnectors merges the 3 canonical built-in presets with user-persisted connectors
// for Settings -> Connectors (`SettingsService.ListConnectors`) and runtime inspection:
//   - Built-ins appear first in canonical order (`narwhal-cloud`, `cloudflare`, `webshare`) with Builtin=true.
//   - User-persisted built-in records keep their SecretRef, Name, Enabled, health metadata, and custom
//     endpoints/playbook/notes intact, backfilling missing PlaybookSkill/Endpoints/Notes/SecretPaths from spec.
//   - Unconfigured built-ins appear immediately with Builtin=true, Enabled=false, SecretRef="",
//     HealthStatus="unconfigured", full Endpoints, PlaybookSkill, SecretPaths, DocURL, and Notes.
//   - Additional custom/multi-account connectors (e.g. `cloudflare-2`) are appended with Builtin=false.
func MergeBuiltinConnectors(persisted []ConnectorConfig) []ConnectorConfig {
	byID := make(map[string]ConnectorConfig, len(persisted))
	for _, c := range persisted {
		byID[strings.ToLower(strings.TrimSpace(c.ID))] = c
	}

	specs := DefaultBuiltinConnectorSpecs()
	seen := make(map[string]bool, len(specs)+len(persisted))
	out := make([]ConnectorConfig, 0, len(specs)+len(persisted))

	for _, spec := range specs {
		seen[spec.ID] = true
		if ex, ok := byID[spec.ID]; ok {
			merged := BuildConnectorConfigFromBuiltin(spec, ex.ID, ex.Name, ex.SecretRef, &ex)
			merged.Builtin = true
			merged.Enabled = ex.Enabled
			merged.HealthStatus = ex.HealthStatus
			if merged.HealthStatus == "" {
				if strings.TrimSpace(merged.SecretRef) != "" {
					merged.HealthStatus = "ready"
				} else {
					merged.HealthStatus = "unconfigured"
				}
			}
			merged.AccountLabel = ex.AccountLabel
			merged.Scopes = append([]string(nil), ex.Scopes...)
			merged.MissingScopes = append([]string(nil), ex.MissingScopes...)
			merged.ExpiresOn = ex.ExpiresOn
			merged.LastVerifiedAt = ex.LastVerifiedAt
			merged.LastError = ex.LastError
			merged.KeyFingerprint = ex.KeyFingerprint
			merged.KeyVersion = ex.KeyVersion
			out = append(out, merged)
		} else {
			unconf := BuildConnectorConfigFromBuiltin(spec, spec.ID, spec.Name, "", nil)
			unconf.Builtin = true
			unconf.Enabled = false
			unconf.HealthStatus = "unconfigured"
			out = append(out, unconf)
		}
	}

	for _, c := range persisted {
		cid := strings.ToLower(strings.TrimSpace(c.ID))
		if cid == "" || seen[cid] {
			continue
		}
		seen[cid] = true
		cp := c
		cp.Builtin = false
		if cp.HealthStatus == "" && strings.TrimSpace(cp.SecretRef) != "" {
			cp.HealthStatus = "ready"
		}
		out = append(out, cp)
	}
	return out
}

// BuildConnectorConfigFromBuiltin constructs a ConnectorConfig for a built-in spec (or secondary
// multi-account copy when targetID != spec.ID), preserving existing user endpoints/playbook/docUrl/notes
// whenever existing is non-nil.
func BuildConnectorConfigFromBuiltin(spec BuiltinConnectorSpec, targetID, targetName, secretRef string, existing *ConnectorConfig) ConnectorConfig {
	id := strings.ToLower(strings.TrimSpace(targetID))
	if id == "" {
		id = spec.ID
	}
	name := strings.TrimSpace(targetName)
	if name == "" {
		if existing != nil && strings.TrimSpace(existing.Name) != "" {
			name = existing.Name
		} else {
			name = spec.Name
		}
	}
	ref := strings.TrimSpace(secretRef)
	if ref == "" && existing != nil {
		ref = strings.TrimSpace(existing.SecretRef)
	}

	var defaultHeaders map[string]string
	if len(spec.DefaultHeaders) > 0 {
		defaultHeaders = make(map[string]string, len(spec.DefaultHeaders))
		origPlaceholder := "{{vault://connector/" + spec.ID + "}}"
		nextPlaceholder := "{{vault://connector/" + id + "}}"
		if ref != "" {
			nextPlaceholder = "{{" + ref + "}}"
		}
		for k, v := range spec.DefaultHeaders {
			defaultHeaders[k] = strings.ReplaceAll(v, origPlaceholder, nextPlaceholder)
		}
	}
	if existing != nil && len(existing.DefaultHeaders) > 0 {
		if defaultHeaders == nil {
			defaultHeaders = make(map[string]string, len(existing.DefaultHeaders))
		}
		for k, v := range existing.DefaultHeaders {
			if _, exists := defaultHeaders[k]; !exists {
				defaultHeaders[k] = v
			}
		}
	}

	out := ConnectorConfig{
		ID:              id,
		Name:            name,
		Builtin:         id == spec.ID,
		BaseURL:         spec.BaseURL,
		AllowedHosts:    append([]string(nil), spec.AllowedHosts...),
		AuthType:        spec.AuthType,
		AuthDescription: strings.ReplaceAll(spec.AuthDescription, "vault://connector/"+spec.ID, "vault://connector/"+id),
		DefaultHeaders:  defaultHeaders,
		SecretRef:       ref,
		SecretPaths:     append([]string(nil), spec.SecretPaths...),
		DocURL:          spec.DocURL,
		PlaybookSkill:   spec.PlaybookSkill,
		Endpoints:       append([]ConnectorEndpoint(nil), spec.Endpoints...),
		Enabled:         ref != "",
		Notes:           spec.Notes,
	}

	if existing != nil {
		if strings.TrimSpace(existing.BaseURL) != "" {
			out.BaseURL = strings.TrimSpace(existing.BaseURL)
		}
		if len(existing.AllowedHosts) > 0 {
			out.AllowedHosts = append([]string(nil), existing.AllowedHosts...)
		}
		if strings.TrimSpace(existing.AuthType) != "" {
			out.AuthType = strings.TrimSpace(existing.AuthType)
		}
		if strings.TrimSpace(existing.AuthDescription) != "" {
			out.AuthDescription = strings.TrimSpace(existing.AuthDescription)
		}
		if strings.TrimSpace(existing.DocURL) != "" {
			out.DocURL = strings.TrimSpace(existing.DocURL)
		}
		if strings.TrimSpace(existing.PlaybookSkill) != "" {
			out.PlaybookSkill = strings.TrimSpace(existing.PlaybookSkill)
		}
		if len(existing.Endpoints) > 0 {
			// Preserve existing user-learned endpoints while keeping built-in defaults available.
			merged := make([]ConnectorEndpoint, 0, len(existing.Endpoints)+len(spec.Endpoints))
			merged = append(merged, spec.Endpoints...)
			merged = append(merged, existing.Endpoints...)
			out.Endpoints = NormalizeConnectorEndpoints(merged)
		}
		if len(existing.SecretPaths) > 0 {
			mergedPaths := make([]string, 0, len(spec.SecretPaths)+len(existing.SecretPaths))
			mergedPaths = append(mergedPaths, spec.SecretPaths...)
			mergedPaths = append(mergedPaths, existing.SecretPaths...)
			out.SecretPaths = normalizeStringList(mergedPaths)
		}
		if strings.TrimSpace(existing.Notes) != "" {
			out.Notes = existing.Notes
		}
		out.CreatedAt = existing.CreatedAt
		out.UpdatedAt = existing.UpdatedAt
	}

	return out
}
