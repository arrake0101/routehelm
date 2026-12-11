package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"

	"strings"
	"sync/atomic"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/lazyre"
	"routehelm/internal/netsec"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

const (
	caddyProbeBlockBegin = "# BEGIN ROUTEHELM PROBE HUB"
	caddyProbeBlockEnd   = "# END ROUTEHELM PROBE HUB"
)

var (
	reCFWorkerSlug = lazyre.Regexp{Pattern: `^[a-z0-9][a-z0-9-]{0,62}$`}
	reSafeHostAddr = lazyre.Regexp{Pattern: `^[a-zA-Z0-9.\[\]:-]+$`}
	allowLoopHub   atomic.Bool
)

// SetAllowLoopbackProbeHubForTest enables loopback Probe Hub HTTP/WS endpoints strictly for tests.
func SetAllowLoopbackProbeHubForTest(allow bool) {
	allowLoopHub.Store(allow)
}

func allowLoopbackProbeHub() bool {
	return allowLoopHub.Load() || allowLoopbackCFSMForTest.Load()
}

// CloudflareProbeHubWorkerScript is the embedded single-file ESM Cloudflare Worker + Durable Object
// implementing WebSocket Hibernation + DO built-in SQLite (zero KV writes) with 100% protocol parity
// with Go ProbeHubServer.
const CloudflareProbeHubWorkerScript = `// RouteHelm Probe Hub — Cloudflare Worker + Durable Object (WebSocket Hibernation + DO SQLite, Zero KV)
const WRITE_DOMAIN = "routehelm-probe-v1:write:";
const MAX_SPARK_POINTS = 1440;
const OFFLINE_MS = 45000;

function b64url(bytes) {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function timingSafeEqualStr(a, b) {
  if (!a || !b || a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return diff === 0;
}

async function deriveHostToken(masterSecret, hostId) {
  const enc = new TextEncoder();
  const key = await crypto.subtle.importKey("raw", enc.encode(masterSecret), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const sig = await crypto.subtle.sign("HMAC", key, enc.encode(WRITE_DOMAIN + hostId));
  return b64url(new Uint8Array(sig));
}

function extractBearer(req) {
  const auth = (req.headers.get("Authorization") || "").trim();
  if (auth.toLowerCase().startsWith("bearer ")) return auth.slice(7).trim();
  return "";
}

function jsonResp(obj, status = 200) {
  return new Response(JSON.stringify(obj), {
    status,
    headers: {
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": "no-store",
      "X-Robots-Tag": "noindex, nofollow",
    },
  });
}

export class ProbeHubDO {
  constructor(ctx, env) {
    this.ctx = ctx;
    this.env = env;
    this.sql = ctx.storage.sql;
    this.ctx.blockConcurrencyWhile(async () => {
      this.sql.exec(` + "`" + `
        CREATE TABLE IF NOT EXISTS hub_hosts (
          host_id TEXT PRIMARY KEY,
          frame_json TEXT NOT NULL,
          last_seen_ms INTEGER NOT NULL
        );
        CREATE TABLE IF NOT EXISTS hub_sparkline_min (
          host_id TEXT NOT NULL,
          bucket_ts INTEGER NOT NULL,
          ct_ms INTEGER NOT NULL DEFAULT 0,
          cu_ms INTEGER NOT NULL DEFAULT 0,
          cm_ms INTEGER NOT NULL DEFAULT 0,
          cpu_pct REAL NOT NULL DEFAULT 0,
          rx_bps INTEGER NOT NULL DEFAULT 0,
          tx_bps INTEGER NOT NULL DEFAULT 0,
          PRIMARY KEY (host_id, bucket_ts)
        );
      ` + "`" + `);
    });
  }

  async fetch(request) {
    const url = new URL(request.url);
    const p = url.pathname.startsWith("/probe/") ? url.pathname.slice(6) : url.pathname;
    if (p === "/healthz") {
      const frames = this.loadSnapshot();
      const online = frames.filter((f) => f.online).length;
      return jsonResp({ ok: true, backend: "cloudflare", onlineHosts: online, totalHosts: frames.length, ts: Math.floor(Date.now() / 1000) });
    }
    if (p === "/v1/ws/client") return this.handleWSClient(request);
    if (p === "/v1/snapshot") return this.handleSnapshot(request);
    if (p === "/v1/history") return this.handleHistory(request, url);
    if (p === "/v1/report") return this.handleReport(request);
    if (p === "/v1/ws/agent") return this.handleWSAgent(request);
    return jsonResp({ error: "not found" }, 404);
  }

  checkReadAuth(request) {
    const readToken = (this.env.READ_TOKEN || "").trim();
    const tok = extractBearer(request);
    if (!tok) return jsonResp({ error: "missing bearer read token" }, 401);
    if (!timingSafeEqualStr(readToken, tok)) return jsonResp({ error: "invalid read token" }, 403);
    return null;
  }

  async verifyWriteAuth(hostId, token) {
    const master = (this.env.WRITE_MASTER_SECRET || "").trim();
    const readToken = (this.env.READ_TOKEN || "").trim();
    if (!master || !token || !hostId || !/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/.test(hostId)) return false;
    if (timingSafeEqualStr(readToken, token)) return false;
    const expected = await deriveHostToken(master, hostId);
    return timingSafeEqualStr(expected, token);
  }

  async handleWSClient(request) {
    const errResp = this.checkReadAuth(request);
    if (errResp) return errResp;
    const pair = new WebSocketPair();
    const [client, server] = Object.values(pair);
    this.ctx.acceptWebSocket(server, ["client"]);
    server.send(JSON.stringify({ type: "snapshot_init", frames: this.loadSnapshot(), ts: Math.floor(Date.now() / 1000) }));
    return new Response(null, { status: 101, webSocket: client });
  }

  async handleWSAgent(request) {
    const hostId = (request.headers.get("X-Probe-Host-Id") || "").trim();
    const token = extractBearer(request) || (request.headers.get("X-Probe-Token") || "").trim();
    if (!(await this.verifyWriteAuth(hostId, token))) return jsonResp({ error: "invalid per-host report token" }, 403);
    const pair = new WebSocketPair();
    const [client, server] = Object.values(pair);
    this.ctx.acceptWebSocket(server, ["agent:" + hostId]);
    return new Response(null, { status: 101, webSocket: client });
  }

  async handleSnapshot(request) {
    const errResp = this.checkReadAuth(request);
    if (errResp) return errResp;
    const frames = this.loadSnapshot();
    return jsonResp({ frames, onlineHosts: frames.filter((f) => f.online).length, totalHosts: frames.length, ts: Math.floor(Date.now() / 1000) });
  }

  async handleHistory(request, url) {
    const errResp = this.checkReadAuth(request);
    if (errResp) return errResp;
    const hostId = (url.searchParams.get("hostId") || "").trim();
    if (!hostId) return jsonResp({ error: "hostId required" }, 400);
    const hours = Math.min(24, Math.max(1, parseInt(url.searchParams.get("hours") || "24", 10) || 24));
    const cutoff = Math.floor(Date.now() / 1000) - hours * 3600;
    return jsonResp({ hostId, hours, sparkline: this.loadSparkline(hostId, cutoff) });
  }

  async handleReport(request) {
    if (request.method !== "POST") return jsonResp({ error: "method not allowed" }, 405);
    const headerHost = (request.headers.get("X-Probe-Host-Id") || "").trim();
    const token = extractBearer(request) || (request.headers.get("X-Probe-Token") || "").trim();
    const raw = await request.text();
    if (raw.length > 65536) return jsonResp({ error: "payload too large" }, 413);
    let payload;
    try { payload = JSON.parse(raw); } catch { return jsonResp({ error: "invalid json" }, 400); }
    const hostId = (payload.hostId || headerHost || "").trim();
    if (headerHost && payload.hostId && headerHost !== payload.hostId.trim()) return jsonResp({ error: "hostId mismatch" }, 403);
    if (!(await this.verifyWriteAuth(hostId, token))) return jsonResp({ error: "invalid per-host report token" }, 403);
    payload.hostId = hostId;
    const frame = this.ingestReport(payload);
    return jsonResp({ ok: true, hostId: frame.hostId, reportedAt: frame.reportedAt });
  }

  webSocketMessage(ws, message) {
    const tags = this.ctx.getTags(ws);
    if (tags.includes("client")) {
      try {
        const msg = JSON.parse(typeof message === "string" ? message : new TextDecoder().decode(message));
        if (msg && msg.type === "ping") ws.send(JSON.stringify({ type: "pong", ts: Math.floor(Date.now() / 1000) }));
      } catch {}
      return;
    }
    const agentTag = tags.find((t) => t.startsWith("agent:"));
    if (!agentTag) return;
    const authedHost = agentTag.slice(6);
    try {
      const payload = JSON.parse(typeof message === "string" ? message : new TextDecoder().decode(message));
      if (payload.hostId && payload.hostId.trim() !== authedHost) {
        ws.close(1008, "hostId mismatch");
        return;
      }
      payload.hostId = authedHost;
      this.ingestReport(payload);
    } catch {}
  }

  webSocketClose(ws) {
    const agentTag = this.ctx.getTags(ws).find((t) => t.startsWith("agent:"));
    if (!agentTag) return;
    const hostId = agentTag.slice(6);
    const frames = this.loadSnapshot();
    const target = frames.find((f) => f.hostId === hostId);
    if (target) {
      target.online = false;
      this.sql.exec("UPDATE hub_hosts SET last_seen_ms = 0 WHERE host_id = ?", hostId);
      this.broadcastClients({ type: "host_offline", hostId, frame: target, ts: Math.floor(Date.now() / 1000) });
    }
  }

  ingestReport(p) {
    const nowMs = Date.now();
    const nowSec = Math.floor(nowMs / 1000);
    const bucket = Math.floor(nowSec / 60) * 60;
    const rtt = p.carrierRttMs || {};
    const ct = Math.max(0, Math.min(60000, Math.floor(Number(rtt.CT || 0))));
    const cu = Math.max(0, Math.min(60000, Math.floor(Number(rtt.CU || 0))));
    const cm = Math.max(0, Math.min(60000, Math.floor(Number(rtt.CM || 0))));
    const cpu = Math.max(0, Math.min(100, Number(p.cpuPct || 0)));
    const rx = Math.floor(Math.max(0, Number(p.netRxBps || 0)));
    const tx = Math.floor(Math.max(0, Number(p.netTxBps || 0)));
    const frameNoSpark = {
      hostId: p.hostId,
      reportedAt: p.reportedAt || new Date(nowMs).toISOString(),
      online: true,
      uptimeSec: Math.max(0, Number(p.uptimeSec || 0)),
      cpuPct: cpu,
      memUsedMb: Math.max(0, Number(p.memUsedMb || 0)),
      memTotalMb: Math.max(0, Number(p.memTotalMb || 0)),
      swapUsedMb: Math.max(0, Number(p.swapUsedMb || 0)),
      diskUsedPct: Math.max(0, Math.min(100, Number(p.diskUsedPct || 0))),
      netRxBps: rx,
      netTxBps: tx,
      monthRxBytes: Math.max(0, Number(p.monthRxBytes || 0)),
      monthTxBytes: Math.max(0, Number(p.monthTxBytes || 0)),
      carrierRttMs: { CT: ct, CU: cu, CM: cm },
      lossPct: Math.max(0, Math.min(100, Number(p.lossPct || 0))),
      agentVersion: String(p.agentVersion || ""),
    };
    this.sql.exec("INSERT OR REPLACE INTO hub_hosts (host_id, frame_json, last_seen_ms) VALUES (?, ?, ?)", p.hostId, JSON.stringify(frameNoSpark), nowMs);
    this.sql.exec("INSERT OR REPLACE INTO hub_sparkline_min (host_id, bucket_ts, ct_ms, cu_ms, cm_ms, cpu_pct, rx_bps, tx_bps) VALUES (?, ?, ?, ?, ?, ?, ?, ?)", p.hostId, bucket, ct, cu, cm, cpu, rx, tx);
    if (!this._lastPrune) this._lastPrune = new Map();
    const lastPrune = this._lastPrune.get(p.hostId) || 0;
    if (nowSec - lastPrune >= 600) {
      this.sql.exec("DELETE FROM hub_sparkline_min WHERE host_id = ? AND bucket_ts < ?", p.hostId, nowSec - 86400);
      this._lastPrune.set(p.hostId, nowSec);
    }
    const sparkPt = { ts: new Date(bucket * 1000).toISOString(), CT: ct, CU: cu, CM: cm, cpuPct: cpu, rxBps: rx, txBps: tx };
    const frame = { ...frameNoSpark, sparkline: [sparkPt] };
    this.broadcastClients({ type: "telemetry_delta", hostId: frame.hostId, frame, ts: nowSec });
    return frame;
  }

  loadSparkline(hostId, cutoffSec) {
    const rows = this.sql.exec("SELECT bucket_ts, ct_ms, cu_ms, cm_ms, cpu_pct, rx_bps, tx_bps FROM hub_sparkline_min WHERE host_id = ? AND bucket_ts >= ? ORDER BY bucket_ts ASC LIMIT ?", hostId, cutoffSec, MAX_SPARK_POINTS).toArray();
    return rows.map((r) => ({ ts: new Date(Number(r.bucket_ts) * 1000).toISOString(), CT: r.ct_ms, CU: r.cu_ms, CM: r.cm_ms, cpuPct: r.cpu_pct, rxBps: r.rx_bps, txBps: r.tx_bps }));
  }

  loadSnapshot() {
    const nowMs = Date.now();
    const cutoffSec = Math.floor(nowMs / 1000) - 86400;
    const rows = this.sql.exec("SELECT host_id, frame_json, last_seen_ms FROM hub_hosts ORDER BY host_id ASC").toArray();
    return rows.map((r) => {
      const f = JSON.parse(r.frame_json);
      f.online = (nowMs - Number(r.last_seen_ms)) <= OFFLINE_MS;
      f.sparkline = this.loadSparkline(r.host_id, cutoffSec);
      return f;
    });
  }

  broadcastClients(msg) {
    const raw = JSON.stringify(msg);
    for (const ws of this.ctx.getWebSockets("client")) {
      try { ws.send(raw); } catch {}
    }
  }
}

export default {
  async fetch(request, env) {
    const id = env.PROBE_HUB.idFromName("global");
    return env.PROBE_HUB.get(id).fetch(request);
  },
};
`

