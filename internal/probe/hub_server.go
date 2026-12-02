package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	_ "modernc.org/sqlite"
)

const (
	defaultHubOfflineTimeout = 45 * time.Second
	defaultHubSweepInterval  = 10 * time.Second
	maxWSClientSubscribers   = 32
)

// ProbeHubServerConfig configures the standalone pure-Go Fallback Probe Hub server.
// Secrets are strictly supplied via memory/env (never CLI flags).
type ProbeHubServerConfig struct {
	WriteMasterSecret string
	ReadToken         string
	DBPath            string        // optional SQLite path (":memory:" or file path; empty disables persistence)
	OfflineTimeout    time.Duration // default 45s
	SweepInterval     time.Duration // default 10s
}

type hubHostState struct {
	frame    HostTelemetryFrame
	lastSeen time.Time
	points   []TelemetrySparkPoint
}

type hubClientSub struct {
	ch chan HubWireMessage
}

// ProbeHubServer implements the canonical dual-mode Probe Hub protocol in pure Go (CGO_ENABLED=0)
// with strict cryptographic read/write separation, WebSocket instant push, and minute-level 24h history.
type ProbeHubServer struct {
	writeMasterSecret string
	readToken         string
	offlineTimeout    time.Duration
	sweepInterval     time.Duration

	db              *sql.DB
	dbMu            sync.Mutex
	lastPruneByHost map[string]int64

	mu    sync.RWMutex
	hosts map[string]*hubHostState
	subs  map[*hubClientSub]struct{}

	stopOnce sync.Once
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func NewProbeHubServer(cfg ProbeHubServerConfig) (*ProbeHubServer, error) {
	writeSecret := strings.TrimSpace(cfg.WriteMasterSecret)
	readToken := strings.TrimSpace(cfg.ReadToken)
	if writeSecret == "" || readToken == "" {
		return nil, fmt.Errorf("%w: both write master secret and read token are required", ErrInvalidProbeInput)
	}
	if writeSecret == readToken {
		return nil, fmt.Errorf("%w: write master secret and read token must be distinct", ErrInvalidProbeInput)
	}
	offlineTimeout := cfg.OfflineTimeout
	if offlineTimeout <= 0 {
		offlineTimeout = defaultHubOfflineTimeout
	}
	sweepInterval := cfg.SweepInterval
	if sweepInterval <= 0 {
		sweepInterval = defaultHubSweepInterval
	}

	s := &ProbeHubServer{
		writeMasterSecret: writeSecret,
		readToken:         readToken,
		offlineTimeout:    offlineTimeout,
		sweepInterval:     sweepInterval,
		lastPruneByHost:   make(map[string]int64),
		hosts:             make(map[string]*hubHostState),
		subs:              make(map[*hubClientSub]struct{}),
		stopCh:            make(chan struct{}),
	}

	if dbPath := strings.TrimSpace(cfg.DBPath); dbPath != "" {
		if err := s.initDB(dbPath); err != nil {
			return nil, err
		}
		if err := s.loadFromDB(); err != nil {
			_ = s.Close()
			return nil, err
		}
	}

	s.wg.Add(1)
	go s.offlineSweepLoop()
	return s, nil
}

func (s *ProbeHubServer) initDB(dbPath string) error {
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return fmt.Errorf("mkdir probe hub db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("open probe hub sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	for _, p := range []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA synchronous = NORMAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA temp_store = MEMORY;`,
		`PRAGMA cache_size = -8000;`,
		`PRAGMA journal_size_limit = 33554432;`,
	} {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return err
		}
	}
	const ddl = `
CREATE TABLE IF NOT EXISTS hub_hosts (
	host_id TEXT PRIMARY KEY,
	frame_json TEXT NOT NULL,
	last_seen_unix INTEGER NOT NULL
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
CREATE INDEX IF NOT EXISTS idx_hub_spark_host_ts ON hub_sparkline_min(host_id, bucket_ts DESC);`
	if _, err := db.Exec(ddl); err != nil {
		_ = db.Close()
		return err
	}
	s.db = db
	return nil
}

func (s *ProbeHubServer) loadFromDB() error {
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT host_id, frame_json, last_seen_unix FROM hub_hosts`)
	if err != nil {
		return err
	}
	defer rows.Close()

	now := time.Now().UTC()
	cutoff := now.Add(-24 * time.Hour).Unix()

	for rows.Next() {
		var hostID, frameJSON string
		var lastSeenUnix int64
		if err := rows.Scan(&hostID, &frameJSON, &lastSeenUnix); err != nil {
			continue
		}
		var frame HostTelemetryFrame
		if err := json.Unmarshal([]byte(frameJSON), &frame); err != nil {
			continue
		}
		lastSeen := time.Unix(lastSeenUnix, 0).UTC()
		frame.Online = now.Sub(lastSeen) <= s.offlineTimeout
		s.hosts[hostID] = &hubHostState{
			frame:    frame,
			lastSeen: lastSeen,
			points:   make([]TelemetrySparkPoint, 0),
		}
	}
	for hostID, st := range s.hosts {
		pRows, perr := s.db.Query(`
SELECT bucket_ts, ct_ms, cu_ms, cm_ms, cpu_pct, rx_bps, tx_bps
FROM hub_sparkline_min
WHERE host_id = ? AND bucket_ts >= ?
ORDER BY bucket_ts ASC
LIMIT ?`, hostID, cutoff, MaxSparklinePoints)
		if perr != nil {
			continue
		}
		for pRows.Next() {
			var pt TelemetrySparkPoint
			var bucketTS int64
			var cpu float64
			var rx, tx int64
			if err := pRows.Scan(&bucketTS, &pt.CT, &pt.CU, &pt.CM, &cpu, &rx, &tx); err == nil {
				c, r, x := cpu, rx, tx
				pt.TS = time.Unix(bucketTS, 0).UTC().Format(time.RFC3339)
				pt.CPUPct = &c
				pt.RxBps = &r
				pt.TxBps = &x
				st.points = append(st.points, pt)
			}
		}
		_ = pRows.Close()
	}
	return nil
}

func (s *ProbeHubServer) Close() error {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.wg.Wait()

	s.mu.Lock()
	for sub := range s.subs {
		delete(s.subs, sub)
	}
	s.mu.Unlock()

	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if s.db != nil {
		_, _ = s.db.Exec(`PRAGMA optimize;`)
		err := s.db.Close()
		s.db = nil
		return err
	}
	return nil
}

// Handler returns the http.Handler serving /healthz, /v1/report, /v1/ws/agent, /v1/ws/client, /v1/snapshot, /v1/history
// (both at root and under /probe prefix for seamless reverse proxy compatibility).
func (s *ProbeHubServer) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/probe/") {
			p = strings.TrimPrefix(p, "/probe")
		} else if p == "/probe" {
			p = "/"
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")

		switch p {
		case "/healthz":
			s.handleHealthz(w, r)
		case "/v1/report":
			s.handleHTTPReport(w, r)
		case "/v1/ws/agent":
			s.handleWSAgent(w, r)
		case "/v1/ws/client":
			s.handleWSClient(w, r)
		case "/v1/snapshot":
			s.handleSnapshot(w, r)
		case "/v1/history":
			s.handleHistory(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *ProbeHubServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	online, total := s.counts()
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"ok":          true,
		"backend":     "host",
		"onlineHosts": online,
		"totalHosts":  total,
		"ts":          time.Now().UTC().Unix(),
	})
}

// requireReadAuth enforces ReadToken strictly. Host write tokens MUST be rejected with 401/403!
func (s *ProbeHubServer) requireReadAuth(w http.ResponseWriter, r *http.Request) bool {
	tok := ExtractBearerToken(r)
	if tok == "" {
		writeJSONResponse(w, http.StatusUnauthorized, map[string]any{"error": "missing bearer read token"})
		return false
	}
	if !VerifyReadToken(s.readToken, tok) {
		writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "invalid read token (write tokens are forbidden on read endpoints)"})
		return false
	}
	return true
}

