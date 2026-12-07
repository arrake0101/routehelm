package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/vault"
)

var (
	ErrSpeedtestRunNotFound  = errors.New("speedtest run not found")
	ErrRouteTraceRunNotFound = errors.New("route trace run not found")
)

type SpeedtestRunRecord struct {
	ID                string  `json:"id"`
	NodeID            string  `json:"nodeId"`
	NodeName          string  `json:"nodeName"`
	HostID            string  `json:"hostId"`
	SourceType        string  `json:"sourceType"`
	Protocol          string  `json:"protocol"`
	ChainSummary      string  `json:"chainSummary"`
	TriggerSource     string  `json:"triggerSource"` // manual | cron | flow | agent
	Mode              string  `json:"mode"`          // single | multi
	TargetGroup       string  `json:"targetGroup"`   // cloudflare | cachefly | custom
	UploadEnabled     bool    `json:"uploadEnabled"`
	PhysicalNIC       string  `json:"physicalNic"`
	PhysicalIP        string  `json:"physicalIp"`
	Reachable         bool    `json:"reachable"`
	IdleRTTMs         float64 `json:"idleRttMs"`
	JitterMs          float64 `json:"jitterMs"`
	LossPct           float64 `json:"lossPct"`
	ColdTTFBMs        int     `json:"coldTtfbMs"`
	WarmTTFBMs        int     `json:"warmTtfbMs"`
	SustainedDownMbps float64 `json:"sustainedDownMbps"`
	LoadedDownRTTMs   float64 `json:"loadedDownRttMs"`
	SustainedUpMbps   float64 `json:"sustainedUpMbps"`
	LoadedUpRTTMs     float64 `json:"loadedUpRttMs"`
	BytesUsed         int64   `json:"bytesUsed"`
	DurationMs        int64   `json:"durationMs"`
	PingsJSON         string  `json:"pingsJson"`
	DownTrendJSON     string  `json:"downTrendJson"`
	UpTrendJSON       string  `json:"upTrendJson"`
	Error             string  `json:"error"`
	CreatedAt         string  `json:"createdAt"`
}