// HubDeployDeps carries dependencies required for Cloudflare & Fallback Host Probe Hub deployments.
type HubDeployDeps struct {
	Config          *config.Manager
	Store           *store.Store
	Vault           *vault.Vault
	SSH             *ssh.Manager
	HTTPClient      *http.Client // optional override for tests
	CFAPIBaseURL    string       // defaults to https://api.cloudflare.com/client/v4
	ThemeCatalogURL string       // optional override for CFSM-Theme-Store themes.json in tests
	LogFn           func(category, level, source, msg string, meta map[string]any)
}

func (d *HubDeployDeps) httpClient() *http.Client {
	if d != nil && d.HTTPClient != nil {
		return d.HTTPClient
	}
	return netsec.NewSafeHTTPClient(45*time.Second, allowLoopbackProbeHub(), nil, nil)
}

func (d *HubDeployDeps) cfAPIBase() string {
	if d != nil && strings.TrimSpace(d.CFAPIBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(d.CFAPIBaseURL), "/")
	}
	return "https://api.cloudflare.com/client/v4"
}

func (d *HubDeployDeps) ensureHubSecrets(ctx context.Context, cfg *config.ProbeHubSettings) (writeMaster, readToken string, err error) {
	if d.Vault == nil {
		return "", "", errors.New("vault unavailable")
	}
	// Resolve or create WriteMasterSecret
	if ref := strings.TrimSpace(cfg.WriteSecretRef); ref != "" {
		if !vault.HasScopePrefix(ref, vault.ScopeProbe) {
			return "", "", fmt.Errorf("%w: writeSecretRef must be under vault://probe/", ErrInvalidProbeInput)
		}
		p, meta, rerr := d.Vault.Resolve(ctx, ref)
		if rerr != nil {
			return "", "", fmt.Errorf("resolve probe write master secret: %w", rerr)
		}
		if meta.Kind != "" && meta.Kind != vault.KindProbeWriteSecret {
			return "", "", fmt.Errorf("%w: writeSecretRef has unexpected kind %q", ErrInvalidProbeInput, meta.Kind)
		}
		writeMaster = strings.TrimSpace(p.Secret)
	}
	if writeMaster == "" {
		gen, gerr := GenerateRandomHubSecret()
		if gerr != nil {
			return "", "", gerr
		}
		meta, serr := d.Vault.Store(ctx, vault.ScopeProbe, "Probe Hub Write Master Secret", vault.KindProbeWriteSecret, vault.SecretPayload{Secret: gen})
		if serr != nil {
			return "", "", serr
		}
		cfg.WriteSecretRef = meta.Ref
		writeMaster = gen
	}

	// Resolve or create ReadToken
	if ref := strings.TrimSpace(cfg.ReadSecretRef); ref != "" {
		if !vault.HasScopePrefix(ref, vault.ScopeProbe) {
			return "", "", fmt.Errorf("%w: readSecretRef must be under vault://probe/", ErrInvalidProbeInput)
		}
		p, meta, rerr := d.Vault.Resolve(ctx, ref)
		if rerr != nil {
			return "", "", fmt.Errorf("resolve probe read token: %w", rerr)
		}
		if meta.Kind != "" && meta.Kind != vault.KindProbeReadToken {
			return "", "", fmt.Errorf("%w: readSecretRef has unexpected kind %q", ErrInvalidProbeInput, meta.Kind)
		}
		readToken = strings.TrimSpace(p.Secret)
	}
	if readToken == "" {
		gen, gerr := GenerateRandomHubSecret()
		if gerr != nil {
			return "", "", gerr
		}
		meta, serr := d.Vault.Store(ctx, vault.ScopeProbe, "Probe Hub Desktop Read Token", vault.KindProbeReadToken, vault.SecretPayload{Secret: gen})
		if serr != nil {
			return "", "", serr
		}
		cfg.ReadSecretRef = meta.Ref
		readToken = gen
	}
	return writeMaster, readToken, nil
}