func (s *ProbeHubServer) extractWriteAuth(r *http.Request) (hostID, token string) {
	hostID = strings.TrimSpace(r.Header.Get("X-Probe-Host-Id"))
	token = ExtractBearerToken(r)
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-Probe-Token"))
	}
	return hostID, token
}

func (s *ProbeHubServer) handleHTTPReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	headerHostID, token := s.extractWriteAuth(r)
	if token == "" {
		writeJSONResponse(w, http.StatusUnauthorized, map[string]any{"error": "missing host report token"})
		return
	}
	// Explicitly reject ReadToken attempting to write
	if VerifyReadToken(s.readToken, token) {
		writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "read token cannot submit telemetry reports"})
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, MaxReportBodyBytes+1))
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "read body failed"})
		return
	}
	if len(rawBody) > MaxReportBodyBytes {
		writeJSONResponse(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "report payload exceeds 64 KiB"})
		return
	}
	var payload AgentReportPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid report JSON"})
		return
	}

	effectiveHostID := strings.TrimSpace(payload.HostID)
	if effectiveHostID == "" {
		effectiveHostID = headerHostID
	}
	if headerHostID != "" && payload.HostID != "" && headerHostID != strings.TrimSpace(payload.HostID) {
		writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "hostId header/body mismatch"})
		return
	}
	if err := ValidateHubHostID(effectiveHostID); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid hostId"})
		return
	}
	if !VerifyHostReportToken(s.writeMasterSecret, effectiveHostID, token) {
		writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "invalid per-host report token"})
		return
	}

	payload.HostID = effectiveHostID
	frame := s.ingestReport(payload)
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"ok":         true,
		"hostId":     frame.HostID,
		"reportedAt": frame.ReportedAt,
	})
}

