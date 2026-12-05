---
name: webshare
description: Webshare v2 residential proxy API playbook (Token auth, list, replace, mandatory relay detour).
---

# Webshare API v2 Playbook (`webshare`)

## 1. Auth Quirk & Security Red Lines
- **Base URL**: `https://proxy.webshare.io/api/v2` (`allowedHosts: ["proxy.webshare.io"]`)
- **CRITICAL Auth Header**: `Authorization: Token {{vault://connector/webshare}}` — **NEVER use `Bearer`!**
- **Do NOT accept proxy URLs** (`http://user:pass@ip:port` or `socks5://...`) as API Tokens; API Tokens come from Webshare `API -> Keys`.
- **Zero-Trust Interception**: `results[].password`, `password`, `proxy_password`, `token`, and `proxy_list_download_token` are intercepted automatically into `vault://ephemeral/`. Never echo or log proxy passwords.
- **Mandatory Relay Detour**: Static residential proxies imported from Webshare into RouteHelm's node pool MUST default to routing through a relay detour group (never exposed raw/plaintext direct).

## 2. Read-Only Endpoints (Auto-Run)
1. **Account & IP whitelist check**: `GET /proxy/config/` -> inspect `username`, `authorized_ips`, `countries`.
2. **List proxies**: `GET /proxy/list/?mode=direct&page=1&page_size=25`
   - `mode` is **REQUIRED** (`direct` for static residential/dedicated endpoints, `backbone` for rotating backbone gateway).
   - Inspect `results[].{id,proxy_address,port,country_code,city_name,valid,username}` (`password` is returned as an opaque `vault://ephemeral/...` handle).
3. **Plan & replacement quota**: `GET /subscription/plan/` -> inspect `proxy_count`, `bandwidth_limit`, `proxy_replacements_available`.
4. **Replacement history / job status**: `GET /proxy/replace/` and `GET /proxy/replace/{id}/`.

## 3. Mutating Operations (HITL Required)
- **Replace bad/high-risk IPs**: `POST /proxy/replace/`
  - Always preview with `"dry_run": true` or confirm target IP list + remaining quota from `GET /subscription/plan/` first.
  - Payload example: `{"to_replace":{"type":"ip_address","ip_addresses":["1.2.3.4"]},"replace_with":[{"type":"country","country_code":"US","count":1}],"dry_run":false}`.
- **Update proxy config / authorized IPs**: `PATCH /proxy/config/`.
- **Error semantics**: HTTP `401` marks the token expired; `429`/`5xx`/timeouts are transient network errors.