// DeployCloudflareProbeHub uploads the embedded Worker + Durable Object (SQLite, zero KV) via Cloudflare REST API,
// sets WRITE_MASTER_SECRET & READ_TOKEN secrets, verifies /healthz, and persists Settings.ProbeHub.
func DeployCloudflareProbeHub(ctx context.Context, deps *HubDeployDeps, req DeployCloudflareHubRequest) (DeployCloudflareHubResult, error) {
	if deps == nil || deps.Config == nil || deps.Vault == nil {
		return DeployCloudflareHubResult{}, errors.New("probe hub dependencies unavailable")
	}
	curCfg := deps.Config.Get().ProbeHub

	accountID := strings.TrimSpace(req.AccountID)
	if accountID == "" {
		accountID = strings.TrimSpace(curCfg.CFAccountID)
	}
	if accountID == "" || strings.ContainsAny(accountID, " \t\r\n/?#\x00") {
		return DeployCloudflareHubResult{}, fmt.Errorf("%w: valid Cloudflare accountId is required", ErrInvalidProbeInput)
	}
	cfTokenRef := strings.TrimSpace(req.TokenSecretRef)
	if cfTokenRef == "" && strings.TrimSpace(req.APIToken) != "" {
		meta, serr := deps.Vault.Store(ctx, vault.ScopeProbe, "Cloudflare Probe Hub API Token", vault.KindAPIKey, vault.SecretPayload{
			Secret: strings.TrimSpace(req.APIToken),
		})
		if serr != nil {
			return DeployCloudflareHubResult{}, fmt.Errorf("store Cloudflare API token in Vault: %w", serr)
		}
		cfTokenRef = meta.Ref
	}
	if cfTokenRef == "" {
		cfTokenRef = strings.TrimSpace(curCfg.CFTokenSecretRef)
	}
	if !vault.IsValidVaultRef(cfTokenRef) || !vault.HasScopePrefix(cfTokenRef, vault.ScopeProbe, vault.ScopeAPI, vault.ScopeSecret, vault.ScopeGeneric) {
		return DeployCloudflareHubResult{}, fmt.Errorf("%w: cfTokenSecretRef or apiToken is required", ErrInvalidProbeInput)
	}
	workerName := strings.ToLower(strings.TrimSpace(req.WorkerName))
	if workerName == "" {
		workerName = strings.ToLower(strings.TrimSpace(curCfg.CFWorkerName))
	}
	if workerName == "" {
		workerName = "routehelm-probe-hub"
	}
	if !reCFWorkerSlug.MatchString(workerName) {
		return DeployCloudflareHubResult{}, fmt.Errorf("%w: invalid workerName %q", ErrInvalidProbeInput, workerName)
	}

	cfPayload, cfMeta, err := deps.Vault.Resolve(ctx, cfTokenRef)
	if err != nil {
		return DeployCloudflareHubResult{}, fmt.Errorf("resolve Cloudflare API token from Vault: %w", err)
	}
	if cfMeta.Kind == vault.KindProbeWriteSecret || cfMeta.Kind == vault.KindProbeReadToken {
		return DeployCloudflareHubResult{}, fmt.Errorf("%w: cfTokenSecretRef cannot reference a Probe Hub write/read secret (%s)", ErrInvalidProbeInput, cfMeta.Kind)
	}
	cfToken := strings.TrimSpace(cfPayload.Secret)
	defer func() { cfToken = "" }()
	if cfToken == "" {
		return DeployCloudflareHubResult{}, fmt.Errorf("%w: Cloudflare API token is empty", ErrInvalidProbeInput)
	}

	nextCfg := curCfg
	nextCfg.CFAccountID = accountID
	nextCfg.CFTokenSecretRef = cfTokenRef
	nextCfg.CFWorkerName = workerName
	if strings.TrimSpace(req.CustomDomain) != "" {
		nextCfg.CFCustomDomain = strings.TrimRight(strings.TrimSpace(req.CustomDomain), "/")
	}

	writeMaster, readToken, err := deps.ensureHubSecrets(ctx, &nextCfg)
	if err != nil {
		return DeployCloudflareHubResult{}, err
	}
	defer func() { writeMaster = ""; readToken = "" }()

	apiBase := deps.cfAPIBase()
	if _, verr := netsec.ValidatePublicURL(apiBase, allowLoopbackProbeHub()); verr != nil {
		return DeployCloudflareHubResult{}, fmt.Errorf("Cloudflare API URL blocked: %w", verr)
	}
	client := deps.httpClient()

	// 1. Upload Worker ESM script + Durable Object SQLite migration
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	metaObj := map[string]any{
		"main_module":        "worker.mjs",
		"compatibility_date": "2025-02-01",
		"bindings": []map[string]any{
			{
				"type":       "durable_object_namespace",
				"name":       "PROBE_HUB",
				"class_name": "ProbeHubDO",
			},
		},
		"migrations": map[string]any{
			"new_tag":            "v1",
			"new_sqlite_classes": []string{"ProbeHubDO"},
		},
	}
	metaJSON, _ := json.Marshal(metaObj)
	metaHdr := make(textproto.MIMEHeader)
	metaHdr.Set("Content-Disposition", `form-data; name="metadata"`)
	metaHdr.Set("Content-Type", "application/json")
	partMeta, err := mw.CreatePart(metaHdr)
	if err != nil {
		return DeployCloudflareHubResult{}, err
	}
	_, _ = partMeta.Write(metaJSON)

	scriptHdr := make(textproto.MIMEHeader)
	scriptHdr.Set("Content-Disposition", `form-data; name="worker.mjs"; filename="worker.mjs"`)
	scriptHdr.Set("Content-Type", "application/javascript+module")
	partScript, err := mw.CreatePart(scriptHdr)
	if err != nil {
		return DeployCloudflareHubResult{}, err
	}
	_, _ = io.WriteString(partScript, CloudflareProbeHubWorkerScript)
	if err := mw.Close(); err != nil {
		return DeployCloudflareHubResult{}, err
	}

	uploadURL := fmt.Sprintf("%s/accounts/%s/workers/scripts/%s", apiBase, url.PathEscape(accountID), url.PathEscape(workerName))
	if _, err := cfAPIRequest(ctx, client, http.MethodPut, uploadURL, cfToken, mw.FormDataContentType(), body.Bytes(), deps.Vault); err != nil {
		return DeployCloudflareHubResult{}, fmt.Errorf("upload Cloudflare Worker + DO script: %w", err)
	}

	// 2. Bind encrypted secrets WRITE_MASTER_SECRET & READ_TOKEN
	secretsURL := fmt.Sprintf("%s/accounts/%s/workers/scripts/%s/secrets", apiBase, url.PathEscape(accountID), url.PathEscape(workerName))
	for _, sec := range []struct {
		name string
		val  string
	}{
		{"WRITE_MASTER_SECRET", writeMaster},
		{"READ_TOKEN", readToken},
	} {
		secBody, _ := json.Marshal(map[string]string{
			"name": sec.name,
			"text": sec.val,
			"type": "secret_text",
		})
		if _, err := cfAPIRequest(ctx, client, http.MethodPut, secretsURL, cfToken, "application/json", secBody, deps.Vault); err != nil {
			return DeployCloudflareHubResult{}, fmt.Errorf("bind Cloudflare Worker secret %s: %w", sec.name, err)
		}
	}

	// 3. Enable workers.dev subdomain & discover Worker URL
	subEnableURL := fmt.Sprintf("%s/accounts/%s/workers/scripts/%s/subdomain", apiBase, url.PathEscape(accountID), url.PathEscape(workerName))
	_, _ = cfAPIRequest(ctx, client, http.MethodPost, subEnableURL, cfToken, "application/json", []byte(`{"enabled":true}`), deps.Vault)

	workerURL := strings.TrimSpace(nextCfg.CFWorkerURL)
	subInfoURL := fmt.Sprintf("%s/accounts/%s/workers/subdomain", apiBase, url.PathEscape(accountID))
	if subResp, serr := cfAPIRequest(ctx, client, http.MethodGet, subInfoURL, cfToken, "", nil, deps.Vault); serr == nil {
		var parsed struct {
			Result struct {
				Subdomain string `json:"subdomain"`
				WorkerURL string `json:"workerUrl"`
			} `json:"result"`
		}
		if json.Unmarshal(subResp, &parsed) == nil {
			if strings.TrimSpace(parsed.Result.WorkerURL) != "" {
				workerURL = strings.TrimRight(strings.TrimSpace(parsed.Result.WorkerURL), "/")
			} else if strings.TrimSpace(parsed.Result.Subdomain) != "" {
				workerURL = fmt.Sprintf("https://%s.%s.workers.dev", workerName, strings.TrimSpace(parsed.Result.Subdomain))
			}
		}
	}
	if workerURL != "" {
		nextCfg.CFWorkerURL = workerURL
	}
	if nextCfg.Mode == "disabled" || nextCfg.Mode == "" {
		nextCfg.Mode = "auto"
	}

	// 4. Verify live /healthz on active Cloudflare endpoint
	endpoint := normalizeEndpointBase(nextCfg.CFCustomDomain)
	if endpoint == "" {
		endpoint = normalizeEndpointBase(nextCfg.CFWorkerURL)
	}
	healthOK := false
	msg := fmt.Sprintf("Cloudflare Worker %q (Durable Object + SQLite) deployed successfully.", workerName)
	if endpoint != "" {
		if herr := checkHubHealthz(ctx, client, endpoint+"/healthz"); herr != nil {
			msg += " (healthz check warning: " + deps.Vault.ScrubText(herr.Error()) + ")"
		} else {
			healthOK = true
		}
	}

	saved, _, err := deps.Config.UpdateProbeHubWithRev(nextCfg)
	if err != nil {
		return DeployCloudflareHubResult{}, err
	}
	return DeployCloudflareHubResult{
		OK:             true,
		WorkerURL:      RedactEndpointForDisplay(endpoint),
		HealthOK:       healthOK,
		WriteSecretRef: saved.ProbeHub.WriteSecretRef,
		ReadSecretRef:  saved.ProbeHub.ReadSecretRef,
		TokenSecretRef: saved.ProbeHub.CFTokenSecretRef,
		Message:        msg,
	}, nil
}