func (s *ProbeHubServer) handleWSAgent(w http.ResponseWriter, r *http.Request) {
	hostID, token := s.extractWriteAuth(r)
	if hostID == "" || token == "" {
		writeJSONResponse(w, http.StatusUnauthorized, map[string]any{"error": "missing X-Probe-Host-Id or bearer report token"})
		return
	}
	if VerifyReadToken(s.readToken, token) || !VerifyHostReportToken(s.writeMasterSecret, hostID, token) {
		writeJSONResponse(w, http.StatusForbidden, map[string]any{"error": "invalid per-host agent token"})
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Non-browser remote Linux probe agent connections authenticated by per-host HMAC Bearer token
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(MaxReportBodyBytes)
	defer conn.CloseNow()

	ctx := r.Context()
	for {
		_, data, rerr := conn.Read(ctx)
		if rerr != nil {
			s.markHostOffline(hostID)
			return
		}
		var payload AgentReportPayload
		if jerr := json.Unmarshal(data, &payload); jerr != nil {
			continue
		}
		if payload.HostID != "" && strings.TrimSpace(payload.HostID) != hostID {
			_ = conn.Close(websocket.StatusPolicyViolation, "hostId mismatch")
			return
		}
		payload.HostID = hostID
		s.ingestReport(payload)
	}
}

func (s *ProbeHubServer) handleWSClient(w http.ResponseWriter, r *http.Request) {
	if !s.requireReadAuth(w, r) {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Authenticated via Authorization: Bearer <ReadToken> from native Go desktop client
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024)
	defer conn.CloseNow()

	sub := &hubClientSub{ch: make(chan HubWireMessage, 64)}
	if !s.registerSub(sub) {
		_ = conn.Close(websocket.StatusTryAgainLater, "too many client subscribers")
		return
	}
	defer s.unregisterSub(sub)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Immediately send snapshot_init (<1s!) with latest state + 24h minute-level sparklines
	initMsg := HubWireMessage{
		Type:   "snapshot_init",
		Frames: s.snapshotFrames(),
		TS:     time.Now().UTC().Unix(),
	}
	if err := writeWSJSON(ctx, conn, initMsg); err != nil {
		return
	}

	// Reader goroutine handles pings / close frames
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		for {
			_, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			var msg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &msg) == nil && msg.Type == "ping" {
				select {
				case sub.ch <- HubWireMessage{Type: "pong", TS: time.Now().UTC().Unix()}:
				default:
				}
			}
		}
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stopCh:
			_ = conn.Close(websocket.StatusGoingAway, "hub shutting down")
			return
		case <-readDone:
			return
		case msg, ok := <-sub.ch:
			if !ok {
				return
			}
			if err := writeWSJSON(ctx, conn, msg); err != nil {
				return
			}
		case <-pingTicker.C:
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			perr := conn.Ping(pctx)
			pcancel()
			if perr != nil {
				return
			}
		}
	}
}

