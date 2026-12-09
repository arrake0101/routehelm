package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/agent"
	"routehelm/internal/flow"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/subscription"
)

const (
	BuiltinSpeedtestScheduleFlowSlug = "node-speedtest-scheduled"
	DefaultQuotaCircuitBreakerPct    = 85.0
)

// SpeedtestQueueItemDTO describes one active or queued speedtest job in the global single-flight NIC coordinator.
type SpeedtestQueueItemDTO struct {
	JobID         string `json:"jobId"`
	ToolCallID    string `json:"toolCallId,omitempty"`
	NodeID        string `json:"nodeId"`
	NodeName      string `json:"nodeName"`
	HostID        string `json:"hostId,omitempty"`
	Protocol      string `json:"protocol"`
	TriggerSource string `json:"triggerSource"` // manual | cron | flow | agent
	Mode          string `json:"mode"`          // single | multi
	TargetGroup   string `json:"targetGroup"`   // cloudflare | cachefly | custom
	UploadEnabled bool   `json:"uploadEnabled"`
	Status        string `json:"status"` // running | queued
	EnqueuedAt    string `json:"enqueuedAt"`
}

// SpeedtestQueueStateDTO is emitted via "speedtest:queue" whenever the single-flight queue mutates.
type SpeedtestQueueStateDTO struct {
	Running bool                    `json:"running"`
	Active  *SpeedtestQueueItemDTO  `json:"active,omitempty"`
	Queued  []SpeedtestQueueItemDTO `json:"queued"`
}

// EnqueueSpeedtestsRequest queues 1..N ProxyNode IDs for sequential single-flight speedtesting.
type EnqueueSpeedtestsRequest struct {
	NodeIDs        []string `json:"nodeIds"`
	Mode           string   `json:"mode,omitempty"`           // default "single"
	TargetGroup    string   `json:"targetGroup,omitempty"`    // default "cloudflare"
	CustomProbeURL string   `json:"customProbeUrl,omitempty"` // optional when targetGroup=="custom"
	UploadEnabled  bool     `json:"uploadEnabled"`            // default false
	TriggerSource  string   `json:"triggerSource,omitempty"`  // default "manual"
	QuotaBreakPct  float64  `json:"quotaBreakPct,omitempty"`
}

// RunSpeedtestRequest executes one node speedtest synchronously through the global single-flight queue.
type RunSpeedtestRequest struct {
	NodeID         string  `json:"nodeId"`
	Mode           string  `json:"mode,omitempty"` // default "single"
	TargetGroup    string  `json:"targetGroup,omitempty"`
	CustomProbeURL string  `json:"customProbeUrl,omitempty"`
	UploadEnabled  bool    `json:"uploadEnabled"`
	TriggerSource  string  `json:"triggerSource,omitempty"`
	ToolCallID     string  `json:"toolCallId,omitempty"`
	QuotaBreakPct  float64 `json:"quotaBreakPct,omitempty"`
}

// SpeedtestRunDTO is the frontend/agent-ready representation of a persisted speedtest_runs row.
type SpeedtestRunDTO struct {
	ID                string    `json:"id"`
	JobID             string    `json:"jobId,omitempty"`
	NodeID            string    `json:"nodeId"`
	NodeName          string    `json:"nodeName"`
	HostID            string    `json:"hostId,omitempty"`
	SourceType        string    `json:"sourceType"`
	Protocol          string    `json:"protocol"`
	ChainSummary      string    `json:"chainSummary,omitempty"`
	TriggerSource     string    `json:"triggerSource"`
	Mode              string    `json:"mode"`
	TargetGroup       string    `json:"targetGroup"`
	UploadEnabled     bool      `json:"uploadEnabled"`
	PhysicalNIC       string    `json:"physicalNic,omitempty"`
	PhysicalIP        string    `json:"physicalIp,omitempty"`
	Reachable         bool      `json:"reachable"`
	SkippedQuota      bool      `json:"skippedQuota,omitempty"`
	IdleRTTMs         float64   `json:"idleRttMs"`
	JitterMs          float64   `json:"jitterMs"`
	LossPct           float64   `json:"lossPct"`
	ColdTTFBMs        int       `json:"coldTtfbMs"`
	WarmTTFBMs        int       `json:"warmTtfbMs"`
	SustainedDownMbps float64   `json:"sustainedDownMbps"`
	LoadedDownRTTMs   float64   `json:"loadedDownRttMs"`
	BufferbloatDownMs float64   `json:"bufferbloatDownMs"`
	SustainedUpMbps   float64   `json:"sustainedUpMbps"`
	LoadedUpRTTMs     float64   `json:"loadedUpRttMs"`
	BufferbloatUpMs   float64   `json:"bufferbloatUpMs"`
	BytesUsed         int64     `json:"bytesUsed"`
	DurationMs        int64     `json:"durationMs"`
	Pings             []float64 `json:"pings"`
	DownTrend         []float64 `json:"downTrend"`
	UpTrend           []float64 `json:"upTrend"`
	Error             string    `json:"error,omitempty"`
	CreatedAt         string    `json:"createdAt"`
}

// SpeedtestAnalyticsDTO summarizes historical daytime vs evening-peak performance for a node or host.
type SpeedtestAnalyticsDTO struct {
	NodeID              string  `json:"nodeId,omitempty"`
	HostID              string  `json:"hostId,omitempty"`
	TotalRuns           int     `json:"totalRuns"`
	ReachableRuns       int     `json:"reachableRuns"`
	DaytimeRuns         int     `json:"daytimeRuns"`
	DaytimeAvgMbps      float64 `json:"daytimeAvgMbps"`
	EveningPeakRuns     int     `json:"eveningPeakRuns"`
	EveningPeakAvgMbps  float64 `json:"eveningPeakAvgMbps"`
	EveningDropPct      float64 `json:"eveningDropPct"`
	MedianIdleRTTMs     float64 `json:"medianIdleRttMs"`
	AvgBufferbloatMs    float64 `json:"avgBufferbloatMs"`
	TotalBytesUsed      int64   `json:"totalBytesUsed"`
}

// SpeedtestScheduleDTO represents one unified Flow v2 Cron schedule driving `app.speedtest`.
type SpeedtestScheduleDTO struct {
	ID            string   `json:"id"`
	Slug          string   `json:"slug"`
	Name          string   `json:"name"`
	CronExpr      string   `json:"cronExpr"`
	Enabled       bool     `json:"enabled"`
	ScopeMode     string   `json:"scopeMode"` // "nodes" | "hosts" | "all_self_hosted"
	NodeIDs       []string `json:"nodeIds"`
	HostIDs       []string `json:"hostIds"`
	Mode          string   `json:"mode"` // default "single"
	TargetGroup   string   `json:"targetGroup"`
	UploadEnabled bool     `json:"uploadEnabled"`
	QuotaBreakPct float64  `json:"quotaBreakPct"`
	LastRunAt     string   `json:"lastRunAt,omitempty"`
	NextRunAt     string   `json:"nextRunAt,omitempty"`
	UpdatedAt     string   `json:"updatedAt,omitempty"`
}

// SaveSpeedtestScheduleInput creates or updates a unified Flow v2 speedtest Cron schedule.
type SaveSpeedtestScheduleInput struct {
	ID            string   `json:"id,omitempty"`
	Name          string   `json:"name"`
	CronExpr      string   `json:"cronExpr"`
	Enabled       bool     `json:"enabled"`
	ScopeMode     string   `json:"scopeMode,omitempty"` // "nodes" | "hosts" | "all_self_hosted"
	NodeIDs       []string `json:"nodeIds,omitempty"`
	HostIDs       []string `json:"hostIds,omitempty"`
	Mode          string   `json:"mode,omitempty"`        // default "single"
	TargetGroup   string   `json:"targetGroup,omitempty"` // default "cloudflare"
	UploadEnabled bool     `json:"uploadEnabled"`         // default false
	QuotaBreakPct float64  `json:"quotaBreakPct,omitempty"`
}

// RouteTargetDTO represents a selectable target in the independent Route Trajectory panel
// (supporting bare VPS hosts without proxy nodes, self-hosted VPS hosts, and external/chained node entry servers).
type RouteTargetDTO struct {
	TargetType        string `json:"targetType"` // "host" | "node"
	TargetID          string `json:"targetId"`
	Name              string `json:"name"`
	Address           string `json:"address"`
	Port              int    `json:"port"`
	Region            string `json:"region,omitempty"`
	Provider          string `json:"provider,omitempty"`
	SourceCategory    string `json:"sourceCategory"` // "self_hosted" | "bare_host" | "external_node"
	HostID            string `json:"hostId,omitempty"`
	NodeID            string `json:"nodeId,omitempty"`
	Protocol          string `json:"protocol,omitempty"`
	ChainSummary      string `json:"chainSummary,omitempty"`
	IsBareHost        bool   `json:"isBareHost"`
	CanReturn         bool   `json:"canReturn"`
	NodeCount         int    `json:"nodeCount"`
	LastOutboundGrade string `json:"lastOutboundGrade,omitempty"`
	LastReturnGrade   string `json:"lastReturnGrade,omitempty"`
	LastDirectRTTMs   int    `json:"lastDirectRttMs"`
	LastTestedAt      string `json:"lastTestedAt,omitempty"`
}

// RunRouteTraceInput triggers a real outbound (+ optional SSH return) route trace.
type RunRouteTraceInput struct {
	TargetType   string `json:"targetType,omitempty"` // "host" | "node" (auto-detected if omitted)
	TargetID     string `json:"targetId"`
	ProbeSource  string `json:"probeSource,omitempty"` // "auto_public" (default) | "cm_public" | "ct_public" | "cu_public" | "local_nic"
	OutboundOnly bool   `json:"outboundOnly,omitempty"`
	ReturnOnly   bool   `json:"returnOnly,omitempty"`
	ToolCallID   string `json:"toolCallId,omitempty"`
}