// DeployHostProbeHub deploys the loopback-bound Go Probe Hub daemon + managed Caddy /probe/* block
// onto a user-bound public host without disturbing Wave 20's /s/* subscription handler.
func DeployHostProbeHub(ctx context.Context, deps *HubDeployDeps, req DeployHostHubRequest) (DeployHostHubResult, error) {
	if deps == nil || deps.Config == nil || deps.Vault == nil || deps.SSH == nil || deps.Store == nil {
		return DeployHostHubResult{}, errors.New("probe hub dependencies unavailable")
	}
	if !req.ConfirmCaddyInit {
		return DeployHostHubResult{}, fmt.Errorf("%w: confirmCaddyInit=true is required before initializing fallback probe host", ErrInvalidProbeInput)
	}
	hostID := strings.TrimSpace(req.HostID)
	if hostID == "" {
		hostID = strings.TrimSpace(deps.Config.Get().ProbeHub.FallbackHostID)
	}
	if hostID == "" {
		return DeployHostHubResult{}, fmt.Errorf("%w: fallback hostId is required", ErrInvalidProbeInput)
	}
	hostRec, err := deps.Store.GetHost(ctx, hostID)
	if err != nil {
		return DeployHostHubResult{}, fmt.Errorf("host %q not found: %w", hostID, err)
	}
	if elig := EvaluatePanelHostEligibility(hostRec); !elig.Eligible {
		return DeployHostHubResult{}, fmt.Errorf("%w: host %q (%s) rejected — %s (%s)", ErrHostIneligibleForPanel, elig.Name, hostID, elig.Reason, elig.ReasonEn)
	}

	port := req.Port
	if port == 0 {
		port = deps.Config.Get().ProbeHub.FallbackPort
	}
	if port == 0 {
		port = 19080
	}
	if port < 1024 || port > 65535 {
		return DeployHostHubResult{}, fmt.Errorf("%w: port must be in [1024..65535]", ErrInvalidProbeInput)
	}

	pubBase := strings.TrimRight(strings.TrimSpace(req.PublicBaseURL), "/")
	if pubBase == "" {
		pubBase = strings.TrimRight(strings.TrimSpace(deps.Config.Get().ProbeHub.FallbackPublicBaseURL), "/")
	}
	parsedBase, err := validateFallbackPublicBaseURL(pubBase)
	if err != nil {
		return DeployHostHubResult{}, err
	}

	nextCfg := deps.Config.Get().ProbeHub
	nextCfg.FallbackHostID = hostID
	nextCfg.FallbackPublicBaseURL = pubBase
	nextCfg.FallbackPort = port
	if nextCfg.Mode == "disabled" || nextCfg.Mode == "" {
		nextCfg.Mode = "auto"
	}

	writeMaster, readToken, err := deps.ensureHubSecrets(ctx, &nextCfg)
	if err != nil {
		return DeployHostHubResult{}, err
	}
	defer func() { writeMaster = ""; readToken = "" }()

	// 1. Prepare /etc/routehelm-probe-hub & /var/lib/routehelm-probe-hub + write 0600 env file via SFTP
	prepCmd := "mkdir -p /etc/routehelm-probe-hub /var/lib/routehelm-probe-hub && chmod 700 /etc/routehelm-probe-hub /var/lib/routehelm-probe-hub"
	if res, serr := deps.SSH.ExecCommand(ctx, hostID, prepCmd, ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: true}); serr != nil || res.ExitCode != 0 {
		return DeployHostHubResult{}, fmt.Errorf("prepare probe hub directories failed: %s", deps.Vault.ScrubText(res.Stderr))
	}
	envContent := fmt.Sprintf("PROBE_WRITE_MASTER_SECRET=%s\nPROBE_READ_TOKEN=%s\nPROBE_HUB_LISTEN=127.0.0.1:%d\nPROBE_HUB_DB=/var/lib/routehelm-probe-hub/hub.db\n",
		writeMaster, readToken, port,
	)
	if _, serr := deps.SSH.SaveTextFile(ctx, hostID, "/etc/routehelm-probe-hub/env", envContent, false); serr != nil {
		return DeployHostHubResult{}, fmt.Errorf("write probe hub env file: %w", serr)
	}
	if res, serr := deps.SSH.ExecCommand(ctx, hostID, "chmod 600 /etc/routehelm-probe-hub/env", ssh.ExecOptions{Timeout: 15 * time.Second, Mutating: true}); serr != nil || res.ExitCode != 0 {
		return DeployHostHubResult{}, fmt.Errorf("chmod probe hub env file failed: %s", deps.Vault.ScrubText(res.Stderr))
	}

	// 2. Write systemd / OpenRC service definition (reads secrets strictly from 0600 env file, loopback-only)
	unitCmd := fmt.Sprintf(`sh -c 'if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then
cat > /etc/systemd/system/routehelm-probe-hub.service <<EOF
[Unit]
Description=RouteHelm Fallback Probe Hub
After=network-online.target

[Service]
Type=simple
EnvironmentFile=/etc/routehelm-probe-hub/env
ExecStart=/usr/local/bin/routehelm --probe-hub --probe-hub-listen 127.0.0.1:%d --probe-hub-db /var/lib/routehelm-probe-hub/hub.db
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload && systemctl enable routehelm-probe-hub.service && systemctl restart routehelm-probe-hub.service
elif [ -d /run/openrc ] || command -v rc-service >/dev/null 2>&1; then
cat > /etc/init.d/routehelm-probe-hub <<'"'"'ORC_EOF'"'"'
#!/sbin/openrc-run
name="routehelm-probe-hub"
description="RouteHelm Fallback Probe Hub"
command="/usr/local/bin/routehelm"
command_args="--probe-hub --probe-hub-listen 127.0.0.1:%d --probe-hub-db /var/lib/routehelm-probe-hub/hub.db"
command_background=true
pidfile="/run/routehelm-probe-hub.pid"
start_pre() { [ -f /etc/routehelm-probe-hub/env ] && while IFS="=" read -r k v; do case "$k" in ""|\#*) continue;; esac; export "$k=$v"; done < /etc/routehelm-probe-hub/env; }
ORC_EOF
chmod 0755 /etc/init.d/routehelm-probe-hub && rc-update add routehelm-probe-hub default && rc-service routehelm-probe-hub restart
fi'`, port, port)
	if res, serr := deps.SSH.ExecCommand(ctx, hostID, unitCmd, ssh.ExecOptions{Timeout: 30 * time.Second, Mutating: true}); serr != nil {
		return DeployHostHubResult{}, fmt.Errorf("install/restart probe hub service failed: %w", serr)
	} else if res.ExitCode != 0 {
		return DeployHostHubResult{}, fmt.Errorf("install/restart probe hub service exited %d: %s", res.ExitCode, deps.Vault.ScrubText(res.Stderr))
	}

	// 3. Merge managed # BEGIN ROUTEHELM PROBE HUB / # END ROUTEHELM PROBE HUB block into /etc/caddy/Caddyfile
	// WITHOUT overwriting Wave 20's /s/* block or any existing user site rules!
	existingCaddy := ""
	if preview, rerr := deps.SSH.ReadTextPreview(ctx, hostID, "/etc/caddy/Caddyfile", 256*1024); rerr == nil && !preview.IsBinary {
		existingCaddy = preview.Content
	}
	siteAddr := parsedBase.Host
	if parsedBase.Scheme == "http" {
		siteAddr = "http://" + parsedBase.Host
	}
	mergedCaddy := MergeCaddyProbeBlock(existingCaddy, siteAddr, port)
	if _, serr := deps.SSH.SaveTextFile(ctx, hostID, "/etc/caddy/Caddyfile", mergedCaddy, true); serr != nil {
		return DeployHostHubResult{}, fmt.Errorf("update /etc/caddy/Caddyfile: %w", serr)
	}
	if res, serr := deps.SSH.ExecCommand(ctx, hostID, "systemctl reload caddy || systemctl restart caddy || rc-service caddy restart || true", ssh.ExecOptions{Timeout: 20 * time.Second, Mutating: true}); serr != nil {
		return DeployHostHubResult{}, fmt.Errorf("reload caddy failed: %w", serr)
	} else if res.ExitCode != 0 {
		return DeployHostHubResult{}, fmt.Errorf("reload caddy exited %d: %s", res.ExitCode, deps.Vault.ScrubText(res.Stderr))
	}

	// 4. Verify live /probe/healthz
	endpoint := normalizeHostHubBase(pubBase)
	healthOK := true
	msg := fmt.Sprintf("Fallback Probe Hub configured on host %s (127.0.0.1:%d via Caddy /probe/*).", hostID, port)
	if herr := checkHubHealthz(ctx, deps.httpClient(), endpoint+"/healthz"); herr != nil {
		healthOK = false
		msg += " (healthz check warning: " + deps.Vault.ScrubText(herr.Error()) + ")"
	}

	saved, _, err := deps.Config.UpdateProbeHubWithRev(nextCfg)
	if err != nil {
		return DeployHostHubResult{}, err
	}
	return DeployHostHubResult{
		OK:              true,
		Endpoint:        RedactEndpointForDisplay(endpoint),
		HealthOK:        healthOK,
		CaddyConfigured: true,
		WriteSecretRef:  saved.ProbeHub.WriteSecretRef,
		ReadSecretRef:   saved.ProbeHub.ReadSecretRef,
		Message:         msg,
	}, nil
}