func (s *ProbeHubServer) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireReadAuth(w, r) {
		return
	}
	frames := s.snapshotFrames()
	online := 0
	for _, f := range frames {
		if f.Online {
			online++
		}
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"frames":      frames,
		"onlineHosts": online,
		"totalHosts":  len(frames),
		"ts":          time.Now().UTC().Unix(),
	})
}

func (s *ProbeHubServer) handleHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireReadAuth(w, r) {
		return
	}
	hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
	if err := ValidateHubHostID(hostID); err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "valid hostId query parameter is required"})
		return
	}
	hours := 24
	if hStr := strings.TrimSpace(r.URL.Query().Get("hours")); hStr != "" {
		if parsed, err := strconv.Atoi(hStr); err == nil && parsed >= 1 && parsed <= 24 {
			hours = parsed
		}
	}
	cutoff := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)

	s.mu.RLock()
	st, ok := s.hosts[hostID]
	var pts []TelemetrySparkPoint
	if ok {
		pts = make([]TelemetrySparkPoint, 0, len(st.points))
		for _, pt := range st.points {
			if t, perr := time.Parse(time.RFC3339, pt.TS); perr == nil && !t.Before(cutoff) {
				pts = append(pts, pt)
			}
		}
	} else {
		pts = []TelemetrySparkPoint{}
	}
	s.mu.RUnlock()

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"hostId":    hostID,
		"hours":     hours,
		"sparkline": pts,
	})
}

func (s *ProbeHubServer) ingestReport(p AgentReportPayload) HostTelemetryFrame {
	now := time.Now().UTC()
	reportedAt := strings.TrimSpace(p.ReportedAt)
	if reportedAt == "" {
		reportedAt = now.Format(time.RFC3339)
	}
	bucketTS := (now.Unix() / 60) * 60
	bucketISO := time.Unix(bucketTS, 0).UTC().Format(time.RFC3339)
	cpuVal := clampFloat(p.CPUPct, 0, 100)
	rxVal := clampInt64(p.NetRxBps, 0)
	txVal := clampInt64(p.NetTxBps, 0)
	sparkPt := TelemetrySparkPoint{
		TS:     bucketISO,
		CT:     clampInt(p.CarrierRTTMs.CT, 0, 60000),
		CU:     clampInt(p.CarrierRTTMs.CU, 0, 60000),
		CM:     clampInt(p.CarrierRTTMs.CM, 0, 60000),
		CPUPct: &cpuVal,
		RxBps:  &rxVal,
		TxBps:  &txVal,
	}

	s.mu.Lock()
	st, ok := s.hosts[p.HostID]
	if !ok {
		st = &hubHostState{points: make([]TelemetrySparkPoint, 0, 64)}
		s.hosts[p.HostID] = st
	}
	// Upsert into current minute bucket
	if n := len(st.points); n > 0 && st.points[n-1].TS == bucketISO {
		st.points[n-1] = sparkPt
	} else {
		st.points = append(st.points, sparkPt)
		cutoff := now.Add(-24 * time.Hour)
		drop := 0
		for drop < len(st.points) {
			if len(st.points)-drop > MaxSparklinePoints {
				drop++
				continue
			}
			if t, perr := time.Parse(time.RFC3339, st.points[drop].TS); perr == nil && t.Before(cutoff) {
				drop++
				continue
			}
			break
		}
		if drop > 0 {
			st.points = append([]TelemetrySparkPoint(nil), st.points[drop:]...)
		}
	}
	frame := HostTelemetryFrame{
		HostID:       p.HostID,
		ReportedAt:   reportedAt,
		Online:       true,
		UptimeSec:    clampInt64(p.UptimeSec, 0),
		CPUPct:       cpuVal,
		MemUsedMB:    clampInt64(p.MemUsedMB, 0),
		MemTotalMB:   clampInt64(p.MemTotalMB, 0),
		SwapUsedMB:   clampInt64(p.SwapUsedMB, 0),
		DiskUsedPct:  clampFloat(p.DiskUsedPct, 0, 100),
		NetRxBps:     rxVal,
		NetTxBps:     txVal,
		MonthRxBytes: clampInt64(p.MonthRxBytes, 0),
		MonthTxBytes: clampInt64(p.MonthTxBytes, 0),
		CarrierRTTMs: CarrierRTTMs{
			CT: sparkPt.CT,
			CU: sparkPt.CU,
			CM: sparkPt.CM,
		},
		LossPct:      clampFloat(p.LossPct, 0, 100),
		AgentVersion: strings.TrimSpace(p.AgentVersion),
	}
	st.frame = frame
	st.lastSeen = now
	s.mu.Unlock()

	s.persistReport(frame, bucketTS, sparkPt, now.Unix())

	deltaFrame := frame
	deltaFrame.Sparkline = []TelemetrySparkPoint{sparkPt}
	s.broadcast(HubWireMessage{
		Type:   "telemetry_delta",
		HostID: deltaFrame.HostID,
		Frame:  &deltaFrame,
		TS:     now.Unix(),
	})
	return deltaFrame
}