// RouteTraceRunDTO represents one completed route trajectory run ready for UI & AI diagnosis.
type RouteTraceRunDTO struct {
	ID            string           `json:"id"`
	TargetType    string           `json:"targetType"`
	TargetID      string           `json:"targetId"`
	TargetName    string           `json:"targetName"`
	TargetAddress string           `json:"targetAddress"`
	HostID        string           `json:"hostId,omitempty"`
	PhysicalNIC   string           `json:"physicalNic,omitempty"`
	CanReturn     bool             `json:"canReturn"`
	OutboundGrade string           `json:"outboundGrade"`
	ReturnGrade   string           `json:"returnGrade"`
	OutboundHops  []probe.RouteHop `json:"outboundHops"`
	ReturnHops    []probe.RouteHop `json:"returnHops"`
	DetourAnomaly string           `json:"detourAnomaly,omitempty"`
	Summary       string           `json:"summary"`
	DirectRTTMs   int              `json:"directRttMs"`
	Error         string           `json:"error,omitempty"`
	CreatedAt     string           `json:"createdAt"`
}

type speedtestJob struct {
	item           SpeedtestQueueItemDTO
	customProbeURL string
	quotaBreakPct  float64
	doneCh         chan speedtestJobOutcome
	adHocReq       *probe.SpeedtestV2Request
	adHocDoneCh    chan adHocSpeedtestOutcome
}

type speedtestJobOutcome struct {
	dto SpeedtestRunDTO
	err error
}

type adHocSpeedtestOutcome struct {
	res probe.SpeedtestV2Result
	err error
}

// SpeedtestService coordinates global single-flight node speedtests, unified Flow v2 Cron schedules,
// and real bidirectional route trajectory inspection.
type SpeedtestService struct {
	deps *Deps

	mu           sync.Mutex
	closed       bool
	active       *speedtestJob
	activeCancel context.CancelFunc
	queue        []*speedtestJob
	wakeCh       chan struct{}
	idleNotifyCh chan struct{}
}

func NewSpeedtestService(deps *Deps) *SpeedtestService {
	svc := &SpeedtestService{
		deps:         deps,
		wakeCh:       make(chan struct{}, 1),
		idleNotifyCh: make(chan struct{}),
	}
	close(svc.idleNotifyCh) // initially idle
	if deps != nil {
		deps.goBackground(svc.workerLoop)
	}
	return svc
}

func (s *SpeedtestService) ActiveCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.queue)
	if s.active != nil {
		n++
	}
	return n
}

func (s *SpeedtestService) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	cancel := s.activeCancel
	queued := s.queue
	s.queue = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, j := range queued {
		if j.doneCh != nil {
			j.doneCh <- speedtestJobOutcome{err: context.Canceled}
			close(j.doneCh)
		}
		if j.adHocDoneCh != nil {
			j.adHocDoneCh <- adHocSpeedtestOutcome{err: context.Canceled}
			close(j.adHocDoneCh)
		}
	}
}

func (s *SpeedtestService) snapshotQueueLocked() SpeedtestQueueStateDTO {
	st := SpeedtestQueueStateDTO{
		Running: s.active != nil,
		Queued:  make([]SpeedtestQueueItemDTO, 0, len(s.queue)),
	}
	if s.active != nil {
		cp := s.active.item
		cp.Status = "running"
		st.Active = &cp
	}
	for _, q := range s.queue {
		cp := q.item
		cp.Status = "queued"
		st.Queued = append(st.Queued, cp)
	}
	return st
}

func (s *SpeedtestService) emitQueueState() SpeedtestQueueStateDTO {
	s.mu.Lock()
	st := s.snapshotQueueLocked()
	s.mu.Unlock()
	if s.deps != nil {
		s.deps.Emit("speedtest:queue", st)
	}
	return st
}

func (s *SpeedtestService) GetQueueState() SpeedtestQueueStateDTO {
	if s == nil {
		return SpeedtestQueueStateDTO{Queued: []SpeedtestQueueItemDTO{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotQueueLocked()
}

// WaitForNICIdle waits briefly if a bandwidth-heavy speedtest is actively saturating the local NIC
// so concurrent route traces never suffer artificial local bufferbloat jitter.
func (s *SpeedtestService) WaitForNICIdle(ctx context.Context, maxWait time.Duration) {
	if s == nil {
		return
	}
	if maxWait <= 0 {
		maxWait = 25 * time.Second
	}
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		isBusy := s.active != nil
		waitCh := s.idleNotifyCh
		s.mu.Unlock()
		if !isBusy {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-waitCh:
		}
	}
}

func normalizeSpeedtestMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), probe.SpeedtestModeMulti) {
		return probe.SpeedtestModeMulti
	}
	return probe.SpeedtestModeSingle
}

func normalizeSpeedtestTargetGroup(raw, customURL string) string {
	g := strings.ToLower(strings.TrimSpace(raw))
	switch g {
	case probe.SpeedtestTargetCacheFly:
		return probe.SpeedtestTargetCacheFly
	case probe.SpeedtestTargetCustom:
		return probe.SpeedtestTargetCustom
	default:
		if strings.TrimSpace(customURL) != "" && g == "" {
			return probe.SpeedtestTargetCustom
		}
		return probe.SpeedtestTargetCloudflare
	}
}

// EnqueueSpeedtests adds 1..N ProxyNodes to the strict single-flight FIFO queue and returns immediately.
func (s *SpeedtestService) EnqueueSpeedtests(req EnqueueSpeedtestsRequest) (SpeedtestQueueStateDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return SpeedtestQueueStateDTO{}, errors.New("speedtest service unavailable")
	}
	if len(req.NodeIDs) == 0 {
		return s.GetQueueState(), fmt.Errorf("%w: at least one nodeId is required", ErrInvalidInput)
	}
	mode := normalizeSpeedtestMode(req.Mode)
	targetGroup := normalizeSpeedtestTargetGroup(req.TargetGroup, req.CustomProbeURL)
	if _, err := probe.ResolveSpeedtestEndpoints(targetGroup, req.CustomProbeURL); err != nil {
		return s.GetQueueState(), fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	trig := strings.TrimSpace(req.TriggerSource)
	if trig == "" {
		trig = "manual"
	}

	ctx := context.Background()
	var toAdd []*speedtestJob
	seen := make(map[string]bool)
	for _, rawID := range req.NodeIDs {
		nid := strings.TrimSpace(rawID)
		if nid == "" || seen[nid] {
			continue
		}
		seen[nid] = true
		nodeRec, err := s.deps.Store.GetProxyNode(ctx, nid)
		if err != nil {
			if len(req.NodeIDs) == 1 {
				return s.GetQueueState(), s.deps.scrubErr(err)
			}
			continue
		}
		toAdd = append(toAdd, &speedtestJob{
			item: SpeedtestQueueItemDTO{
				JobID:         "spdj_" + uuid.NewString()[:10],
				NodeID:        nodeRec.ID,
				NodeName:      nodeRec.Name,
				HostID:        nodeRec.HostID,
				Protocol:      nodeRec.Protocol,
				TriggerSource: trig,
				Mode:          mode,
				TargetGroup:   targetGroup,
				UploadEnabled: req.UploadEnabled,
				Status:        "queued",
				EnqueuedAt:    time.Now().UTC().Format(time.RFC3339),
			},
			customProbeURL: strings.TrimSpace(req.CustomProbeURL),
			quotaBreakPct:  req.QuotaBreakPct,
		})
	}
	if len(toAdd) == 0 {
		return s.GetQueueState(), store.ErrProxyNodeNotFound
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return SpeedtestQueueStateDTO{}, errors.New("speedtest service is shutting down")
	}
	for _, cand := range toAdd {
		duplicate := s.active != nil && s.active.item.NodeID == cand.item.NodeID
		if !duplicate {
			for _, ex := range s.queue {
				if ex.item.NodeID == cand.item.NodeID {
					duplicate = true
					break
				}
			}
		}
		if !duplicate {
			s.queue = append(s.queue, cand)
		}
	}
	s.mu.Unlock()

	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
	return s.emitQueueState(), nil
}

// RunSpeedtest runs one node speedtest synchronously through the global single-flight FIFO queue.
func (s *SpeedtestService) RunSpeedtest(req RunSpeedtestRequest) (SpeedtestRunDTO, error) {
	return s.RunSpeedtestContext(context.Background(), req)
}

