---
name: narwhal-cloud
description: Narwhal Cloud V2.0 API playbook for VMs, NAT port-forwards, billing, and Vault credential sync.
---

# Narwhal Cloud V2.0 API Playbook (`narwhal-cloud`)

## 1. Auth & Zero-Trust Red Lines
- **Base URL**: `https://api.fuckip.me/api/v1` (`allowedHosts: ["api.fuckip.me"]`)
- **Auth**: `Authorization: Bearer {{vault://connector/narwhal-cloud}}` using a long-lived `rnm_` API Key (Profile -> API Key). **NEVER** use short-lived browser login JWTs (`eyJ...`) or cookies.
- **Zero-Trust Interception**: `data.credentials.password`, `data.token`, `data.agent_token`, and `data.wg_client_private_key` are automatically intercepted into `vault://ephemeral/...`. Pass `credRef="vault://ephemeral/..."` directly to `vps_create_host` / `vps_update_host` without ever exposing plaintext passwords.
- **Panel Host Hard Guard**: Most Narwhal Cloud instances are NAT / low-RAM (`<512MB`). **NEVER** select NAT or `<512MB` / `<1.5GB` disk instances for Probe Hub panels or subscription publish hosts.

## 2. Read-Only Endpoints (V2.0 Paths, Auto-Run)
- **Account & Balance**: `GET /user/me`, `GET /user/apikey`
- **Plans & Stock**: `GET /plans`, `GET /plans/{id}`
- **VM Inventory & Details**: `GET /vms`, `GET /vms/{id}` (note: use `/vms`, NOT `/vps`)
- **NAT Port Forwarding Rules**: `GET /vms/{id}/port-forwards`
- **Refund Preview**: `GET /vms/{id}/refund-preview` (always call before `DELETE /vms/{id}`)
- **IP Resources & Tickets**: `GET /ip-resources`, `GET /tickets`

## 3. Mutating Operations (HITL Required)
- **Power / Lifecycle**: `POST /vms/{id}/start`, `POST /vms/{id}/stop`, `POST /vms/{id}/restart`
- **NAT Port Rules**: `POST /vms/{id}/port-forwards`, `DELETE /vms/{id}/port-forwards/{rule_id}`
- **Password / OS**: `POST /vms/{id}/reset-password` (new password intercepted into Vault), `POST /vms/{id}/reinstall` (destructive!)
- **Billing / Provisioning (Confirm Cost First)**: `POST /vms`, `POST /vms/{id}/renew`, `PATCH /vms/{id}/auto-renew`, `DELETE /vms/{id}` (destructive! preview via `/refund-preview` first), `POST /tickets`.
- **Error semantics**: HTTP `401` marks the key expired; `5xx`/timeouts are transient network errors.