func (s *ProbeHubServer) persistReport(frame HostTelemetryFrame, bucketTS int64, pt TelemetrySparkPoint, lastSeenUnix int64) {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if s.db == nil {
		return
	}
	frameNoSpark := frame
	frameNoSpark.Sparkline = nil
	raw, err := json.Marshal(frameNoSpark)
	if err != nil {
		return
	}
	var cpu float64
	var rx, tx int64
	if pt.CPUPct != nil {
		cpu = *pt.CPUPct
	}
	if pt.RxBps != nil {
		rx = *pt.RxBps
	}
	if pt.TxBps != nil {
		tx = *pt.TxBps
	}
	txDB, err := s.db.Begin()
	if err != nil {
		return
	}
	defer func() { _ = txDB.Rollback() }()

	if _, err := txDB.Exec(`
INSERT INTO hub_hosts (host_id, frame_json, last_seen_unix) VALUES (?, ?, ?)
ON CONFLICT(host_id) DO UPDATE SET frame_json = excluded.frame_json, last_seen_unix = excluded.last_seen_unix`,
		frame.HostID, string(raw), lastSeenUnix,
	); err != nil {
		return
	}
	if _, err := txDB.Exec(`
INSERT INTO hub_sparkline_min (host_id, bucket_ts, ct_ms, cu_ms, cm_ms, cpu_pct, rx_bps, tx_bps)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(host_id, bucket_ts) DO UPDATE SET
	ct_ms = excluded.ct_ms, cu_ms = excluded.cu_ms, cm_ms = excluded.cm_ms,
	cpu_pct = excluded.cpu_pct, rx_bps = excluded.rx_bps, tx_bps = excluded.tx_bps`,
		frame.HostID, bucketTS, pt.CT, pt.CU, pt.CM, cpu, rx, tx,
	); err != nil {
		return
	}
	shouldPrune := s.lastPruneByHost == nil || lastSeenUnix-s.lastPruneByHost[frame.HostID] >= 600
	if shouldPrune {
		cutoff := time.Unix(lastSeenUnix, 0).UTC().Add(-24 * time.Hour).Unix()
		if _, err := txDB.Exec(`DELETE FROM hub_sparkline_min WHERE host_id = ? AND bucket_ts < ?`, frame.HostID, cutoff); err != nil {
			return
		}
	}
	if err := txDB.Commit(); err == nil && shouldPrune {
		if s.lastPruneByHost == nil {
			s.lastPruneByHost = make(map[string]int64)
		}
		s.lastPruneByHost[frame.HostID] = lastSeenUnix
	}
}