// RunSpeedtestContext runs one node speedtest synchronously with caller cancellation (used by Flow v2 & Agent tools).
func (s *SpeedtestService) RunSpeedtestContext(ctx context.Context, req RunSpeedtestRequest) (SpeedtestRunDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return SpeedtestRunDTO{}, errors.New("speedtest service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	nid := strings.TrimSpace(req.NodeID)
	if nid == "" {
		return SpeedtestRunDTO{}, fmt.Errorf("%w: nodeId is required", ErrInvalidInput)
	}
	mode := normalizeSpeedtestMode(req.Mode)
	targetGroup := normalizeSpeedtestTargetGroup(req.TargetGroup, req.CustomProbeURL)
	if _, err := probe.ResolveSpeedtestEndpoints(targetGroup, req.CustomProbeURL); err != nil {
		return SpeedtestRunDTO{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	nodeRec, err := s.deps.Store.GetProxyNode(ctx, nid)
	if err != nil {
		return SpeedtestRunDTO{}, s.deps.scrubErr(err)
	}
	trig := strings.TrimSpace(req.TriggerSource)
	if trig == "" {
		trig = "manual"
	}

	doneCh := make(chan speedtestJobOutcome, 1)
	job := &speedtestJob{
		item: SpeedtestQueueItemDTO{
			JobID:         "spdj_" + uuid.NewString()[:10],
			ToolCallID:    strings.TrimSpace(req.ToolCallID),
			NodeID:        nodeRec.ID,
			NodeName:      nodeRec.Name,
			HostID:        nodeRec.HostID,
			Protocol:      nodeRec.Protocol,
			TriggerSource: trig,
			Mode:          mode,
			TargetGroup:   targetGroup,
			UploadEnabled: req.UploadEnabled,
			Status:        "queued",
			EnqueuedAt:    time.Now().UTC().Format(time.RFC3339),
		},
		customProbeURL: strings.TrimSpace(req.CustomProbeURL),
		quotaBreakPct:  req.QuotaBreakPct,
		doneCh:         doneCh,
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return SpeedtestRunDTO{}, errors.New("speedtest service is shutting down")
	}
	s.queue = append(s.queue, job)
	s.mu.Unlock()

	s.emitQueueState()
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}

	select {
	case <-ctx.Done():
		_, _ = s.CancelSpeedtest(job.item.JobID)
		return SpeedtestRunDTO{}, ctx.Err()
	case out := <-doneCh:
		return out.dto, s.deps.scrubErr(out.err)
	}
}

// RunAdHocProtocolSpeedtest executes a single ad-hoc isolated sing-box v2 speedtest (e.g. from Flow onboarding Step 4)
// through the exact same single-flight NIC worker loop and speed.skk.moe engine used by the Speedtest workbench.
func (s *SpeedtestService) RunAdHocProtocolSpeedtest(ctx context.Context, req probe.SpeedtestV2Request) (probe.SpeedtestV2Result, error) {
	if s == nil || s.deps == nil {
		return probe.SpeedtestV2Result{}, errors.New("speedtest service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req.Mode = normalizeSpeedtestMode(req.Mode)
	req.TargetGroup = normalizeSpeedtestTargetGroup(req.TargetGroup, req.CustomProbeURL)
	if _, err := probe.ResolveSpeedtestEndpoints(req.TargetGroup, req.CustomProbeURL); err != nil {
		return probe.SpeedtestV2Result{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if strings.TrimSpace(req.JobID) == "" {
		req.JobID = "spdj_" + uuid.NewString()[:10]
	}
	if strings.TrimSpace(req.TriggerSource) == "" {
		req.TriggerSource = "flow_onboarding"
	}
	if strings.TrimSpace(req.DataDir) == "" {
		req.DataDir = strings.TrimSpace(s.deps.Paths.DataDir)
		if req.DataDir == "" {
			req.DataDir = s.deps.Paths.HomeDir
		}
	}
	if strings.TrimSpace(req.CustomSingBoxPath) == "" && s.deps.Config != nil {
		req.CustomSingBoxPath = strings.TrimSpace(s.deps.Config.Get().LocalProxy.CustomBinPath)
	}
	userProgress := req.OnProgress
	req.OnProgress = func(ev probe.SpeedtestV2Progress) {
		s.deps.Emit("speedtest:progress", ev)
		if userProgress != nil {
			userProgress(ev)
		}
	}

	reqCopy := req
	doneCh := make(chan adHocSpeedtestOutcome, 1)
	job := &speedtestJob{
		item: SpeedtestQueueItemDTO{
			JobID:         reqCopy.JobID,
			ToolCallID:    strings.TrimSpace(reqCopy.ToolCallID),
			NodeID:        strings.TrimSpace(reqCopy.NodeID),
			NodeName:      strings.TrimSpace(reqCopy.NodeName),
			HostID:        strings.TrimSpace(reqCopy.HostID),
			Protocol:      strings.TrimSpace(reqCopy.Protocol),
			TriggerSource: reqCopy.TriggerSource,
			Mode:          reqCopy.Mode,
			TargetGroup:   reqCopy.TargetGroup,
			UploadEnabled: reqCopy.UploadEnabled,
			Status:        "queued",
			EnqueuedAt:    time.Now().UTC().Format(time.RFC3339),
		},
		adHocReq:    &reqCopy,
		adHocDoneCh: doneCh,
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return probe.SpeedtestV2Result{}, errors.New("speedtest service is shutting down")
	}
	s.queue = append(s.queue, job)
	s.mu.Unlock()

	s.emitQueueState()
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}

	select {
	case <-ctx.Done():
		_, _ = s.CancelSpeedtest(job.item.JobID)
		return probe.SpeedtestV2Result{}, ctx.Err()
	case out := <-doneCh:
		return out.res, s.deps.scrubErr(out.err)
	}
}

// CancelSpeedtest aborts an active speedtest or removes a queued job (pass "" or "all" to cancel everything).
func (s *SpeedtestService) CancelSpeedtest(jobOrNodeID string) (SpeedtestQueueStateDTO, error) {
	if s == nil {
		return SpeedtestQueueStateDTO{}, nil
	}
	target := strings.TrimSpace(jobOrNodeID)
	cancelAll := target == "" || strings.EqualFold(target, "all")

	var cancelFn context.CancelFunc
	var cancelledWaiters []chan speedtestJobOutcome
	var cancelledAdHoc []chan adHocSpeedtestOutcome

	s.mu.Lock()
	if cancelAll {
		cancelFn = s.activeCancel
		for _, q := range s.queue {
			if q.doneCh != nil {
				cancelledWaiters = append(cancelledWaiters, q.doneCh)
			}
			if q.adHocDoneCh != nil {
				cancelledAdHoc = append(cancelledAdHoc, q.adHocDoneCh)
			}
		}
		s.queue = nil
	} else {
		if s.active != nil && (s.active.item.JobID == target || s.active.item.NodeID == target) {
			cancelFn = s.activeCancel
		}
		kept := make([]*speedtestJob, 0, len(s.queue))
		for _, q := range s.queue {
			if q.item.JobID == target || q.item.NodeID == target {
				if q.doneCh != nil {
					cancelledWaiters = append(cancelledWaiters, q.doneCh)
				}
				if q.adHocDoneCh != nil {
					cancelledAdHoc = append(cancelledAdHoc, q.adHocDoneCh)
				}
				continue
			}
			kept = append(kept, q)
		}
		s.queue = kept
	}
	s.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	for _, ch := range cancelledWaiters {
		ch <- speedtestJobOutcome{err: context.Canceled}
		close(ch)
	}
	for _, ch := range cancelledAdHoc {
		ch <- adHocSpeedtestOutcome{err: context.Canceled}
		close(ch)
	}
	return s.emitQueueState(), nil
}

func (s *SpeedtestService) workerLoop(bgCtx context.Context) {
	for {
		select {
		case <-bgCtx.Done():
			return
		case <-s.wakeCh:
		}

		for {
			if bgCtx.Err() != nil {
				return
			}
			s.mu.Lock()
			if s.closed || len(s.queue) == 0 {
				s.mu.Unlock()
				break
			}
			job := s.queue[0]
			s.queue = s.queue[1:]
			jobCtx, jobCancel := context.WithCancel(bgCtx)
			s.active = job
			s.activeCancel = jobCancel
			// Mark NIC busy channel open
			busyCh := make(chan struct{})
			s.idleNotifyCh = busyCh
			s.mu.Unlock()

			s.emitQueueState()

			if job.adHocReq != nil {
				var res probe.SpeedtestV2Result
				var err error
				if !probe.HasSpeedtestV2RunnerForTest() {
					err = s.deps.ensureManagedSingBoxForSpeedtest(jobCtx, job.adHocReq.DataDir, job.adHocReq.CustomSingBoxPath)
				}
				if err == nil {
					runCtx, runCancel := context.WithTimeout(jobCtx, 55*time.Second)
					res, err = probe.RunIsolatedNodeSpeedtestV2(runCtx, s.deps.Vault, *job.adHocReq)
					runCancel()
				} else {
					res = probe.SpeedtestV2Result{
						Mode:          job.adHocReq.Mode,
						TargetGroup:   job.adHocReq.TargetGroup,
						UploadEnabled: job.adHocReq.UploadEnabled,
						Error:         s.deps.scrubErr(err).Error(),
					}
					if job.adHocReq.OnProgress != nil {
						phase := "error"
						if errors.Is(err, context.Canceled) && jobCtx.Err() != nil {
							phase = "cancelled"
						}
						job.adHocReq.OnProgress(probe.SpeedtestV2Progress{
							JobID:         job.adHocReq.JobID,
							ToolCallID:    job.adHocReq.ToolCallID,
							NodeID:        job.adHocReq.NodeID,
							NodeName:      job.adHocReq.NodeName,
							HostID:        job.adHocReq.HostID,
							Protocol:      job.adHocReq.Protocol,
							ChainSummary:  job.adHocReq.ChainSummary,
							TriggerSource: job.adHocReq.TriggerSource,
							Mode:          job.adHocReq.Mode,
							TargetGroup:   job.adHocReq.TargetGroup,
							UploadEnabled: job.adHocReq.UploadEnabled,
							Phase:         phase,
							Error:         res.Error,
						})
					}
				}
				jobCancel()

				s.mu.Lock()
				s.active = nil
				s.activeCancel = nil
				close(busyCh)
				s.mu.Unlock()

				s.emitQueueState()

				if job.adHocDoneCh != nil {
					job.adHocDoneCh <- adHocSpeedtestOutcome{res: res, err: err}
					close(job.adHocDoneCh)
				}
				continue
			}

			dto, err := s.executeSingleJob(jobCtx, job)
			jobCancel()

			s.mu.Lock()
			s.active = nil
			s.activeCancel = nil
			close(busyCh)
			s.mu.Unlock()

			s.emitQueueState()

			if job.doneCh != nil {
				job.doneCh <- speedtestJobOutcome{dto: dto, err: err}
				close(job.doneCh)
			}
		}
	}
}

func (s *SpeedtestService) executeSingleJob(ctx context.Context, job *speedtestJob) (SpeedtestRunDTO, error) {
	d := s.deps
	nodeRec, err := d.Store.GetProxyNode(ctx, job.item.NodeID)
	if err != nil {
		return SpeedtestRunDTO{}, err
	}

	// Check Host Monthly Bandwidth Quota Circuit-Breaker (default 85% for scheduled/cron runs or when quotaBreakPct > 0)
	quotaLimit := job.quotaBreakPct
	if quotaLimit <= 0 && (job.item.TriggerSource == "cron" || job.item.TriggerSource == "schedule") {
		quotaLimit = DefaultQuotaCircuitBreakerPct
	}
	if quotaLimit > 0 && strings.TrimSpace(nodeRec.HostID) != "" {
		if hostRec, herr := d.Store.GetHost(ctx, nodeRec.HostID); herr == nil && hostRec.MonthlyBwGB > 0 {
			usedPct := (hostRec.UsedBwGB / hostRec.MonthlyBwGB) * 100.0
			if usedPct >= quotaLimit {
				msg := fmt.Sprintf("quota circuit-breaker triggered: host %s bandwidth usage %.1f%% >= %.0f%% threshold; heavy speedtest skipped",
					hostRec.Name, usedPct, quotaLimit)
				saved, _ := d.Store.InsertSpeedtestRun(context.Background(), d.Vault, store.SpeedtestRunRecord{
					NodeID:        nodeRec.ID,
					NodeName:      nodeRec.Name,
					HostID:        nodeRec.HostID,
					SourceType:    nodeRec.SourceType,
					Protocol:      nodeRec.Protocol,
					TriggerSource: job.item.TriggerSource,
					Mode:          job.item.Mode,
					TargetGroup:   job.item.TargetGroup,
					UploadEnabled: job.item.UploadEnabled,
					Reachable:     true,
					IdleRTTMs:     float64(nodeRec.RTTMs),
					Error:         msg,
				})
				dto := speedtestRecordToDTO(saved)
				dto.JobID = job.item.JobID
				dto.SkippedQuota = true
				d.Emit("speedtest:progress", probe.SpeedtestV2Progress{
					JobID:         job.item.JobID,
					ToolCallID:    job.item.ToolCallID,
					NodeID:        nodeRec.ID,
					NodeName:      nodeRec.Name,
					HostID:        nodeRec.HostID,
					Protocol:      nodeRec.Protocol,
					TriggerSource: job.item.TriggerSource,
					Mode:          job.item.Mode,
					TargetGroup:   job.item.TargetGroup,
					UploadEnabled: job.item.UploadEnabled,
					Phase:         "done",
					ProgressPct:   100,
					Error:         msg,
				})
				return dto, nil
			}
		}
	}

	// Pre-inspect node chain metadata & preferred physical NIC
	preferredNIC := ""
	if strings.TrimSpace(nodeRec.HostID) != "" {
		if hostRec, herr := d.Store.GetHost(ctx, nodeRec.HostID); herr == nil {
			preferredNIC = strings.TrimSpace(hostRec.SSHBindNIC)
		}
	}
	dataDir := strings.TrimSpace(d.Paths.DataDir)
	if dataDir == "" {
		dataDir = d.Paths.HomeDir
	}
	customSingBox := ""
	if d.Config != nil {
		customSingBox = strings.TrimSpace(d.Config.Get().LocalProxy.CustomBinPath)
	}

	// Quick dry-compile on dummy port 1080 to capture EntryServer & ChainSummary (secrets wiped immediately)
	var entryServer = nodeRec.Server
	var chainSummary = fmt.Sprintf("%s (%s)", nodeRec.Name, strings.ToUpper(nodeRec.Protocol))
	if d.Subscription != nil {
		preComp, perr := d.Subscription.CompileIsolatedNodeTestConfig(ctx, subscription.IsolatedNodeCompileOptions{
			NodeID:    nodeRec.ID,
			SocksPort: 1080,
		})
		clear(preComp.ConfigJSON)
		subscription.WipeSecrets(preComp.ExtraSecrets)
		if perr != nil {
			errStr := d.scrubErr(perr).Error()
			saved, _ := d.Store.InsertSpeedtestRun(context.Background(), d.Vault, store.SpeedtestRunRecord{
				NodeID:        nodeRec.ID,
				NodeName:      nodeRec.Name,
				HostID:        nodeRec.HostID,
				SourceType:    nodeRec.SourceType,
				Protocol:      nodeRec.Protocol,
				ChainSummary:  chainSummary,
				TriggerSource: job.item.TriggerSource,
				Mode:          job.item.Mode,
				TargetGroup:   job.item.TargetGroup,
				UploadEnabled: job.item.UploadEnabled,
				Reachable:     false,
				Error:         errStr,
			})
			d.Emit("speedtest:progress", probe.SpeedtestV2Progress{
				JobID:         job.item.JobID,
				ToolCallID:    job.item.ToolCallID,
				NodeID:        nodeRec.ID,
				NodeName:      nodeRec.Name,
				HostID:        nodeRec.HostID,
				Protocol:      nodeRec.Protocol,
				ChainSummary:  chainSummary,
				TriggerSource: job.item.TriggerSource,
				Mode:          job.item.Mode,
				TargetGroup:   job.item.TargetGroup,
				UploadEnabled: job.item.UploadEnabled,
				Phase:         "error",
				Error:         errStr,
			})
			dto := speedtestRecordToDTO(saved)
			dto.JobID = job.item.JobID
			return dto, perr
		}
		entryServer = preComp.EntryServer
		chainSummary = preComp.ChainSummary
	}

	// On Slim installs (no custom/bundled/managed/compatible-PATH sing-box and no test stub),
	// seamlessly download and SHA-256 verify the official sing-box release before starting the
	// 55s benchmark timer so Speedtest works out of the box just like Local Proxy.
	if !probe.HasSpeedtestV2RunnerForTest() {
		if dlErr := d.ensureManagedSingBoxForSpeedtest(ctx, dataDir, customSingBox); dlErr != nil {
			if errors.Is(dlErr, context.Canceled) && ctx.Err() != nil {
				return SpeedtestRunDTO{JobID: job.item.JobID, NodeID: nodeRec.ID, NodeName: nodeRec.Name, Error: "cancelled"}, context.Canceled
			}
			errStr := d.scrubErr(dlErr).Error()
			saved, _ := d.Store.InsertSpeedtestRun(context.Background(), d.Vault, store.SpeedtestRunRecord{
				NodeID:        nodeRec.ID,
				NodeName:      nodeRec.Name,
				HostID:        nodeRec.HostID,
				SourceType:    nodeRec.SourceType,
				Protocol:      nodeRec.Protocol,
				ChainSummary:  chainSummary,
				TriggerSource: job.item.TriggerSource,
				Mode:          job.item.Mode,
				TargetGroup:   job.item.TargetGroup,
				UploadEnabled: job.item.UploadEnabled,
				Reachable:     false,
				Error:         errStr,
			})
			d.Emit("speedtest:progress", probe.SpeedtestV2Progress{
				JobID:         job.item.JobID,
				ToolCallID:    job.item.ToolCallID,
				NodeID:        nodeRec.ID,
				NodeName:      nodeRec.Name,
				HostID:        nodeRec.HostID,
				Protocol:      nodeRec.Protocol,
				ChainSummary:  chainSummary,
				TriggerSource: job.item.TriggerSource,
				Mode:          job.item.Mode,
				TargetGroup:   job.item.TargetGroup,
				UploadEnabled: job.item.UploadEnabled,
				Phase:         "error",
				Error:         errStr,
			})
			dto := speedtestRecordToDTO(saved)
			dto.JobID = job.item.JobID
			return dto, dlErr
		}
	}

	runCtx, runCancel := context.WithTimeout(ctx, 55*time.Second)
	defer runCancel()

	v2Req := probe.SpeedtestV2Request{
		JobID:             job.item.JobID,
		ToolCallID:        job.item.ToolCallID,
		NodeID:            nodeRec.ID,
		NodeName:          nodeRec.Name,
		HostID:            nodeRec.HostID,
		Protocol:          nodeRec.Protocol,
		EntryServer:       entryServer,
		ChainSummary:      chainSummary,
		TriggerSource:     job.item.TriggerSource,
		Mode:              job.item.Mode,
		TargetGroup:       job.item.TargetGroup,
		CustomProbeURL:    job.customProbeURL,
		UploadEnabled:     job.item.UploadEnabled,
		DataDir:           dataDir,
		CustomSingBoxPath: customSingBox,
		PreferredNIC:      preferredNIC,
		CompileConfig: func(cctx context.Context, socksPort int, nicName string, localIP net.IP) ([]byte, []string, error) {
			comp, cerr := d.Subscription.CompileIsolatedNodeTestConfig(cctx, subscription.IsolatedNodeCompileOptions{
				NodeID:      nodeRec.ID,
				SocksPort:   socksPort,
				BindNIC:     nicName,
				BindLocalIP: localIP,
			})
			if cerr != nil {
				clear(comp.ConfigJSON)
				subscription.WipeSecrets(comp.ExtraSecrets)
				return nil, nil, cerr
			}
			return comp.ConfigJSON, comp.ExtraSecrets, nil
		},
		OnProgress: func(ev probe.SpeedtestV2Progress) {
			d.Emit("speedtest:progress", ev)
		},
	}

	res, runErr := probe.RunIsolatedNodeSpeedtestV2(runCtx, d.Vault, v2Req)
	if errors.Is(runErr, context.Canceled) && ctx.Err() != nil {
		return SpeedtestRunDTO{JobID: job.item.JobID, NodeID: nodeRec.ID, NodeName: nodeRec.Name, Error: "cancelled"}, context.Canceled
	}

	pingsBytes, _ := json.Marshal(nonNilFloats(res.Pings))
	downBytes, _ := json.Marshal(nonNilFloats(res.DownTrend))
	upBytes, _ := json.Marshal(nonNilFloats(res.UpTrend))
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)

	rec := store.SpeedtestRunRecord{
		NodeID:            nodeRec.ID,
		NodeName:          nodeRec.Name,
		HostID:            nodeRec.HostID,
		SourceType:        nodeRec.SourceType,
		Protocol:          nodeRec.Protocol,
		ChainSummary:      chainSummary,
		TriggerSource:     job.item.TriggerSource,
		Mode:              res.Mode,
		TargetGroup:       res.TargetGroup,
		UploadEnabled:     res.UploadEnabled,
		PhysicalNIC:       res.PhysicalNIC,
		PhysicalIP:        res.PhysicalIP,
		Reachable:         res.Reachable,
		IdleRTTMs:         res.IdleRTTMs,
		JitterMs:          res.JitterMs,
		LossPct:           res.LossPct,
		ColdTTFBMs:        res.ColdTTFBMs,
		WarmTTFBMs:        res.WarmTTFBMs,
		SustainedDownMbps: res.SustainedDownMbps,
		LoadedDownRTTMs:   res.LoadedDownRTTMs,
		SustainedUpMbps:   res.SustainedUpMbps,
		LoadedUpRTTMs:     res.LoadedUpRTTMs,
		BytesUsed:         res.BytesUsed,
		DurationMs:        res.DurationMs,
		PingsJSON:         string(pingsBytes),
		DownTrendJSON:     string(downBytes),
		UpTrendJSON:       string(upBytes),
		Error:             res.Error,
		CreatedAt:         nowStr,
	}
	saved, serr := d.Store.InsertSpeedtestRun(context.Background(), d.Vault, rec)
	if serr != nil {
		saved = rec
	}

	// Update proxy_nodes live metrics without touching user tier / detour / config!
	rttInt := int(math.Round(res.IdleRTTMs))
	if rttInt <= 0 && res.ColdTTFBMs > 0 {
		rttInt = res.ColdTTFBMs
	}
	_ = d.Store.UpdateProxyNodeSpeedtestMetrics(context.Background(), nodeRec.ID, res.Reachable, rttInt, res.SustainedDownMbps, nowStr)
	d.Emit("subscription:updated", map[string]any{"kind": "node", "action": "speedtest", "id": nodeRec.ID})

	// If self-hosted node succeeded, refresh host speed auto-tag cleanly
	if res.Reachable && strings.TrimSpace(nodeRec.HostID) != "" && res.SustainedDownMbps > 0 {
		speedTone := "info"
		if res.SustainedDownMbps >= 150 {
			speedTone = "ok"
		} else if res.SustainedDownMbps < 30 {
			speedTone = "warn"
		}
		tagLabel := fmt.Sprintf("%.0f Mbps", res.SustainedDownMbps)
		if updatedHost, herr := d.Store.UpsertHostAutoTags(context.Background(), nodeRec.HostID, map[string]store.AutoTagEntry{
			store.AutoTagDimSpeed: {
				Value:     tagLabel,
				LabelZh:   tagLabel,
				LabelEn:   tagLabel,
				Tone:      speedTone,
				Source:    "speedtest_v2",
				UpdatedAt: nowStr,
			},
		}, nil); herr == nil {
			d.Emit("vps:updated", updatedHost)
		}
	}

	dto := speedtestRecordToDTO(saved)
	dto.JobID = job.item.JobID
	return dto, runErr
}

func (d *Deps) ensureManagedSingBoxForSpeedtest(ctx context.Context, dataDir, customBinPath string) error {
	if d == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	customBin := strings.TrimSpace(customBinPath)
	if customBin == "" && d.Config != nil {
		customBin = strings.TrimSpace(d.Config.Get().LocalProxy.CustomBinPath)
	}
	if customBin != "" {
		return nil
	}

	effDataDir := strings.TrimSpace(dataDir)
	if effDataDir == "" {
		effDataDir = strings.TrimSpace(d.Paths.DataDir)
		if effDataDir == "" {
			effDataDir = strings.TrimSpace(d.Paths.HomeDir)
		}
	}
	if binPath, _ := probe.ResolveSingBoxBinary(effDataDir, ""); binPath != "" {
		return nil
	}

	mirrorURL := ""
	if d.Config != nil {
		mirrorURL = strings.TrimSpace(d.Config.Get().LocalProxy.MirrorURL)
	}
	if d.Logs != nil {
		d.Logs.Publish(CategorySystem, "info", "speedtest.kernel", "Managed sing-box binary not found; downloading official SHA-256 verified release on demand for speedtest", nil)
	}

	dlCtx, dlCancel := context.WithTimeout(ctx, 5*time.Minute)
	defer dlCancel()

	if d.ProxySvc != nil && d.Proxy != nil && filepath.Clean(effDataDir) == filepath.Clean(d.ProxySvc.effectiveDataDir()) {
		_, dlErr := d.ProxySvc.downloadKernelInternal(dlCtx, "", mirrorURL, true)
		if dlErr != nil {
			if errors.Is(dlErr, context.Canceled) && ctx.Err() != nil {
				return context.Canceled
			}
			return fmt.Errorf("%w: automatic official sing-box download failed (%v)", probe.ErrManagedSingBoxMissing, dlErr)
		}
		return nil
	}

	if _, dlErr := probe.EnsureManagedSingBox(dlCtx, probe.EnsureManagedSingBoxOptions{
		DataDir:   effDataDir,
		MirrorURL: mirrorURL,
	}); dlErr != nil {
		if errors.Is(dlErr, context.Canceled) && ctx.Err() != nil {
			return context.Canceled
		}
		return fmt.Errorf("%w: automatic official sing-box download failed (%v)", probe.ErrManagedSingBoxMissing, dlErr)
	}
	return nil
}

func nonNilFloats(in []float64) []float64 {
	if in == nil {
		return []float64{}
	}
	return in
}

func speedtestRecordToDTO(r store.SpeedtestRunRecord) SpeedtestRunDTO {
	var pings, downTrend, upTrend []float64
	_ = json.Unmarshal([]byte(r.PingsJSON), &pings)
	_ = json.Unmarshal([]byte(r.DownTrendJSON), &downTrend)
	_ = json.Unmarshal([]byte(r.UpTrendJSON), &upTrend)
	bbDown := 0.0
	if r.LoadedDownRTTMs > 0 && r.IdleRTTMs > 0 {
		bbDown = math.Max(0, math.Round((r.LoadedDownRTTMs-r.IdleRTTMs)*10)/10)
	}
	bbUp := 0.0
	if r.LoadedUpRTTMs > 0 && r.IdleRTTMs > 0 {
		bbUp = math.Max(0, math.Round((r.LoadedUpRTTMs-r.IdleRTTMs)*10)/10)
	}
	return SpeedtestRunDTO{
		ID:                r.ID,
		NodeID:            r.NodeID,
		NodeName:          r.NodeName,
		HostID:            r.HostID,
		SourceType:        r.SourceType,
		Protocol:          r.Protocol,
		ChainSummary:      r.ChainSummary,
		TriggerSource:     r.TriggerSource,
		Mode:              r.Mode,
		TargetGroup:       r.TargetGroup,
		UploadEnabled:     r.UploadEnabled,
		PhysicalNIC:       r.PhysicalNIC,
		PhysicalIP:        r.PhysicalIP,
		Reachable:         r.Reachable,
		SkippedQuota:      strings.Contains(r.Error, "quota circuit-breaker triggered"),
		IdleRTTMs:         r.IdleRTTMs,
		JitterMs:          r.JitterMs,
		LossPct:           r.LossPct,
		ColdTTFBMs:        r.ColdTTFBMs,
		WarmTTFBMs:        r.WarmTTFBMs,
		SustainedDownMbps: r.SustainedDownMbps,
		LoadedDownRTTMs:   r.LoadedDownRTTMs,
		BufferbloatDownMs: bbDown,
		SustainedUpMbps:   r.SustainedUpMbps,
		LoadedUpRTTMs:     r.LoadedUpRTTMs,
		BufferbloatUpMs:   bbUp,
		BytesUsed:         r.BytesUsed,
		DurationMs:        r.DurationMs,
		Pings:             nonNilFloats(pings),
		DownTrend:         nonNilFloats(downTrend),
		UpTrend:           nonNilFloats(upTrend),
		Error:             r.Error,
		CreatedAt:         r.CreatedAt,
	}
}

// ListSpeedtestRuns returns filtered historical speedtest runs sorted newest-first.
func (s *SpeedtestService) ListSpeedtestRuns(filter store.SpeedtestRunFilter) ([]SpeedtestRunDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return []SpeedtestRunDTO{}, nil
	}
	recs, err := s.deps.Store.ListSpeedtestRuns(context.Background(), filter)
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	out := make([]SpeedtestRunDTO, 0, len(recs))
	for _, r := range recs {
		out = append(out, speedtestRecordToDTO(r))
	}
	return out, nil
}

// GetSpeedtestAnalytics summarizes daytime (08:00-19:59) vs evening peak (20:00-23:59) single-stream performance.
func (s *SpeedtestService) GetSpeedtestAnalytics(nodeID, hostID string) (SpeedtestAnalyticsDTO, error) {
	runs, err := s.ListSpeedtestRuns(store.SpeedtestRunFilter{
		NodeID: strings.TrimSpace(nodeID),
		HostID: strings.TrimSpace(hostID),
		Limit:  120,
	})
	if err != nil {
		return SpeedtestAnalyticsDTO{}, err
	}
	out := SpeedtestAnalyticsDTO{
		NodeID:    strings.TrimSpace(nodeID),
		HostID:    strings.TrimSpace(hostID),
		TotalRuns: len(runs),
	}
	var daySum, eveSum, bbSum float64
	var bbCount int
	var idleSamples []float64

	for _, r := range runs {
		out.TotalBytesUsed += r.BytesUsed
		if !r.Reachable || r.SkippedQuota || r.SustainedDownMbps <= 0 {
			continue
		}
		out.ReachableRuns++
		if r.IdleRTTMs > 0 {
			idleSamples = append(idleSamples, r.IdleRTTMs)
		}
		if r.LoadedDownRTTMs > 0 && r.IdleRTTMs > 0 {
			bbSum += math.Max(0, r.LoadedDownRTTMs-r.IdleRTTMs)
			bbCount++
		}
		ts, terr := time.Parse(time.RFC3339Nano, r.CreatedAt)
		if terr != nil {
			ts, terr = time.Parse(time.RFC3339, r.CreatedAt)
		}
		if terr == nil {
			hr := ts.Local().Hour()
			if hr >= 20 && hr <= 23 {
				out.EveningPeakRuns++
				eveSum += r.SustainedDownMbps
			} else if hr >= 8 && hr < 20 {
				out.DaytimeRuns++
				daySum += r.SustainedDownMbps
			}
		}
	}
	if out.DaytimeRuns > 0 {
		out.DaytimeAvgMbps = math.Round((daySum/float64(out.DaytimeRuns))*10) / 10
	}
	if out.EveningPeakRuns > 0 {
		out.EveningPeakAvgMbps = math.Round((eveSum/float64(out.EveningPeakRuns))*10) / 10
	}
	if out.DaytimeAvgMbps > 0 && out.EveningPeakRuns > 0 {
		drop := ((out.DaytimeAvgMbps - out.EveningPeakAvgMbps) / out.DaytimeAvgMbps) * 100.0
		out.EveningDropPct = math.Round(drop*10) / 10
	}
	if len(idleSamples) > 0 {
		out.MedianIdleRTTMs = math.Round(probe.CalcMedian(idleSamples)*10) / 10
	}
	if bbCount > 0 {
		out.AvgBufferbloatMs = math.Round((bbSum/float64(bbCount))*10) / 10
	}
	return out, nil
}

// ============================================================
// Unified Flow v2 Cron Schedules for `app.speedtest`
// ============================================================

func (s *SpeedtestService) ensureBuiltinSpeedtestFlow(ctx context.Context) error {
	if s == nil || s.deps == nil || s.deps.FlowRepo == nil || s.deps.FlowRunner == nil {
		return errors.New("flow engine unavailable")
	}
	if det, err := s.deps.FlowRepo.GetFlow(BuiltinSpeedtestScheduleFlowSlug); err == nil {
		diff, _ := s.deps.FlowRunner.CheckTrust(ctx, BuiltinSpeedtestScheduleFlowSlug)
		if !diff.Trusted {
			_, _ = s.deps.FlowRunner.TrustFlowWithMeta(ctx, det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
		}
		return nil
	}
	det, err := s.deps.FlowRepo.MaterializeTemplate(flow.TemplateNodeSpeedtestScheduled, BuiltinSpeedtestScheduleFlowSlug, "", false)
	if err != nil {
		return err
	}
	_, err = s.deps.FlowRunner.TrustFlowWithMeta(ctx, det.Summary.Slug, det.Summary.CodeDigest, flow.TrustedByBuiltinTemplate, flow.TrustModeDigest, flow.AppActorTemplate)
	return err
}

func flowScheduleToSpeedtestDTO(fs flow.FlowSchedule) SpeedtestScheduleDTO {
	dto := SpeedtestScheduleDTO{
		ID:            fs.ID,
		Slug:          fs.Slug,
		Name:          fs.Name,
		CronExpr:      fs.CronExpr,
		Enabled:       fs.Enabled,
		ScopeMode:     "all_self_hosted",
		NodeIDs:       []string{},
		HostIDs:       []string{},
		Mode:          probe.SpeedtestModeSingle,
		TargetGroup:   probe.SpeedtestTargetCloudflare,
		UploadEnabled: false,
		QuotaBreakPct: DefaultQuotaCircuitBreakerPct,
		LastRunAt:     fs.LastRunAt,
		NextRunAt:     fs.NextRunAt,
		UpdatedAt:     fs.UpdatedAt,
	}
	if fs.Binding != nil {
		if len(fs.Binding.HostIDs) > 0 {
			dto.HostIDs = append([]string(nil), fs.Binding.HostIDs...)
			dto.ScopeMode = "hosts"
		}
		if p := fs.Binding.Params; p != nil {
			if sm, ok := p["scopeMode"].(string); ok && strings.TrimSpace(sm) != "" {
				dto.ScopeMode = strings.TrimSpace(sm)
			}
			if m, ok := p["mode"].(string); ok && strings.TrimSpace(m) != "" {
				dto.Mode = normalizeSpeedtestMode(m)
			}
			if tg, ok := p["targetGroup"].(string); ok && strings.TrimSpace(tg) != "" {
				dto.TargetGroup = normalizeSpeedtestTargetGroup(tg, "")
			}
			if up, ok := p["upload"].(bool); ok {
				dto.UploadEnabled = up
			}
			if qb, ok := p["quotaBreakPct"].(float64); ok && qb > 0 {
				dto.QuotaBreakPct = qb
			}
			if rawIDs, ok := p["nodeIds"].([]any); ok {
				for _, item := range rawIDs {
					if str, ok2 := item.(string); ok2 && strings.TrimSpace(str) != "" {
						dto.NodeIDs = append(dto.NodeIDs, strings.TrimSpace(str))
					}
				}
				if len(dto.NodeIDs) > 0 {
					dto.ScopeMode = "nodes"
				}
			} else if rawStrs, ok := p["nodeIds"].([]string); ok && len(rawStrs) > 0 {
				dto.NodeIDs = append([]string(nil), rawStrs...)
				dto.ScopeMode = "nodes"
			}
		}
	}
	return dto
}

func (s *SpeedtestService) ListSpeedtestSchedules() ([]SpeedtestScheduleDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return []SpeedtestScheduleDTO{}, nil
	}
	adapter := flowStoreAdapter{store: s.deps.Store, vault: s.deps.Vault}
	scheds, err := adapter.ListSchedules(context.Background(), BuiltinSpeedtestScheduleFlowSlug)
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	out := make([]SpeedtestScheduleDTO, 0, len(scheds))
	for _, sc := range scheds {
		out = append(out, flowScheduleToSpeedtestDTO(sc))
	}
	return out, nil
}

func (s *SpeedtestService) SaveSpeedtestSchedule(in SaveSpeedtestScheduleInput) (SpeedtestScheduleDTO, error) {
	if s == nil || s.deps == nil || s.deps.FlowSvc == nil {
		return SpeedtestScheduleDTO{}, errors.New("flow service unavailable")
	}
	ctx := context.Background()
	if err := s.ensureBuiltinSpeedtestFlow(ctx); err != nil {
		return SpeedtestScheduleDTO{}, s.deps.scrubErr(err)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Evening Peak Single-Stream Benchmark"
	}
	mode := normalizeSpeedtestMode(in.Mode)
	targetGroup := normalizeSpeedtestTargetGroup(in.TargetGroup, "")
	quotaPct := in.QuotaBreakPct
	if quotaPct <= 0 {
		quotaPct = DefaultQuotaCircuitBreakerPct
	}
	scopeMode := strings.TrimSpace(in.ScopeMode)
	if scopeMode == "" {
		if len(in.NodeIDs) > 0 {
			scopeMode = "nodes"
		} else if len(in.HostIDs) > 0 {
			scopeMode = "hosts"
		} else {
			scopeMode = "all_self_hosted"
		}
	}

	bindingMode := "static"
	hostIDs := []string{"local"}
	if scopeMode == "hosts" && len(in.HostIDs) > 0 {
		hostIDs = nonNilStrings(in.HostIDs)
	}

	fs := flow.FlowSchedule{
		ID:       strings.TrimSpace(in.ID),
		Slug:     BuiltinSpeedtestScheduleFlowSlug,
		Name:     name,
		CronExpr: strings.TrimSpace(in.CronExpr),
		Enabled:  in.Enabled,
		Binding: &flow.FlowBinding{
			Slug:    BuiltinSpeedtestScheduleFlowSlug,
			Mode:    bindingMode,
			HostIDs: hostIDs,
			Params: map[string]any{
				"scopeMode":     scopeMode,
				"nodeIds":       nonNilStrings(in.NodeIDs),
				"mode":          mode,
				"targetGroup":   targetGroup,
				"upload":        in.UploadEnabled,
				"quotaBreakPct": quotaPct,
			},
		},
	}
	saved, err := s.deps.FlowSvc.UpdateSchedule(fs)
	if err != nil {
		return SpeedtestScheduleDTO{}, err
	}
	return flowScheduleToSpeedtestDTO(saved), nil
}

func (s *SpeedtestService) ToggleSpeedtestSchedule(id string, enabled bool) (SpeedtestScheduleDTO, error) {
	list, err := s.ListSpeedtestSchedules()
	if err != nil {
		return SpeedtestScheduleDTO{}, err
	}
	cleanID := strings.TrimSpace(id)
	for _, item := range list {
		if item.ID == cleanID {
			return s.SaveSpeedtestSchedule(SaveSpeedtestScheduleInput{
				ID:            item.ID,
				Name:          item.Name,
				CronExpr:      item.CronExpr,
				Enabled:       enabled,
				ScopeMode:     item.ScopeMode,
				NodeIDs:       item.NodeIDs,
				HostIDs:       item.HostIDs,
				Mode:          item.Mode,
				TargetGroup:   item.TargetGroup,
				UploadEnabled: item.UploadEnabled,
				QuotaBreakPct: item.QuotaBreakPct,
			})
		}
	}
	return SpeedtestScheduleDTO{}, store.ErrFlowScheduleNotFound
}

func (s *SpeedtestService) DeleteSpeedtestSchedule(id string) error {
	if s == nil || s.deps == nil || s.deps.FlowSvc == nil {
		return errors.New("flow service unavailable")
	}
	return s.deps.FlowSvc.DeleteSchedule(id)
}

func (s *SpeedtestService) TriggerSpeedtestScheduleNow(id string) (SpeedtestQueueStateDTO, error) {
	list, err := s.ListSpeedtestSchedules()
	if err != nil {
		return SpeedtestQueueStateDTO{}, err
	}
	cleanID := strings.TrimSpace(id)
	var found *SpeedtestScheduleDTO
	for i := range list {
		if list[i].ID == cleanID {
			found = &list[i]
			break
		}
	}
	if found == nil {
		return SpeedtestQueueStateDTO{}, store.ErrFlowScheduleNotFound
	}
	nodeIDs, err := s.resolveScheduleNodeIDs(context.Background(), *found)
	if err != nil {
		return SpeedtestQueueStateDTO{}, s.deps.scrubErr(err)
	}
	if len(nodeIDs) == 0 {
		return s.GetQueueState(), fmt.Errorf("%w: no active proxy nodes matched schedule scope", ErrInvalidInput)
	}
	return s.EnqueueSpeedtests(EnqueueSpeedtestsRequest{
		NodeIDs:       nodeIDs,
		Mode:          found.Mode,
		TargetGroup:   found.TargetGroup,
		UploadEnabled: found.UploadEnabled,
		TriggerSource: "cron",
		QuotaBreakPct: found.QuotaBreakPct,
	})
}

func (s *SpeedtestService) resolveScheduleNodeIDs(ctx context.Context, sc SpeedtestScheduleDTO) ([]string, error) {
	if len(sc.NodeIDs) > 0 && sc.ScopeMode == "nodes" {
		return sc.NodeIDs, nil
	}
	nodes, err := s.deps.Store.ListProxyNodes(ctx)
	if err != nil {
		return nil, err
	}
	hostAllow := make(map[string]bool, len(sc.HostIDs))
	for _, hid := range sc.HostIDs {
		if clean := strings.TrimSpace(hid); clean != "" {
			hostAllow[clean] = true
		}
	}
	var out []string
	for _, n := range nodes {
		if n.Status == "disabled" || n.Status == "dead" || n.Tier == "disabled" {
			continue
		}
		if sc.ScopeMode == "hosts" && len(hostAllow) > 0 {
			if hostAllow[n.HostID] {
				out = append(out, n.ID)
			}
			continue
		}
		// Default "all_self_hosted": pick primary (or all active) self-hosted nodes
		if n.SourceType == "self_hosted" {
			out = append(out, n.ID)
		}
	}
	return out, nil
}

// ============================================================
// Real Route Trajectory Targets & Execution (S_ROUTE_TRACE)
// ============================================================

// ListRouteTargets lists all VPS hosts (including bare VPS hosts with 0 proxy nodes!)
// and external/manual ProxyNode entry endpoints for the dedicated Route Trajectory panel.
func (s *SpeedtestService) ListRouteTargets() ([]RouteTargetDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return []RouteTargetDTO{}, nil
	}
	ctx := context.Background()
	hosts, err := s.deps.Store.ListHosts(ctx)
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	nodes, _ := s.deps.Store.ListProxyNodes(ctx)
	recentTraces, _ := s.deps.Store.ListRouteTraceRuns(ctx, "", "", 150)

	latestTraceByTarget := make(map[string]store.RouteTraceRunRecord)
	for _, tr := range recentTraces {
		if _, exists := latestTraceByTarget[tr.TargetID]; !exists {
			latestTraceByTarget[tr.TargetID] = tr
		}
	}

	nodesByHost := make(map[string][]store.ProxyNodeRecord)
	nodeByID := make(map[string]store.ProxyNodeRecord, len(nodes))
	for _, n := range nodes {
		nodeByID[n.ID] = n
		if strings.TrimSpace(n.HostID) != "" {
			nodesByHost[n.HostID] = append(nodesByHost[n.HostID], n)
		}
	}

	out := make([]RouteTargetDTO, 0, len(hosts)+len(nodes))

	// 1. All VPS Hosts (both provisioned hosts and newly bought bare hosts with 0 proxy nodes!)
	for _, h := range hosts {
		hNodes := nodesByHost[h.ID]
		isBare := len(hNodes) == 0
		cat := "self_hosted"
		if isBare {
			cat = "bare_host"
		}
		primaryNodeID := ""
		primaryProto := ""
		if len(hNodes) > 0 {
			primaryNodeID = hNodes[0].ID
			primaryProto = hNodes[0].Protocol
		}
		dto := RouteTargetDTO{
			TargetType:      "host",
			TargetID:        h.ID,
			Name:            h.Name,
			Address:         h.Host,
			Port:            h.Port,
			Region:          h.Region,
			Provider:        h.Provider,
			SourceCategory:  cat,
			HostID:          h.ID,
			NodeID:          primaryNodeID,
			Protocol:        primaryProto,
			IsBareHost:      isBare,
			CanReturn:       strings.TrimSpace(h.CredRef) != "",
			NodeCount:       len(hNodes),
			LastDirectRTTMs: h.LastRTTMs,
		}
		if tr, ok := latestTraceByTarget[h.ID]; ok {
			dto.LastOutboundGrade = tr.OutboundGrade
			dto.LastReturnGrade = tr.ReturnGrade
			if tr.DirectRTTMs > 0 {
				dto.LastDirectRTTMs = tr.DirectRTTMs
			}
			dto.LastTestedAt = tr.CreatedAt
		}
		out = append(out, dto)
	}

	// 2. Non-self-hosted ProxyNodes (external subscription nodes & manual/chained nodes)
	for _, n := range nodes {
		if n.SourceType == "self_hosted" && strings.TrimSpace(n.HostID) != "" {
			continue
		}
		if n.Status == "disabled" || n.Tier == "disabled" {
			continue
		}
		entryAddr := n.Server
		entryPort := n.Port
		entryHostID := ""
		chainSummary := ""
		detID := subscription.NormalizeDetourNodeID(n.DetourNodeID)
		if detID != "" && detID != subscription.DetourRelayGroupSentinel {
			if parent, ok := nodeByID[detID]; ok {
				entryAddr = parent.Server
				entryPort = parent.Port
				entryHostID = parent.HostID
				chainSummary = fmt.Sprintf("Entry: %s (%s) -> Exit: %s (%s)", parent.Name, strings.ToUpper(parent.Protocol), n.Name, strings.ToUpper(n.Protocol))
			}
		} else if detID == subscription.DetourRelayGroupSentinel {
			chainSummary = fmt.Sprintf("Via Relay Group -> %s (%s)", n.Name, strings.ToUpper(n.Protocol))
		}

		canRet := false
		if entryHostID != "" {
			for _, h := range hosts {
				if h.ID == entryHostID && strings.TrimSpace(h.CredRef) != "" {
					canRet = true
					break
				}
			}
		}

		dto := RouteTargetDTO{
			TargetType:      "node",
			TargetID:        n.ID,
			Name:            n.Name,
			Address:         entryAddr,
			Port:            entryPort,
			Region:          n.Region,
			SourceCategory:  "external_node",
			HostID:          entryHostID,
			NodeID:          n.ID,
			Protocol:        n.Protocol,
			ChainSummary:    chainSummary,
			IsBareHost:      false,
			CanReturn:       canRet,
			NodeCount:       1,
			LastDirectRTTMs: n.RTTMs,
		}
		if tr, ok := latestTraceByTarget[n.ID]; ok {
			dto.LastOutboundGrade = tr.OutboundGrade
			dto.LastReturnGrade = tr.ReturnGrade
			if tr.DirectRTTMs > 0 {
				dto.LastDirectRTTMs = tr.DirectRTTMs
			}
			dto.LastTestedAt = tr.CreatedAt
		}
		out = append(out, dto)
	}

	sort.SliceStable(out, func(i, j int) bool {
		rank := func(cat string) int {
			switch cat {
			case "bare_host":
				return 0
			case "self_hosted":
				return 1
			default:
				return 2
			}
		}
		ri, rj := rank(out[i].SourceCategory), rank(out[j].SourceCategory)
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})

	return out, nil
}

// RunRouteTrace executes a real physical-NIC outbound (+ zero-install SSH return) hop trajectory.
func (s *SpeedtestService) RunRouteTrace(in RunRouteTraceInput) (RouteTraceRunDTO, error) {
	return s.RunRouteTraceContext(context.Background(), in)
}

// RunRouteTraceContext executes a real route trace with caller context and ToolCallID streaming.
func (s *SpeedtestService) RunRouteTraceContext(ctx context.Context, in RunRouteTraceInput) (RouteTraceRunDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return RouteTraceRunDTO{}, errors.New("speedtest service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	targetID := strings.TrimSpace(in.TargetID)
	if targetID == "" {
		return RouteTraceRunDTO{}, fmt.Errorf("%w: targetId is required", ErrInvalidInput)
	}

	// Wait politely if a heavy NIC speedtest is actively running so bufferbloat never distorts hop RTTs
	s.WaitForNICIdle(ctx, 25*time.Second)

	targetType := strings.ToLower(strings.TrimSpace(in.TargetType))
	var (
		targetName    string
		targetHost    string
		targetPort    int
		targetRegion  string
		sshHostID     string
		preferredNIC  string
	)

	// Resolve either HostRecord (including bare VPS hosts!) or ProxyNodeRecord (including relay entry!)
	if targetType == "host" || targetType == "" {
		if h, herr := s.deps.Store.GetHost(ctx, targetID); herr == nil {
			targetType = "host"
			targetName = h.Name
			targetHost = h.Host
			targetPort = h.Port
			targetRegion = h.Region
			preferredNIC = strings.TrimSpace(h.SSHBindNIC)
			if strings.TrimSpace(h.CredRef) != "" {
				sshHostID = h.ID
			}
		}
	}
	if targetHost == "" {
		n, nerr := s.deps.Store.GetProxyNode(ctx, targetID)
		if nerr != nil {
			if targetType == "host" {
				return RouteTraceRunDTO{}, store.ErrHostNotFound
			}
			return RouteTraceRunDTO{}, s.deps.scrubErr(nerr)
		}
		targetType = "node"
		targetID = n.ID
		targetName = n.Name
		targetHost = n.Server
		targetPort = n.Port
		targetRegion = n.Region
		sshHostID = strings.TrimSpace(n.HostID)

		// If this node dials through a concrete detour relay (or __relay_group__), trace the actual first-hop entry server!
		if s.deps.Subscription != nil {
			if comp, cerr := s.deps.Subscription.CompileIsolatedNodeTestConfig(ctx, subscription.IsolatedNodeCompileOptions{
				NodeID:    n.ID,
				SocksPort: 1080,
			}); cerr == nil {
				clear(comp.ConfigJSON)
				subscription.WipeSecrets(comp.ExtraSecrets)
				if comp.EntryServer != "" {
					targetHost = comp.EntryServer
					targetPort = comp.EntryPort
					if comp.EntryHostID != "" {
						sshHostID = comp.EntryHostID
					}
				}
			}
		}
		if sshHostID != "" {
			if h, herr := s.deps.Store.GetHost(ctx, sshHostID); herr == nil {
				preferredNIC = strings.TrimSpace(h.SSHBindNIC)
				if strings.TrimSpace(h.CredRef) == "" {
					sshHostID = ""
				}
			} else {
				sshHostID = ""
			}
		}
	}

	runID := "rtr_" + uuid.NewString()[:12]
	var remoteExec func(rctx context.Context, script string) (string, error)
	if sshHostID != "" && s.deps.SSH != nil && !in.OutboundOnly {
		hostIDForSSH := sshHostID
		remoteExec = func(rctx context.Context, script string) (string, error) {
			res, err := s.deps.SSH.ExecReadOnlyWithDirectNICFallback(rctx, hostIDForSSH, script, ssh.ExecOptions{
				Timeout:        24 * time.Second,
				MaxOutputBytes: 512 * 1024,
				Mutating:       false, // Strictly read-only: preserves zero_write=1 on bare VPS hosts!
			})
			return res.Stdout, err
		}
	}

	traceRes, traceErr := probe.RunRouteTrace(ctx, probe.RouteTraceRequest{
		RunID:        runID,
		ToolCallID:   strings.TrimSpace(in.ToolCallID),
		TargetType:   targetType,
		TargetID:     targetID,
		TargetName:   targetName,
		TargetHost:   targetHost,
		TargetPort:   targetPort,
		TargetRegion: targetRegion,
		HostID:       sshHostID,
		PreferredNIC: preferredNIC,
		ProbeSource:  strings.TrimSpace(in.ProbeSource),
		OutboundOnly: in.OutboundOnly,
		ReturnOnly:   in.ReturnOnly,
		RemoteExec:   remoteExec,
		OnProgress: func(ev probe.RouteTraceProgress) {
			s.deps.Emit("routetrace:progress", ev)
		},
	})

	outBytes, _ := json.Marshal(nonNilRouteHops(traceRes.OutboundHops))
	retBytes, _ := json.Marshal(nonNilRouteHops(traceRes.ReturnHops))

	saved, serr := s.deps.Store.InsertRouteTraceRun(context.Background(), s.deps.Vault, store.RouteTraceRunRecord{
		ID:               runID,
		TargetType:       targetType,
		TargetID:         targetID,
		TargetName:       targetName,
		TargetAddress:    traceRes.TargetAddress,
		HostID:           sshHostID,
		PhysicalNIC:      traceRes.PhysicalNIC,
		CanReturn:        traceRes.CanReturn,
		OutboundGrade:    traceRes.OutboundGrade,
		ReturnGrade:      traceRes.ReturnGrade,
		OutboundHopsJSON: string(outBytes),
		ReturnHopsJSON:   string(retBytes),
		DetourAnomaly:    traceRes.DetourAnomaly,
		Summary:          traceRes.Summary,
		DirectRTTMs:      traceRes.DirectRTTMs,
		Error:            traceRes.Error,
	})
	if serr != nil {
		return routeTraceResultToDTO(runID, traceRes), s.deps.scrubErr(traceErr)
	}
	return routeTraceRecordToDTO(saved), s.deps.scrubErr(traceErr)
}

func nonNilRouteHops(in []probe.RouteHop) []probe.RouteHop {
	if in == nil {
		return []probe.RouteHop{}
	}
	return in
}

func routeTraceResultToDTO(id string, r probe.RouteTraceResult) RouteTraceRunDTO {
	return RouteTraceRunDTO{
		ID:            id,
		TargetType:    r.TargetType,
		TargetID:      r.TargetID,
		TargetName:    r.TargetName,
		TargetAddress: r.TargetAddress,
		HostID:        r.HostID,
		PhysicalNIC:   r.PhysicalNIC,
		CanReturn:     r.CanReturn,
		OutboundGrade: r.OutboundGrade,
		ReturnGrade:   r.ReturnGrade,
		OutboundHops:  nonNilRouteHops(r.OutboundHops),
		ReturnHops:    nonNilRouteHops(r.ReturnHops),
		DetourAnomaly: r.DetourAnomaly,
		Summary:       r.Summary,
		DirectRTTMs:   r.DirectRTTMs,
		Error:         r.Error,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
}

func routeTraceRecordToDTO(r store.RouteTraceRunRecord) RouteTraceRunDTO {
	var outHops, retHops []probe.RouteHop
	_ = json.Unmarshal([]byte(r.OutboundHopsJSON), &outHops)
	_ = json.Unmarshal([]byte(r.ReturnHopsJSON), &retHops)
	return RouteTraceRunDTO{
		ID:            r.ID,
		TargetType:    r.TargetType,
		TargetID:      r.TargetID,
		TargetName:    r.TargetName,
		TargetAddress: r.TargetAddress,
		HostID:        r.HostID,
		PhysicalNIC:   r.PhysicalNIC,
		CanReturn:     r.CanReturn,
		OutboundGrade: r.OutboundGrade,
		ReturnGrade:   r.ReturnGrade,
		OutboundHops:  nonNilRouteHops(outHops),
		ReturnHops:    nonNilRouteHops(retHops),
		DetourAnomaly: r.DetourAnomaly,
		Summary:       r.Summary,
		DirectRTTMs:   r.DirectRTTMs,
		Error:         r.Error,
		CreatedAt:     r.CreatedAt,
	}
}

func (s *SpeedtestService) ListRouteTraceRuns(targetID, hostID string, limit int) ([]RouteTraceRunDTO, error) {
	if s == nil || s.deps == nil || s.deps.Store == nil {
		return []RouteTraceRunDTO{}, nil
	}
	recs, err := s.deps.Store.ListRouteTraceRuns(context.Background(), strings.TrimSpace(targetID), strings.TrimSpace(hostID), limit)
	if err != nil {
		return nil, s.deps.scrubErr(err)
	}
	out := make([]RouteTraceRunDTO, 0, len(recs))
	for _, r := range recs {
		out = append(out, routeTraceRecordToDTO(r))
	}
	return out, nil
}

// ============================================================
// Agent Port Bridge (agent.SpeedtestPort)
// ============================================================

type agentSpeedtestPortBridge struct {
	deps *Deps
}

var _ agent.SpeedtestPort = agentSpeedtestPortBridge{}

func (b agentSpeedtestPortBridge) RunSpeedtest(ctx context.Context, nodeID, mode, targetGroup string, upload bool, toolCallID string) (map[string]any, error) {
	if b.deps == nil || b.deps.SpeedtestSvc == nil {
		return nil, errors.New("speedtest service unavailable")
	}
	dto, err := b.deps.SpeedtestSvc.RunSpeedtestContext(ctx, RunSpeedtestRequest{
		NodeID:        nodeID,
		Mode:          mode,
		TargetGroup:   targetGroup,
		UploadEnabled: upload,
		TriggerSource: "agent",
		ToolCallID:    toolCallID,
	})
	if err != nil {
		return nil, err
	}
	return toJSONMap(dto)
}

func (b agentSpeedtestPortBridge) ReadSpeedtestLogs(_ context.Context, nodeID, hostID string, limit int) (map[string]any, error) {
	if b.deps == nil || b.deps.SpeedtestSvc == nil {
		return nil, errors.New("speedtest service unavailable")
	}
	runs, err := b.deps.SpeedtestSvc.ListSpeedtestRuns(store.SpeedtestRunFilter{
		NodeID: nodeID,
		HostID: hostID,
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	analytics, _ := b.deps.SpeedtestSvc.GetSpeedtestAnalytics(nodeID, hostID)
	return toJSONMap(map[string]any{
		"analytics": analytics,
		"runs":      runs,
	})
}

func (b agentSpeedtestPortBridge) RunRouteTrace(ctx context.Context, targetType, targetID string, outboundOnly bool, toolCallID string) (map[string]any, error) {
	if b.deps == nil || b.deps.SpeedtestSvc == nil {
		return nil, errors.New("route trace service unavailable")
	}
	dto, err := b.deps.SpeedtestSvc.RunRouteTraceContext(ctx, RunRouteTraceInput{
		TargetType:   targetType,
		TargetID:     targetID,
		OutboundOnly: outboundOnly,
		ToolCallID:   toolCallID,
	})
	if err != nil {
		return nil, err
	}
	// Privacy guard: mask subscriber LAN & home broadband octets before returning hop evidence to LLM!
	masked := probe.MaskRouteTraceForAI(probe.RouteTraceResult{
		TargetType:    dto.TargetType,
		TargetID:      dto.TargetID,
		TargetName:    dto.TargetName,
		TargetAddress: dto.TargetAddress,
		HostID:        dto.HostID,
		PhysicalNIC:   dto.PhysicalNIC,
		CanReturn:     dto.CanReturn,
		OutboundGrade: dto.OutboundGrade,
		ReturnGrade:   dto.ReturnGrade,
		OutboundHops:  dto.OutboundHops,
		ReturnHops:    dto.ReturnHops,
		DetourAnomaly: dto.DetourAnomaly,
		Summary:       dto.Summary,
		DirectRTTMs:   dto.DirectRTTMs,
		Error:         dto.Error,
	})
	return toJSONMap(map[string]any{
		"runId":         dto.ID,
		"trace":         masked,
		"verdictRubric": []string{
			"1. Outbound & Return Backbone Grade: identify actual carrier ASNs (CN2 GIA AS4809 / CUII AS9929 / CMIN2 AS58807 vs standard 163 AS4134 / 4837 / CMI vs congested NTT / Cogent / HE or asymmetric outbound/return).",
			"2. Bottleneck & CoPP De-noising: explicitly dismiss intermediate hops with icmpRateLimited=true (router CoPP fake loss when final hop has 0% loss), and pinpoint realBottleneck=true hops or trans-oceanic RTT spikes.",
			"3. Practical Deployment Verdict: recommend concrete usage (primary direct proxy, needs domestic relay/CDN, exit-only landing node, or refund/replace if newly bought bare VPS).",
		},
	})
}