type SpeedtestRunFilter struct {
	NodeID        string `json:"nodeId,omitempty"`
	HostID        string `json:"hostId,omitempty"`
	SourceType    string `json:"sourceType,omitempty"`
	Mode          string `json:"mode,omitempty"`
	TriggerSource string `json:"triggerSource,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

type RouteTraceRunRecord struct {
	ID               string `json:"id"`
	TargetType       string `json:"targetType"` // host | node
	TargetID         string `json:"targetId"`
	TargetName       string `json:"targetName"`
	TargetAddress    string `json:"targetAddress"`
	HostID           string `json:"hostId"`
	PhysicalNIC      string `json:"physicalNic"`
	CanReturn        bool   `json:"canReturn"`
	OutboundGrade    string `json:"outboundGrade"`
	ReturnGrade      string `json:"returnGrade"`
	OutboundHopsJSON string `json:"outboundHopsJson"`
	ReturnHopsJSON   string `json:"returnHopsJson"`
	DetourAnomaly    string `json:"detourAnomaly"`
	Summary          string `json:"summary"`
	DirectRTTMs      int    `json:"directRttMs"`
	Error            string `json:"error"`
	CreatedAt        string `json:"createdAt"`
}

func (s *Store) InsertSpeedtestRun(ctx context.Context, v *vault.Vault, rec SpeedtestRunRecord) (SpeedtestRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return SpeedtestRunRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "spd_" + uuid.NewString()[:12]
	}
	rec.Mode = strings.ToLower(strings.TrimSpace(rec.Mode))
	if rec.Mode != "multi" {
		rec.Mode = "single"
	}
	if strings.TrimSpace(rec.TriggerSource) == "" {
		rec.TriggerSource = "manual"
	}
	if strings.TrimSpace(rec.TargetGroup) == "" {
		rec.TargetGroup = "cloudflare"
	}
	if strings.TrimSpace(rec.PingsJSON) == "" {
		rec.PingsJSON = "[]"
	}
	if strings.TrimSpace(rec.DownTrendJSON) == "" {
		rec.DownTrendJSON = "[]"
	}
	if strings.TrimSpace(rec.UpTrendJSON) == "" {
		rec.UpTrendJSON = "[]"
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if v != nil {
		rec.NodeName = v.ScrubText(rec.NodeName)
		rec.ChainSummary = v.ScrubText(rec.ChainSummary)
		rec.Error = v.ScrubText(rec.Error)
		rec.PingsJSON = v.ScrubJSON(rec.PingsJSON)
		rec.DownTrendJSON = v.ScrubJSON(rec.DownTrendJSON)
		rec.UpTrendJSON = v.ScrubJSON(rec.UpTrendJSON)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO speedtest_runs (
	id, node_id, node_name, host_id, source_type, protocol, chain_summary, trigger_source, mode,
	target_group, upload_enabled, physical_nic, physical_ip, reachable, idle_rtt_ms, jitter_ms, loss_pct,
	cold_ttfb_ms, warm_ttfb_ms, sustained_down_mbps, loaded_down_rtt_ms, sustained_up_mbps, loaded_up_rtt_ms,
	bytes_used, duration_ms, pings_json, down_trend_json, up_trend_json, error, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, strings.TrimSpace(rec.NodeID), rec.NodeName, strings.TrimSpace(rec.HostID),
		strings.TrimSpace(rec.SourceType), strings.TrimSpace(rec.Protocol), rec.ChainSummary,
		strings.TrimSpace(rec.TriggerSource), rec.Mode, strings.TrimSpace(rec.TargetGroup),
		boolToInt(rec.UploadEnabled), strings.TrimSpace(rec.PhysicalNIC), strings.TrimSpace(rec.PhysicalIP),
		boolToInt(rec.Reachable), rec.IdleRTTMs, rec.JitterMs, rec.LossPct,
		rec.ColdTTFBMs, rec.WarmTTFBMs, rec.SustainedDownMbps, rec.LoadedDownRTTMs,
		rec.SustainedUpMbps, rec.LoadedUpRTTMs, rec.BytesUsed, rec.DurationMs,
		rec.PingsJSON, rec.DownTrendJSON, rec.UpTrendJSON, rec.Error, rec.CreatedAt,
	)
	if err != nil {
		return SpeedtestRunRecord{}, err
	}
	return rec, nil
}

func scanSpeedtestRun(sc interface{ Scan(...any) error }) (SpeedtestRunRecord, error) {
	var r SpeedtestRunRecord
	var upEn, reach int
	err := sc.Scan(
		&r.ID, &r.NodeID, &r.NodeName, &r.HostID, &r.SourceType, &r.Protocol, &r.ChainSummary,
		&r.TriggerSource, &r.Mode, &r.TargetGroup, &upEn, &r.PhysicalNIC, &r.PhysicalIP, &reach,
		&r.IdleRTTMs, &r.JitterMs, &r.LossPct, &r.ColdTTFBMs, &r.WarmTTFBMs,
		&r.SustainedDownMbps, &r.LoadedDownRTTMs, &r.SustainedUpMbps, &r.LoadedUpRTTMs,
		&r.BytesUsed, &r.DurationMs, &r.PingsJSON, &r.DownTrendJSON, &r.UpTrendJSON,
		&r.Error, &r.CreatedAt,
	)
	if err != nil {
		return SpeedtestRunRecord{}, err
	}
	r.UploadEnabled = upEn != 0
	r.Reachable = reach != 0
	return r, nil
}

func (s *Store) GetSpeedtestRun(ctx context.Context, id string) (SpeedtestRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return SpeedtestRunRecord{}, err
	}
	row := db.QueryRowContext(ctx, `
SELECT id, node_id, node_name, host_id, source_type, protocol, chain_summary, trigger_source, mode,
	target_group, upload_enabled, physical_nic, physical_ip, reachable, idle_rtt_ms, jitter_ms, loss_pct,
	cold_ttfb_ms, warm_ttfb_ms, sustained_down_mbps, loaded_down_rtt_ms, sustained_up_mbps, loaded_up_rtt_ms,
	bytes_used, duration_ms, pings_json, down_trend_json, up_trend_json, error, created_at
FROM speedtest_runs WHERE id = ?`, strings.TrimSpace(id))
	r, err := scanSpeedtestRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return SpeedtestRunRecord{}, ErrSpeedtestRunNotFound
	}
	return r, err
}

func (s *Store) ListSpeedtestRuns(ctx context.Context, filter SpeedtestRunFilter) ([]SpeedtestRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var clauses []string
	var args []any
	if v := strings.TrimSpace(filter.NodeID); v != "" {
		clauses = append(clauses, "node_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(filter.HostID); v != "" {
		clauses = append(clauses, "host_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(filter.SourceType); v != "" {
		clauses = append(clauses, "source_type = ?")
		args = append(args, v)
	}
	if v := strings.ToLower(strings.TrimSpace(filter.Mode)); v == "single" || v == "multi" {
		clauses = append(clauses, "mode = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(filter.TriggerSource); v != "" {
		clauses = append(clauses, "trigger_source = ?")
		args = append(args, v)
	}
	query := `
SELECT id, node_id, node_name, host_id, source_type, protocol, chain_summary, trigger_source, mode,
	target_group, upload_enabled, physical_nic, physical_ip, reachable, idle_rtt_ms, jitter_ms, loss_pct,
	cold_ttfb_ms, warm_ttfb_ms, sustained_down_mbps, loaded_down_rtt_ms, sustained_up_mbps, loaded_up_rtt_ms,
	bytes_used, duration_ms, pings_json, down_trend_json, up_trend_json, error, created_at
FROM speedtest_runs`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SpeedtestRunRecord, 0)
	for rows.Next() {
		r, serr := scanSpeedtestRun(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateProxyNodeSpeedtestMetrics updates ONLY live speedtest metrics on a proxy_node
// without overwriting user tier, tier_locked, detour_node_id, config_json, or secret_ref.
func (s *Store) UpdateProxyNodeSpeedtestMetrics(ctx context.Context, nodeID string, reachable bool, rttMs int, throughputMbps float64, testedAt string) error {
	db, err := s.getDB()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(nodeID)
	if cleanID == "" {
		return ErrProxyNodeNotFound
	}
	now := strings.TrimSpace(testedAt)
	if now == "" {
		now = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if !reachable {
		_, err = db.ExecContext(ctx, `
UPDATE proxy_nodes
SET last_tested_at = ?,
    status = CASE WHEN status = 'disabled' THEN 'disabled' ELSE 'degraded' END,
    updated_at = ?
WHERE id = ?`, now, now, cleanID)
		return err
	}
	_, err = db.ExecContext(ctx, `
UPDATE proxy_nodes
SET rtt_ms = ?,
    throughput_mbps = ?,
    last_tested_at = ?,
    status = CASE WHEN status = 'disabled' THEN 'disabled' ELSE 'active' END,
    updated_at = ?
WHERE id = ?`, rttMs, throughputMbps, now, now, cleanID)
	return err
}

func (s *Store) InsertRouteTraceRun(ctx context.Context, v *vault.Vault, rec RouteTraceRunRecord) (RouteTraceRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return RouteTraceRunRecord{}, err
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = "rtr_" + uuid.NewString()[:12]
	}
	if strings.TrimSpace(rec.OutboundHopsJSON) == "" {
		rec.OutboundHopsJSON = "[]"
	}
	if strings.TrimSpace(rec.ReturnHopsJSON) == "" {
		rec.ReturnHopsJSON = "[]"
	}
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if v != nil {
		rec.TargetName = v.ScrubText(rec.TargetName)
		rec.TargetAddress = v.ScrubText(rec.TargetAddress)
		rec.OutboundHopsJSON = v.ScrubJSON(rec.OutboundHopsJSON)
		rec.ReturnHopsJSON = v.ScrubJSON(rec.ReturnHopsJSON)
		rec.DetourAnomaly = v.ScrubText(rec.DetourAnomaly)
		rec.Summary = v.ScrubText(rec.Summary)
		rec.Error = v.ScrubText(rec.Error)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO route_trace_runs (
	id, target_type, target_id, target_name, target_address, host_id, physical_nic,
	can_return, outbound_grade, return_grade, outbound_hops_json, return_hops_json,
	detour_anomaly, summary, direct_rtt_ms, error, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, strings.TrimSpace(rec.TargetType), strings.TrimSpace(rec.TargetID),
		rec.TargetName, rec.TargetAddress, strings.TrimSpace(rec.HostID), strings.TrimSpace(rec.PhysicalNIC),
		boolToInt(rec.CanReturn), strings.TrimSpace(rec.OutboundGrade), strings.TrimSpace(rec.ReturnGrade),
		rec.OutboundHopsJSON, rec.ReturnHopsJSON, rec.DetourAnomaly, rec.Summary,
		rec.DirectRTTMs, rec.Error, rec.CreatedAt,
	)
	if err != nil {
		return RouteTraceRunRecord{}, err
	}
	return rec, nil
}

func scanRouteTraceRun(sc interface{ Scan(...any) error }) (RouteTraceRunRecord, error) {
	var r RouteTraceRunRecord
	var canRet int
	err := sc.Scan(
		&r.ID, &r.TargetType, &r.TargetID, &r.TargetName, &r.TargetAddress, &r.HostID, &r.PhysicalNIC,
		&canRet, &r.OutboundGrade, &r.ReturnGrade, &r.OutboundHopsJSON, &r.ReturnHopsJSON,
		&r.DetourAnomaly, &r.Summary, &r.DirectRTTMs, &r.Error, &r.CreatedAt,
	)
	if err != nil {
		return RouteTraceRunRecord{}, err
	}
	r.CanReturn = canRet != 0
	return r, nil
}

func (s *Store) ListRouteTraceRuns(ctx context.Context, targetID, hostID string, limit int) ([]RouteTraceRunRecord, error) {
	db, err := s.getDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	var clauses []string
	var args []any
	if v := strings.TrimSpace(targetID); v != "" {
		clauses = append(clauses, "target_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(hostID); v != "" {
		clauses = append(clauses, "host_id = ?")
		args = append(args, v)
	}
	query := `
SELECT id, target_type, target_id, target_name, target_address, host_id, physical_nic,
	can_return, outbound_grade, return_grade, outbound_hops_json, return_hops_json,
	detour_anomaly, summary, direct_rtt_ms, error, created_at
FROM route_trace_runs`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RouteTraceRunRecord, 0)
	for rows.Next() {
		r, serr := scanRouteTraceRun(rows)
		if serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetLatestRouteTraceRun(ctx context.Context, targetID string) (RouteTraceRunRecord, error) {
	runs, err := s.ListRouteTraceRuns(ctx, targetID, "", 1)
	if err != nil {
		return RouteTraceRunRecord{}, err
	}
	if len(runs) == 0 {
		return RouteTraceRunRecord{}, ErrRouteTraceRunNotFound
	}
	return runs[0], nil
}