func (s *ProbeHubServer) markHostOffline(hostID string) {
	now := time.Now().UTC()
	var offlineFrame *HostTelemetryFrame

	s.mu.Lock()
	if st, ok := s.hosts[hostID]; ok && st.frame.Online {
		st.frame.Online = false
		cp := st.frame
		cp.Sparkline = []TelemetrySparkPoint{}
		offlineFrame = &cp
	}
	s.mu.Unlock()

	if offlineFrame != nil {
		s.dbMu.Lock()
		if s.db != nil {
			_, _ = s.db.Exec(`UPDATE hub_hosts SET last_seen_unix = 0 WHERE host_id = ?`, hostID)
		}
		s.dbMu.Unlock()
		s.broadcast(HubWireMessage{
			Type:   "host_offline",
			HostID: hostID,
			Frame:  offlineFrame,
			TS:     now.Unix(),
		})
	}
}

func (s *ProbeHubServer) offlineSweepLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.sweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.sweepOfflineHosts()
		}
	}
}

func (s *ProbeHubServer) sweepOfflineHosts() {
	now := time.Now().UTC()
	var newlyOffline []HostTelemetryFrame

	s.mu.Lock()
	for _, st := range s.hosts {
		if st.frame.Online && now.Sub(st.lastSeen) > s.offlineTimeout {
			st.frame.Online = false
			cp := st.frame
			cp.Sparkline = []TelemetrySparkPoint{}
			newlyOffline = append(newlyOffline, cp)
		}
	}
	s.mu.Unlock()

	for i := range newlyOffline {
		f := newlyOffline[i]
		s.broadcast(HubWireMessage{
			Type:   "host_offline",
			HostID: f.HostID,
			Frame:  &f,
			TS:     now.Unix(),
		})
	}
}

func (s *ProbeHubServer) registerSub(sub *hubClientSub) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.subs) >= maxWSClientSubscribers {
		return false
	}
	s.subs[sub] = struct{}{}
	return true
}

func (s *ProbeHubServer) unregisterSub(sub *hubClientSub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subs, sub)
}

func (s *ProbeHubServer) broadcast(msg HubWireMessage) {
	s.mu.RLock()
	subs := make([]*hubClientSub, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.RUnlock()

	for _, sub := range subs {
		select {
		case sub.ch <- msg:
		default:
			// Slow consumer: drop oldest non-blocking to stay real-time
			select {
			case <-sub.ch:
			default:
			}
			select {
			case sub.ch <- msg:
			default:
			}
		}
	}
}

func (s *ProbeHubServer) snapshotFrames() []HostTelemetryFrame {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.hosts))
	for id := range s.hosts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]HostTelemetryFrame, 0, len(ids))
	for _, id := range ids {
		st := s.hosts[id]
		f := st.frame
		f.Sparkline = append([]TelemetrySparkPoint(nil), st.points...)
		out = append(out, f)
	}
	return out
}

func (s *ProbeHubServer) counts() (online, total int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total = len(s.hosts)
	for _, st := range s.hosts {
		if st.frame.Online {
			online++
		}
	}
	return online, total
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func clampInt64(v, minV int64) int64 {
	if v < minV {
		return minV
	}
	return v
}

// RunStandaloneProbeHub starts the pure-Go Probe Hub HTTP/WebSocket daemon bound strictly to loopback.
func RunStandaloneProbeHub(ctx context.Context, listenAddr, dbPath, writeMasterSecret, readToken string) error {
	cleanAddr, err := ValidateLoopbackListenAddr(listenAddr)
	if err != nil {
		return err
	}
	hub, err := NewProbeHubServer(ProbeHubServerConfig{
		WriteMasterSecret: writeMasterSecret,
		ReadToken:         readToken,
		DBPath:            dbPath,
	})
	if err != nil {
		return err
	}
	defer hub.Close()

	srv := &http.Server{
		Addr:              cleanAddr,
		Handler:           hub.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if lerr := srv.ListenAndServe(); lerr != nil && !errors.Is(lerr, http.ErrServerClosed) {
			errCh <- lerr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case lerr := <-errCh:
		return lerr
	}
}
