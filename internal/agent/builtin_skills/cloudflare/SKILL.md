---
name: cloudflare
description: Cloudflare v4 API playbook for DNS, Workers, Custom Domains, D1, KV, R2, Tunnels, SSL/Cache, and on-demand Markdown doc learning.
---

# Cloudflare API v4 Playbook (`cloudflare`)

## 1. Auth & Least-Privilege Red Lines
- **Base URL**: `https://api.cloudflare.com/client/v4` (`allowedHosts: ["api.cloudflare.com"]`)
- **Auth**: `Authorization: Bearer {{vault://connector/cloudflare}}` (custom API Token ~40 chars).
- **Pre-filled One-Click Token Setup URL** (share this whenever guiding Cloudflare setup or missing scopes): `https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm`
- **NEVER** use the 37-char Global API Key or ask for plaintext tokens in chat; direct users to the inline setup card or `/init cloudflare`.
- Sensitive response fields (`result.value`, `result.token`, `result.secret`) are auto-intercepted to `vault://ephemeral/`. Never echo Cloudflare Tunnel tokens returned by `/cfd_tunnel/{tunnel_id}/token`.

## 2. On-Demand Learning Principle (Large API Surface)
- Built-in presets intentionally cover RouteHelm's 36 core operational endpoints (Token, Accounts, Zones, DNS, SSL/Cache, Workers Scripts/Secrets/Subdomain/Custom Domains/Routes, D1, KV, R2, Tunnels) without bloating context with 1,500+ enterprise endpoints.
- Cloudflare docs (`https://developers.cloudflare.com/api/...`) natively return clean **Markdown** when fetched via `connector_doc_fetch` (`Accept: text/markdown`). If a user asks for a less-common product (Pages, WAF, Rulesets, Zero Trust, etc.), fetch only that product's Markdown doc on demand and save the learned endpoints incrementally.

## 3. Read-Only Checks (Auto-Run, Zero HITL)
1. **Verify token & expiry**: `GET /user/tokens/verify` -> check `result.status == "active"` and `result.expires_on`.
2. **Discover accounts & domains**: `GET /accounts?per_page=20`, `GET /zones?per_page=50`.
3. **DNS / SSL**: `GET /zones/{zone_id}/dns_records?per_page=100`, `GET /zones/{zone_id}/settings/ssl`.
4. **Workers / Custom Domains / Secrets / Routes**:
   - `GET /accounts/{account_id}/workers/scripts`
   - `GET /accounts/{account_id}/workers/scripts/{script_name}/secrets`
   - `GET /accounts/{account_id}/workers/subdomain`
   - `GET /accounts/{account_id}/workers/domains`
   - `GET /zones/{zone_id}/workers/routes`
5. **Storage & Tunnels**:
   - `GET /accounts/{account_id}/d1/database`
   - `GET /accounts/{account_id}/storage/kv/namespaces`
   - `GET /accounts/{account_id}/r2/buckets`
   - `GET /accounts/{account_id}/cfd_tunnel`

## 4. Mutating Operations (HITL Required)
- Always run the matching `GET` first so exact `zone_id`, `record_id`, `account_id`, or `domain_id` is verified before proposing a write:
  - DNS & Zone: `POST/PATCH/DELETE /zones/{zone_id}/dns_records`, `PATCH /zones/{zone_id}/settings/ssl`, `POST /zones/{zone_id}/purge_cache`.
  - Workers: `PUT/DELETE /accounts/{account_id}/workers/scripts/{script_name}`, `PUT .../secrets`, `POST /accounts/{account_id}/workers/subdomain`, `PUT/DELETE /accounts/{account_id}/workers/domains`, `POST/DELETE /zones/{zone_id}/workers/routes`.
  - D1 / KV / R2 / Tunnel: `POST/DELETE /accounts/{account_id}/d1/database`, `POST .../query`, `POST /accounts/{account_id}/storage/kv/namespaces`, `POST/DELETE /accounts/{account_id}/r2/buckets`, `POST /accounts/{account_id}/cfd_tunnel`.
- If a token gets `403` on `/accounts`, `/workers/scripts`, `/r2/buckets`, or `/cfd_tunnel`, report the exact missing scope cleanly instead of retrying in a loop.
- **Error semantics**: HTTP `401` or `result.status == "expired"|"disabled"` means token expired; HTTP `5xx` or timeouts mean transient network unreachability (never misreport as expired).