// MergeCaddyProbeBlock safely inserts or replaces ONLY the `# BEGIN ROUTEHELM PROBE HUB` ... `# END ROUTEHELM PROBE HUB`
// block inside Caddyfile while keeping existing `/s/*` subscription blocks and user directives intact.
func MergeCaddyProbeBlock(existing, siteAddr string, listenPort int) string {
	block := fmt.Sprintf("\t%s\n\thandle /probe/* {\n\t\turi strip_prefix /probe\n\t\theader Cache-Control \"no-store\"\n\t\theader X-Robots-Tag \"noindex, nofollow\"\n\t\theader -Server\n\t\treverse_proxy 127.0.0.1:%d\n\t}\n\t%s",
		caddyProbeBlockBegin, listenPort, caddyProbeBlockEnd,
	)

	normalized := strings.ReplaceAll(existing, "\r\n", "\n")
	if bIdx := strings.Index(normalized, caddyProbeBlockBegin); bIdx >= 0 {
		if eIdx := strings.Index(normalized[bIdx:], caddyProbeBlockEnd); eIdx >= 0 {
			endPos := bIdx + eIdx + len(caddyProbeBlockEnd)
			lineStart := strings.LastIndex(normalized[:bIdx], "\n") + 1
			return normalized[:lineStart] + block + normalized[endPos:]
		}
	}

	// Check if a matching top-level `<siteAddr> {` block already exists (e.g. Wave 20 subscription host!)
	// Match strictly at line-start so `other-probe.example.com {` or `# probe.example.com {` never collides.
	sitePrefix := strings.TrimSpace(siteAddr) + " {"
	lines := strings.Split(normalized, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && strings.TrimRight(line, " \t") == sitePrefix {
			updated := make([]string, 0, len(lines)+1)
			updated = append(updated, lines[:i+1]...)
			updated = append(updated, block)
			updated = append(updated, lines[i+1:]...)
			return strings.Join(updated, "\n")
		}
	}

	// Otherwise append a new clean site block without touching any existing content
	trimmed := strings.TrimRight(normalized, "\n")
	newSite := fmt.Sprintf("%s {\n%s\n}\n", strings.TrimSpace(siteAddr), block)
	if trimmed == "" {
		return newSite
	}
	return trimmed + "\n\n" + newSite
}

func validateFallbackPublicBaseURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return nil, fmt.Errorf("%w: publicBaseUrl is required", ErrInvalidProbeInput)
	}
	if strings.ContainsAny(trimmed, " \t\r\n\x00{}'\"`<>|") {
		return nil, fmt.Errorf("%w: publicBaseUrl contains forbidden characters", ErrInvalidProbeInput)
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.TrimSpace(u.Host) == "" {
		return nil, fmt.Errorf("%w: publicBaseUrl must be a valid http(s) URL", ErrInvalidProbeInput)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%w: publicBaseUrl cannot include credentials, query, or fragment", ErrInvalidProbeInput)
	}
	if !reSafeHostAddr.MatchString(u.Host) {
		return nil, fmt.Errorf("%w: invalid publicBaseUrl host %q", ErrInvalidProbeInput, u.Host)
	}
	if err := netsec.ValidatePublicHost(u.Hostname(), allowLoopbackProbeHub()); err != nil {
		return nil, err
	}
	return u, nil
}

func cfAPIRequest(ctx context.Context, client *http.Client, method, endpoint, bearerToken, contentType string, body []byte, v *vault.Vault) ([]byte, error) {
	var rdr io.Reader
	if len(body) > 0 {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		msg := err.Error()
		if v != nil {
			msg = v.ScrubText(msg)
		}
		return nil, errors.New(msg)
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(respBytes))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		if v != nil {
			snippet = v.ScrubText(snippet)
		}
		return respBytes, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	return respBytes, nil
}

func checkHubHealthz(ctx context.Context, client *http.Client, healthURL string) error {
	if _, err := netsec.ValidatePublicURL(healthURL, allowLoopbackProbeHub()); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned HTTP %d", resp.StatusCode)
	}
	return nil
}
