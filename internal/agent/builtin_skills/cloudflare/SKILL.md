---
name: cloudflare
description: Cloudflare v4 API playbook for DNS, Workers, D1, KV, and token verification.
---

# Cloudflare API v4 Playbook (`cloudflare`)

## 1. Auth & Least-Privilege Red Lines
- **Base URL**: `https://api.cloudflare.com/client/v4` (`allowedHosts: ["api.cloudflare.com"]`)
- **Auth**: `Authorization: Bearer {{vault://connector/cloudflare}}` (custom API Token ~40 chars).
- **Pre-filled One-Click Token Setup URL** (share this whenever guiding Cloudflare setup or missing scopes): `https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_scripts%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22workers_routes%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22d1%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=RouteHelm`
- **NEVER** use the 37-char Global API Key or ask for plaintext tokens in chat; direct users to the inline setup card or `/init cloudflare`.
- Sensitive response fields (`result.value`, `result.token`, `result.secret`) are auto-intercepted to `vault://ephemeral/`.

## 2. Read-Only Checks (Auto-Run, Zero HITL)
1. **Verify token & expiry**: `GET /user/tokens/verify` -> check `result.status == "active"` and `result.expires_on`.
2. **Discover accounts**: `GET /accounts?per_page=20` -> extract `account_id`.
3. **Discover domains (zones)**: `GET /zones?per_page=50` -> extract `zone_id` and zone name.
4. **Inspect DNS records**: `GET /zones/{zone_id}/dns_records?per_page=100` (optional `type`, `name`).
5. **Inspect Workers / Routes / D1 / KV**:
   - `GET /accounts/{account_id}/workers/scripts`
   - `GET /accounts/{account_id}/workers/subdomain`
   - `GET /zones/{zone_id}/workers/routes`
   - `GET /accounts/{account_id}/d1/database`
   - `GET /accounts/{account_id}/storage/kv/namespaces`

## 3. Mutating Operations (HITL Required)
- Always run the matching `GET` first so exact `zone_id`, `record_id`, or `account_id` is verified before proposing a write:
  - DNS create/update/delete: `POST /zones/{zone_id}/dns_records`, `PATCH /zones/{zone_id}/dns_records/{record_id}`, `DELETE /zones/{zone_id}/dns_records/{record_id}`.
  - Workers / Routes: `PUT/DELETE /accounts/{account_id}/workers/scripts/{script_name}`, `POST /accounts/{account_id}/workers/subdomain`, `POST/DELETE /zones/{zone_id}/workers/routes`.
  - D1 / KV: `POST/DELETE /accounts/{account_id}/d1/database`, `POST /accounts/{account_id}/d1/database/{database_id}/query`, `POST /accounts/{account_id}/storage/kv/namespaces`.
- If a token has `Zone:DNS` but gets `403` on `/accounts` or `/workers/scripts`, report the missing `Account / Workers Scripts / Edit` & `Account / D1 / Edit` scopes cleanly instead of retrying in a loop.
- **Error semantics**: HTTP `401` or `result.status == "expired"|"disabled"` means token expired; HTTP `5xx` or timeouts mean transient network unreachability (never misreport as expired).
