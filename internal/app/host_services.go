package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"routehelm/internal/lazyre"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

var (
	ErrDuplicateHost = errors.New("duplicate host alias or target")
	ErrInvalidHost   = errors.New("invalid host parameters")
)

type scrubbedError struct {
	msg string
	err error
}

func (e *scrubbedError) Error() string { return e.msg }
func (e *scrubbedError) Unwrap() error { return e.err }

func (d *Deps) scrubErr(err error) error {
	if err == nil {
		return nil
	}
	if d != nil && d.Vault != nil {
		return &scrubbedError{
			msg: d.Vault.ScrubText(err.Error()),
			err: err,
		}
	}
	return err
}

// --- HostService ---

const maxConcurrentAsyncProbes = 4

type probeCancelEntry struct {
	seq    uint64
	cancel context.CancelFunc
}

type probeStageEvent struct {
	probe.ProbeSnapshot
	ProbeStage string `json:"probeStage,omitempty"`
	Probing    bool   `json:"probing"`
	ProbeSeq   uint64 `json:"probeSeq,omitempty"`
}

type HostService struct {
	deps           *Deps
	probeSem       chan struct{}
	probeMu        sync.Mutex
	probeSeq       uint64
	activeProbeSeq map[string]uint64
	probeCancels   map[string]probeCancelEntry
}

func NewHostService(deps *Deps) *HostService {
	return &HostService{
		deps:           deps,
		probeSem:       make(chan struct{}, maxConcurrentAsyncProbes),
		activeProbeSeq: make(map[string]uint64),
		probeCancels:   make(map[string]probeCancelEntry),
	}
}

type AddHostInput struct {
	ID            string   `json:"id,omitempty"`
	Name          string   `json:"name"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	AuthKind      string   `json:"authKind,omitempty"` // ssh_password | ssh_private_key
	Secret        string   `json:"secret,omitempty"`
	Passphrase    string   `json:"passphrase,omitempty"`
	CredRef       string   `json:"credRef,omitempty"`
	Role          string   `json:"role,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Region        string   `json:"region,omitempty"`
	ExpireDate    string   `json:"expireDate,omitempty"`
	MonthlyBwGB   float64  `json:"monthlyBwGb,omitempty"`
	NetworkMode   string   `json:"networkMode,omitempty"`
	PortRange     string   `json:"portRange,omitempty"`
	InternalIP    string   `json:"internalIp,omitempty"`
	SSHRouteMode  string   `json:"sshRouteMode,omitempty"` // system | proxy | jump | direct_nic
	SSHProxyURL   string   `json:"sshProxyUrl,omitempty"`
	SSHJumpHostID string   `json:"sshJumpHostId,omitempty"`
	SSHBindNIC    string   `json:"sshBindNic,omitempty"`
	ConsoleURL    string   `json:"consoleUrl,omitempty"`
	ConsoleNote   string   `json:"consoleNote,omitempty"`
	Notes         string   `json:"notes,omitempty"`
	SkipProbe     bool     `json:"skipProbe,omitempty"`
}

type AddHostResult struct {
	Host       store.HostRecord     `json:"host"`
	Probe      *probe.ProbeSnapshot `json:"probe,omitempty"`
	ProbeError string               `json:"probeError,omitempty"`
}

type UpdateHostInput struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Host            string   `json:"host"`
	Port            int      `json:"port"`
	Username        string   `json:"username"`
	CredMode        string   `json:"credMode,omitempty"` // keep | ssh_password | ssh_private_key | existing
	Secret          string   `json:"secret,omitempty"`
	Passphrase      string   `json:"passphrase,omitempty"`
	CredRef         string   `json:"credRef,omitempty"`
	Role            string   `json:"role,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Provider        string   `json:"provider,omitempty"`
	Region          string   `json:"region,omitempty"`
	ExpireDate      string   `json:"expireDate,omitempty"`
	MonthlyBwGB     float64  `json:"monthlyBwGb,omitempty"`
	NetworkMode     string   `json:"networkMode,omitempty"`
	PortRange       string   `json:"portRange,omitempty"`
	InternalIP      string   `json:"internalIp,omitempty"`
	SSHRouteMode    string   `json:"sshRouteMode,omitempty"`
	SSHProxyURL     string   `json:"sshProxyUrl,omitempty"`
	SSHJumpHostID   string   `json:"sshJumpHostId,omitempty"`
	SSHBindNIC      string   `json:"sshBindNic,omitempty"`
	ConsoleURL      string   `json:"consoleUrl,omitempty"`
	ConsoleNote     string   `json:"consoleNote,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	ReplaceOptional bool     `json:"replaceOptional,omitempty"`
	ResetHostKey    bool     `json:"resetHostKey,omitempty"`
	replaceSSHRoute bool
}

func (h *HostService) ListHosts() ([]store.HostRecord, error) {
	res, err := h.deps.Store.ListHosts(context.Background())
	return res, h.deps.scrubErr(err)
}

func (h *HostService) GetHost(id string) (store.HostRecord, error) {
	res, err := h.deps.Store.GetHost(context.Background(), id)
	return res, h.deps.scrubErr(err)
}

func (h *HostService) ParseMerchantEmail(raw string) probe.ParsedHostEmail {
	return probe.ParseMerchantEmail(raw)
}

func (h *HostService) AddHost(input AddHostInput) (AddHostResult, error) {
	defer func() {
		input.Secret = ""
		input.Passphrase = ""
	}()
	ctx := context.Background()
	if input.Port == 0 {
		input.Port = 22
	}
	if err := probe.ValidateHostTarget(input.Host, input.Port); err != nil {
		return AddHostResult{}, fmt.Errorf("%w: %s", ErrInvalidHost, err.Error())
	}
	if err := probe.ValidateHostOptionalFields(input.ExpireDate, input.MonthlyBwGB); err != nil {
		return AddHostResult{}, fmt.Errorf("%w: %s", ErrInvalidHost, err.Error())
	}
	sshRouteMode, routeErr := ssh.ValidateSSHRoute(input.ID, input.SSHRouteMode, input.SSHProxyURL, input.SSHJumpHostID, input.SSHBindNIC, input.ConsoleURL)
	if routeErr != nil {
		return AddHostResult{}, fmt.Errorf("%w: %s", ErrInvalidHost, routeErr.Error())
	}
	canonicalHost := probe.CanonicalizeHost(input.Host)
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = canonicalHost
	}
	username := strings.TrimSpace(input.Username)
	if username == "" {
		username = "root"
	}

	existing, err := h.deps.Store.ListHosts(ctx)
	if err != nil {
		return AddHostResult{}, err
	}
	for _, ex := range existing {
		if strings.EqualFold(ex.Name, name) {
			return AddHostResult{}, fmt.Errorf("%w: alias %q already exists", ErrDuplicateHost, name)
		}
		if strings.EqualFold(probe.CanonicalizeHost(ex.Host), canonicalHost) && ex.Port == input.Port {
			return AddHostResult{}, fmt.Errorf("%w: target %s:%d already exists", ErrDuplicateHost, canonicalHost, input.Port)
		}
	}

	hostID := strings.TrimSpace(input.ID)
	if hostID != "" {
		for _, ex := range existing {
			if ex.ID == hostID {
				return AddHostResult{}, fmt.Errorf("%w: host id %q already exists", ErrDuplicateHost, hostID)
			}
		}
	} else {
		hostID = makeHostSlug(name)
		for _, ex := range existing {
			if ex.ID == hostID {
				hostID = hostID + "-" + uuid.NewString()[:6]
				break
			}
		}
	}

	if sshRouteMode == "jump" {
		jumpExists := false
		for _, ex := range existing {
			if ex.ID == strings.TrimSpace(input.SSHJumpHostID) {
				jumpExists = true
				break
			}
		}
		if !jumpExists {
			return AddHostResult{}, fmt.Errorf("%w: jump host %q not found", ErrInvalidHost, input.SSHJumpHostID)
		}
	}

	credRef := strings.TrimSpace(input.CredRef)
	createdNewVaultEntry := false
	if credRef == "" {
		if strings.TrimSpace(input.Secret) == "" {
			return AddHostResult{}, fmt.Errorf("%w: ssh secret or vault credRef is required", ErrInvalidHost)
		}
		kind := strings.TrimSpace(input.AuthKind)
		if kind == "" {
			if strings.Contains(input.Secret, "-----BEGIN ") {
				kind = vault.KindSSHPrivateKey
			} else {
				kind = vault.KindSSHPassword
			}
		}
		meta, verr := h.deps.Vault.Store(ctx, vault.ScopeSSH, name+" SSH", kind, vault.SecretPayload{
			Secret:     input.Secret,
			Passphrase: input.Passphrase,
			Username:   username,
		})
		// Wipe plaintext from input copy immediately
		input.Secret = ""
		input.Passphrase = ""
		if verr != nil {
			return AddHostResult{}, h.deps.scrubErr(verr)
		}
		credRef = meta.Ref
		createdNewVaultEntry = true
	} else {
		if !vault.HasScopePrefix(credRef, vault.ScopeSSH) {
			return AddHostResult{}, fmt.Errorf("%w: credRef %q must be under vault://ssh/", ErrInvalidHost, credRef)
		}
		if _, _, rerr := h.deps.Vault.Resolve(ctx, credRef); rerr != nil {
			return AddHostResult{}, h.deps.scrubErr(fmt.Errorf("invalid vault credRef %s: %w", credRef, rerr))
		}
	}

	tags := input.Tags
	if len(tags) == 0 {
		tags = []string{}
	}
	tagsBytes, _ := json.Marshal(tags)
	role := strings.TrimSpace(input.Role)
	if role == "" {
		role = "direct"
	}
	netMode := strings.TrimSpace(input.NetworkMode)
	if netMode == "" {
		if strings.TrimSpace(input.PortRange) != "" {
			netMode = "nat"
		} else {
			netMode = "public_ip"
		}
	}

	rec := store.HostRecord{
		ID:            hostID,
		Name:          name,
		Host:          canonicalHost,
		Port:          input.Port,
		Username:      username,
		CredRef:       credRef,
		TagsJSON:      string(tagsBytes),
		Role:          role,
		Provider:      strings.TrimSpace(input.Provider),
		Region:        strings.TrimSpace(input.Region),
		ExpireDate:    strings.TrimSpace(input.ExpireDate),
		MonthlyBwGB:   input.MonthlyBwGB,
		Status:        "unknown",
		LastRTTMs:     -1,
		FactsJSON:     "{}",
		ProbeJSON:     "{}",
		ZeroWrite:     true,
		NetworkMode:   netMode,
		PortRange:     strings.TrimSpace(input.PortRange),
		InternalIP:    strings.TrimSpace(input.InternalIP),
		SSHRouteMode:  sshRouteMode,
		SSHProxyURL:   strings.TrimSpace(input.SSHProxyURL),
		SSHJumpHostID: strings.TrimSpace(input.SSHJumpHostID),
		SSHBindNIC:    strings.TrimSpace(input.SSHBindNIC),
		ConsoleURL:    strings.TrimSpace(input.ConsoleURL),
		ConsoleNote:   strings.TrimSpace(input.ConsoleNote),
		Notes:         strings.TrimSpace(input.Notes),
	}

	if err := h.deps.Store.UpsertHost(ctx, rec); err != nil {
		if createdNewVaultEntry {
			_ = h.deps.Vault.Delete(ctx, credRef)
		}
		return AddHostResult{}, h.deps.scrubErr(err)
	}
	if err := h.deps.Vault.BindReference(ctx, credRef, "host", rec.ID, "credRef"); err != nil {
		_ = h.deps.Store.DeleteHost(ctx, rec.ID)
		if createdNewVaultEntry {
			_ = h.deps.Vault.Delete(ctx, credRef)
		}
		return AddHostResult{}, h.deps.scrubErr(err)
	}

	latest, _ := h.deps.Store.GetHost(ctx, rec.ID)
	if latest.ID != "" {
		rec = latest
	}
	_, _ = h.deps.Store.AppendHostLog(ctx, h.deps.Vault, store.HostLogRecord{
		HostID:   rec.ID,
		Category: "system",
		Level:    "info",
		Source:   "host.add",
		Message:  fmt.Sprintf("Added host %s (%s:%d) bound to %s", rec.Name, rec.Host, rec.Port, rec.CredRef),
	})
	h.deps.Logs.Publish(CategorySystem, "info", "host.add", fmt.Sprintf("Added host %s bound to %s", rec.Name, rec.CredRef), map[string]any{
		"hostId":  rec.ID,
		"credRef": rec.CredRef,
	})
	h.deps.Emit("vault:updated", map[string]string{"hostId": rec.ID, "credRef": rec.CredRef})
	h.deps.Emit("vps:updated", rec)

	if !input.SkipProbe {
		h.startAsyncProbe(rec.ID)
	}

	return AddHostResult{
		Host: rec,
	}, nil
}

// CancelAsyncProbe cancels any in-flight background host probe for hostID.
func (h *HostService) CancelAsyncProbe(hostID string) {
	h.cancelAsyncProbe(hostID)
}

func (h *HostService) cancelAsyncProbe(hostID string) {
	if h == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	h.probeMu.Lock()
	ent, ok := h.probeCancels[hostID]
	delete(h.probeCancels, hostID)
	delete(h.activeProbeSeq, hostID)
	h.probeMu.Unlock()
	if ok && ent.cancel != nil {
		ent.cancel()
	}
}

// beginProbeSeq cancels any prior async probe for hostID and allocates a strictly monotonic
// per-host probe sequence so aborted or older goroutines can never emit stale stage transitions.
func (h *HostService) beginProbeSeq(hostID string, cancel context.CancelFunc) uint64 {
	h.probeMu.Lock()
	prev, ok := h.probeCancels[hostID]
	if ok {
		delete(h.probeCancels, hostID)
	}
	h.probeSeq++
	mySeq := h.probeSeq
	if h.activeProbeSeq == nil {
		h.activeProbeSeq = make(map[string]uint64)
	}
	h.activeProbeSeq[hostID] = mySeq
	if cancel != nil {
		h.probeCancels[hostID] = probeCancelEntry{seq: mySeq, cancel: cancel}
	}
	h.probeMu.Unlock()
	if ok && prev.cancel != nil {
		prev.cancel()
	}
	return mySeq
}

func (h *HostService) isCurrentProbeSeq(hostID string, seq uint64) bool {
	if h == nil || strings.TrimSpace(hostID) == "" || seq == 0 {
		return false
	}
	h.probeMu.Lock()
	cur := h.activeProbeSeq[hostID]
	h.probeMu.Unlock()
	return cur == seq
}

func (h *HostService) emitProbeStageStart(hostID string, seq uint64) {
	if !h.isCurrentProbeSeq(hostID, seq) {
		return
	}
	h.deps.Emit("probe:updated", map[string]any{
		"hostId":     hostID,
		"probeStage": "started",
		"probing":    true,
		"probeSeq":   seq,
	})
}

func (h *HostService) emitProbeStageProgress(hostID string, seq uint64, stage string, source string, partial probe.ProbeSnapshot) {
	if !h.isCurrentProbeSeq(hostID, seq) {
		return
	}
	if stage == "direct_and_facts" {
		if patch, rem := probe.ExtractHostFactsAutoTags(partial.Facts, source); len(patch) > 0 || len(rem) > 0 {
			_, _ = h.deps.Store.UpsertHostAutoTags(context.Background(), hostID, patch, rem)
		}
		if latest, gerr := h.deps.Store.GetHost(context.Background(), hostID); gerr == nil && latest.ID != "" {
			h.deps.Emit("vps:updated", latest)
		}
	}
	h.deps.Emit("probe:updated", probeStageEvent{
		ProbeSnapshot: partial,
		ProbeStage:    stage,
		Probing:       true,
		ProbeSeq:      seq,
	})
}

func (h *HostService) emitProbeStageDone(hostID string, seq uint64, snap probe.ProbeSnapshot) {
	if !h.isCurrentProbeSeq(hostID, seq) {
		return
	}
	if snap.HostID == "" {
		snap.HostID = hostID
	}
	h.deps.Emit("probe:updated", probeStageEvent{
		ProbeSnapshot: snap,
		ProbeStage:    "done",
		Probing:       false,
		ProbeSeq:      seq,
	})
}

func (h *HostService) startAsyncProbe(hostID string) {
	if h == nil || h.deps == nil || strings.TrimSpace(hostID) == "" {
		return
	}
	// Allocate sequence and register cancellation synchronously before spawning the
	// background goroutine so a subsequent manual ProbeHost/RunReadOnlyAudit/DeleteHost
	// call always cancels this async probe instead of racing and being cancelled by it.
	pctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	mySeq := h.beginProbeSeq(hostID, cancel)
	started := h.deps.goBackground(func(parentCtx context.Context) {
		stopParentWatch := context.AfterFunc(parentCtx, cancel)
		defer stopParentWatch()
		emittedDone := false
		defer func() {
			cancel()
			if !emittedDone {
				h.emitProbeStageDone(hostID, mySeq, probe.ProbeSnapshot{HostID: hostID})
			}
			h.probeMu.Lock()
			if cur, ok := h.probeCancels[hostID]; ok && cur.seq == mySeq {
				delete(h.probeCancels, hostID)
			}
			h.probeMu.Unlock()
		}()

		if pctx.Err() != nil || parentCtx.Err() != nil || !h.isCurrentProbeSeq(hostID, mySeq) {
			return
		}
		h.emitProbeStageStart(hostID, mySeq)

		// Bound concurrent background probes with semaphore while respecting cancellation.
		select {
		case h.probeSem <- struct{}{}:
			defer func() { <-h.probeSem }()
		case <-pctx.Done():
			return
		}

		snap, perr := probe.RunHostProbeWithProgress(pctx, h.deps.SSH, h.deps.Store, hostID, func(stage string, partial probe.ProbeSnapshot) {
			if pctx.Err() != nil || parentCtx.Err() != nil {
				return
			}
			h.emitProbeStageProgress(hostID, mySeq, stage, "host.probe", partial)
		})
		if pctx.Err() != nil || parentCtx.Err() != nil || !h.isCurrentProbeSeq(hostID, mySeq) {
			return
		}
		if patch, rem := probe.ExtractProbeSnapshotAutoTags(snap, "host.probe"); len(patch) > 0 || len(rem) > 0 {
			_, _ = h.deps.Store.UpsertHostAutoTags(parentCtx, hostID, patch, rem)
		}
		latest, gerr := h.deps.Store.GetHost(parentCtx, hostID)
		if errors.Is(gerr, store.ErrHostNotFound) {
			return
		}
		level := "info"
		msg := fmt.Sprintf("Zero-write background probe completed for %s (rtt=%dms)", hostID, snap.Network.AvgRTTMs)
		if perr != nil {
			level = "warn"
			msg = h.deps.Vault.ScrubText(fmt.Sprintf("Background probe failed for %s: %v", hostID, perr))
		}
		_, _ = h.deps.Store.AppendHostLog(parentCtx, h.deps.Vault, store.HostLogRecord{
			HostID:   hostID,
			Category: "probe",
			Level:    level,
			Source:   "probe.network",
			Message:  msg,
		})
		h.deps.Logs.Publish(CategorySystem, level, "probe.network", msg, map[string]any{"hostId": hostID})
		emittedDone = true
		h.emitProbeStageDone(hostID, mySeq, snap)
		if gerr == nil && latest.ID != "" {
			h.deps.Emit("vps:updated", latest)
		} else {
			h.deps.Emit("vps:updated", map[string]string{"hostId": hostID})
		}
	})
	if !started {
		cancel()
		h.probeMu.Lock()
		if cur, ok := h.probeCancels[hostID]; ok && cur.seq == mySeq {
			delete(h.probeCancels, hostID)
		}
		h.probeMu.Unlock()
	}
}

func (h *HostService) UpdateHost(input UpdateHostInput) (store.HostRecord, error) {
	defer func() {
		input.Secret = ""
		input.Passphrase = ""
	}()
	ctx := context.Background()
	cur, err := h.deps.Store.GetHost(ctx, input.ID)
	if err != nil {
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	if input.Port <= 0 {
		input.Port = cur.Port
	}
	if strings.TrimSpace(input.Host) == "" {
		input.Host = cur.Host
	}
	if err := probe.ValidateHostTarget(input.Host, input.Port); err != nil {
		return store.HostRecord{}, fmt.Errorf("%w: %s", ErrInvalidHost, err.Error())
	}
	if err := probe.ValidateHostOptionalFields(input.ExpireDate, input.MonthlyBwGB); err != nil {
		return store.HostRecord{}, fmt.Errorf("%w: %s", ErrInvalidHost, err.Error())
	}

	targetName := strings.TrimSpace(input.Name)
	if targetName == "" {
		targetName = cur.Name
	}
	targetHost := probe.CanonicalizeHost(input.Host)
	targetUser := strings.TrimSpace(input.Username)
	if targetUser == "" {
		targetUser = cur.Username
	}

	existing, err := h.deps.Store.ListHosts(ctx)
	if err != nil {
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	for _, ex := range existing {
		if ex.ID == cur.ID {
			continue
		}
		if strings.EqualFold(ex.Name, targetName) {
			return store.HostRecord{}, fmt.Errorf("%w: alias %q already exists", ErrDuplicateHost, targetName)
		}
		if strings.EqualFold(probe.CanonicalizeHost(ex.Host), targetHost) && ex.Port == input.Port {
			return store.HostRecord{}, fmt.Errorf("%w: target %s:%d already exists", ErrDuplicateHost, targetHost, input.Port)
		}
	}

	nextRouteMode := cur.SSHRouteMode
	nextProxyURL := cur.SSHProxyURL
	nextJumpHostID := cur.SSHJumpHostID
	nextBindNIC := cur.SSHBindNIC
	nextConsoleURL := cur.ConsoleURL
	nextConsoleNote := cur.ConsoleNote
	if input.ReplaceOptional || input.replaceSSHRoute {
		nextRouteMode = strings.TrimSpace(input.SSHRouteMode)
		nextProxyURL = strings.TrimSpace(input.SSHProxyURL)
		nextJumpHostID = strings.TrimSpace(input.SSHJumpHostID)
		nextBindNIC = strings.TrimSpace(input.SSHBindNIC)
		nextConsoleURL = strings.TrimSpace(input.ConsoleURL)
		nextConsoleNote = strings.TrimSpace(input.ConsoleNote)
	} else {
		if strings.TrimSpace(input.SSHRouteMode) != "" {
			nextRouteMode = strings.TrimSpace(input.SSHRouteMode)
		}
		if input.SSHProxyURL != "" {
			nextProxyURL = strings.TrimSpace(input.SSHProxyURL)
		}
		if input.SSHJumpHostID != "" {
			nextJumpHostID = strings.TrimSpace(input.SSHJumpHostID)
		}
		if input.SSHBindNIC != "" {
			nextBindNIC = strings.TrimSpace(input.SSHBindNIC)
		}
		if input.ConsoleURL != "" {
			nextConsoleURL = strings.TrimSpace(input.ConsoleURL)
		}
		if input.ConsoleNote != "" {
			nextConsoleNote = strings.TrimSpace(input.ConsoleNote)
		}
	}
	validatedRouteMode, rerr := ssh.ValidateSSHRoute(cur.ID, nextRouteMode, nextProxyURL, nextJumpHostID, nextBindNIC, nextConsoleURL)
	if rerr != nil {
		return store.HostRecord{}, fmt.Errorf("%w: %s", ErrInvalidHost, rerr.Error())
	}
	if validatedRouteMode == "jump" {
		byID := make(map[string]store.HostRecord, len(existing))
		for _, ex := range existing {
			byID[ex.ID] = ex
		}
		if _, ok := byID[nextJumpHostID]; !ok {
			return store.HostRecord{}, fmt.Errorf("%w: jump host %q not found", ErrInvalidHost, nextJumpHostID)
		}
		// Reject multi-hop jump cycles (e.g. A -> B -> A) and chains deeper than 3 at save time.
		visited := map[string]bool{cur.ID: true}
		walkID := nextJumpHostID
		for hops := 1; walkID != ""; hops++ {
			if visited[walkID] {
				return store.HostRecord{}, fmt.Errorf("%w: %v", ErrInvalidHost, ssh.ErrJumpCycle)
			}
			if hops > 3 {
				return store.HostRecord{}, fmt.Errorf("%w: %v", ErrInvalidHost, ssh.ErrJumpCycle)
			}
			visited[walkID] = true
			hopHost, exists := byID[walkID]
			if !exists || strings.ToLower(strings.TrimSpace(hopHost.SSHRouteMode)) != "jump" {
				break
			}
			walkID = strings.TrimSpace(hopHost.SSHJumpHostID)
		}
	}

	origCur := cur
	oldCredRef := cur.CredRef
	newCredRef := oldCredRef
	createdCredRef := ""

	credMode := strings.ToLower(strings.TrimSpace(input.CredMode))
	if credMode == "" {
		if strings.TrimSpace(input.Secret) != "" {
			if strings.Contains(input.Secret, "-----BEGIN ") {
				credMode = vault.KindSSHPrivateKey
			} else {
				credMode = vault.KindSSHPassword
			}
		} else if trimmedRef := strings.TrimSpace(input.CredRef); trimmedRef != "" && trimmedRef != oldCredRef {
			credMode = "existing"
		} else {
			credMode = "keep"
		}
	}

	switch credMode {
	case "keep":
		newCredRef = oldCredRef
	case "existing":
		newCredRef = strings.TrimSpace(input.CredRef)
		if newCredRef == "" {
			return store.HostRecord{}, fmt.Errorf("%w: existing vault credRef is required", ErrInvalidHost)
		}
		if !vault.HasScopePrefix(newCredRef, vault.ScopeSSH) {
			return store.HostRecord{}, fmt.Errorf("%w: credRef %q must be under vault://ssh/", ErrInvalidHost, newCredRef)
		}
		if _, _, rerr := h.deps.Vault.Resolve(ctx, newCredRef); rerr != nil {
			return store.HostRecord{}, h.deps.scrubErr(fmt.Errorf("invalid vault credRef %s: %w", newCredRef, rerr))
		}
	case vault.KindSSHPassword, vault.KindSSHPrivateKey:
		if strings.TrimSpace(input.Secret) == "" {
			return store.HostRecord{}, fmt.Errorf("%w: ssh secret is required for credential rotation", ErrInvalidHost)
		}
		meta, verr := h.deps.Vault.Store(ctx, vault.ScopeSSH, targetName+" SSH", credMode, vault.SecretPayload{
			Secret:     input.Secret,
			Passphrase: input.Passphrase,
			Username:   targetUser,
		})
		input.Secret = ""
		input.Passphrase = ""
		if verr != nil {
			return store.HostRecord{}, h.deps.scrubErr(verr)
		}
		newCredRef = meta.Ref
		createdCredRef = meta.Ref
	default:
		return store.HostRecord{}, fmt.Errorf("%w: unsupported credMode %q", ErrInvalidHost, input.CredMode)
	}

	targetChanged := !strings.EqualFold(probe.CanonicalizeHost(origCur.Host), targetHost) || origCur.Port != input.Port
	authChanged := origCur.Username != targetUser || newCredRef != oldCredRef
	routeChanged := strings.ToLower(strings.TrimSpace(origCur.SSHRouteMode)) != validatedRouteMode ||
		strings.TrimSpace(origCur.SSHProxyURL) != nextProxyURL ||
		strings.TrimSpace(origCur.SSHJumpHostID) != nextJumpHostID ||
		strings.TrimSpace(origCur.SSHBindNIC) != nextBindNIC
	if targetChanged || authChanged || routeChanged || input.ResetHostKey {
		// Cancel any in-flight async probe before mutating target/auth/route so it cannot overwrite the reset state.
		h.cancelAsyncProbe(cur.ID)
	}

	cur.Name = targetName
	cur.Host = targetHost
	cur.Port = input.Port
	cur.Username = targetUser
	cur.CredRef = newCredRef
	if input.Tags != nil {
		tb, _ := json.Marshal(input.Tags)
		cur.TagsJSON = string(tb)
	} else if input.ReplaceOptional {
		cur.TagsJSON = "[]"
	}
	if strings.TrimSpace(input.Role) != "" {
		cur.Role = strings.TrimSpace(input.Role)
	}
	if input.ReplaceOptional {
		cur.Provider = strings.TrimSpace(input.Provider)
		cur.Region = strings.TrimSpace(input.Region)
		cur.ExpireDate = strings.TrimSpace(input.ExpireDate)
		cur.MonthlyBwGB = input.MonthlyBwGB
		cur.PortRange = strings.TrimSpace(input.PortRange)
		cur.InternalIP = strings.TrimSpace(input.InternalIP)
		cur.Notes = strings.TrimSpace(input.Notes)
		if strings.TrimSpace(input.NetworkMode) != "" {
			cur.NetworkMode = strings.TrimSpace(input.NetworkMode)
		} else if cur.PortRange != "" {
			cur.NetworkMode = "nat"
		} else {
			cur.NetworkMode = "public_ip"
		}
	} else {
		if input.Provider != "" {
			cur.Provider = strings.TrimSpace(input.Provider)
		}
		if input.Region != "" {
			cur.Region = strings.TrimSpace(input.Region)
		}
		if input.ExpireDate != "" {
			cur.ExpireDate = strings.TrimSpace(input.ExpireDate)
		}
		if input.MonthlyBwGB > 0 {
			cur.MonthlyBwGB = input.MonthlyBwGB
		}
		if input.NetworkMode != "" {
			cur.NetworkMode = strings.TrimSpace(input.NetworkMode)
		}
		if input.PortRange != "" {
			cur.PortRange = strings.TrimSpace(input.PortRange)
		}
		if input.InternalIP != "" {
			cur.InternalIP = strings.TrimSpace(input.InternalIP)
		}
		if input.Notes != "" {
			cur.Notes = strings.TrimSpace(input.Notes)
		}
	}
	cur.SSHRouteMode = validatedRouteMode
	cur.SSHProxyURL = nextProxyURL
	cur.SSHJumpHostID = nextJumpHostID
	cur.SSHBindNIC = nextBindNIC
	cur.ConsoleURL = nextConsoleURL
	cur.ConsoleNote = nextConsoleNote

	// Preserve live SQLite hosts.auto_tags_json on metadata/manual-tag updates so concurrent
	// probe/heartbeat/workflow auto-tag writes are never clobbered by a stale snapshot.
	cur.AutoTagsJSON = ""
	origCur.AutoTagsJSON = ""
	if err := h.deps.Store.UpsertHost(ctx, cur); err != nil {
		if createdCredRef != "" {
			_ = h.deps.Vault.Delete(ctx, createdCredRef)
		}
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	credChanged := newCredRef != oldCredRef
	if credChanged {
		if berr := h.deps.Vault.BindReference(ctx, newCredRef, "host", cur.ID, "credRef"); berr != nil {
			_ = h.deps.Store.UpsertHost(ctx, origCur)
			if createdCredRef != "" {
				_ = h.deps.Vault.Delete(ctx, createdCredRef)
			}
			return store.HostRecord{}, h.deps.scrubErr(berr)
		}
		if oldCredRef != "" {
			_ = h.deps.Vault.UnbindReference(ctx, oldCredRef, "host", cur.ID, "credRef")
		}
		_, _ = h.deps.Store.AppendHostLog(ctx, h.deps.Vault, store.HostLogRecord{
			HostID:   cur.ID,
			Category: "system",
			Level:    "info",
			Source:   "host.update",
			Message:  fmt.Sprintf("Rotated SSH credential for %s to %s", cur.Name, newCredRef),
		})
	}
	if targetChanged || authChanged {
		// Explicitly reset stale TOFU fingerprint (when host/port changed) and cached probe/facts/bandwidth.
		_ = h.deps.Store.ResetHostProbeState(ctx, cur.ID, targetChanged || input.ResetHostKey)
	} else if input.ResetHostKey {
		if kerr := h.deps.Store.UpdateHostKeyFP(ctx, cur.ID, ""); kerr != nil {
			return store.HostRecord{}, h.deps.scrubErr(kerr)
		}
	}
	if input.ResetHostKey {
		_, _ = h.deps.Store.AppendHostLog(ctx, h.deps.Vault, store.HostLogRecord{
			HostID:   cur.ID,
			Category: "system",
			Level:    "info",
			Source:   "host.reset_key",
			Message:  fmt.Sprintf("Reset SSH host key fingerprint for %s", cur.Name),
		})
	}
	h.deps.SSH.CloseHostClient(cur.ID)
	updated, _ := h.deps.Store.GetHost(ctx, cur.ID)
	if credChanged {
		h.deps.Emit("vault:updated", map[string]string{"hostId": cur.ID, "credRef": newCredRef})
	}
	h.deps.Emit("vps:updated", updated)
	if targetChanged || authChanged || routeChanged {
		h.startAsyncProbe(cur.ID)
	}
	return updated, nil
}

func (h *HostService) ResetHostKey(id string) (store.HostRecord, error) {
	ctx := context.Background()
	hostID := strings.TrimSpace(id)
	if hostID == "" {
		return store.HostRecord{}, fmt.Errorf("%w: host id is required", ErrInvalidHost)
	}
	cur, err := h.deps.Store.GetHost(ctx, hostID)
	if err != nil {
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	h.cancelAsyncProbe(cur.ID)
	if err := h.deps.Store.UpdateHostKeyFP(ctx, cur.ID, ""); err != nil {
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	if h.deps.SSH != nil {
		h.deps.SSH.CloseHostClient(cur.ID)
	}
	updated, err := h.deps.Store.GetHost(ctx, cur.ID)
	if err != nil {
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	_, _ = h.deps.Store.AppendHostLog(ctx, h.deps.Vault, store.HostLogRecord{
		HostID:   cur.ID,
		Category: "system",
		Level:    "info",
		Source:   "host.reset_key",
		Message:  fmt.Sprintf("Reset SSH host key fingerprint for %s", cur.Name),
	})
	if h.deps.Logs != nil {
		h.deps.Logs.Publish(CategorySystem, "info", "host.reset_key", fmt.Sprintf("Reset SSH host key fingerprint for %s", cur.Name), map[string]any{
			"hostId": cur.ID,
		})
	}
	h.deps.Emit("vps:updated", updated)
	return updated, nil
}

func (h *HostService) DeleteHost(id string) error {
	ctx := context.Background()
	cur, err := h.deps.Store.GetHost(ctx, id)
	if err != nil {
		return h.deps.scrubErr(err)
	}
	var selfHostedNodeSecrets []string
	var hadSelfHostedNodes bool
	if nodes, nerr := h.deps.Store.ListProxyNodesByHost(ctx, cur.ID); nerr == nil {
		for _, n := range nodes {
			if strings.EqualFold(n.SourceType, "self_hosted") {
				hadSelfHostedNodes = true
				if ref := strings.TrimSpace(n.SecretRef); ref != "" {
					selfHostedNodeSecrets = append(selfHostedNodeSecrets, ref)
				}
			}
		}
	}
	// Cancel any in-flight async probe, single-host active flow runs, and pooled SSH connections before deleting.
	h.cancelAsyncProbe(cur.ID)
	if h.deps.FlowRunner != nil {
		h.deps.FlowRunner.CancelRunsForOnlyHost(cur.ID)
	}
	h.deps.SSH.CloseHostClient(cur.ID)
	// Delete from SQLite FIRST; only unbind/delete Vault secrets AFTER DB delete succeeds so failed deletes never orphan state.
	if err := h.deps.Store.DeleteHost(ctx, cur.ID); err != nil {
		return h.deps.scrubErr(err)
	}
	if cur.CredRef != "" {
		_ = h.deps.Vault.UnbindReference(ctx, cur.CredRef, "host", cur.ID, "credRef")
	}
	for _, ref := range selfHostedNodeSecrets {
		if h.deps.Vault != nil {
			_ = h.deps.Vault.Delete(ctx, ref)
		}
	}
	h.deps.Logs.Publish(CategorySystem, "info", "host.delete", "Deleted host "+cur.Name, map[string]any{"hostId": cur.ID})
	h.deps.Emit("vps:updated", map[string]string{"deleted": cur.ID})
	if hadSelfHostedNodes {
		h.deps.Emit("subscription:updated", map[string]any{"kind": "node", "action": "host_deleted", "hostId": cur.ID})
	}
	h.deps.Emit("vault:updated", map[string]string{"unbound": cur.ID})
	return nil
}

func (h *HostService) ProbeHost(id string) (probe.ProbeSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mySeq := h.beginProbeSeq(id, cancel)
	h.emitProbeStageStart(id, mySeq)
	emittedDone := false
	defer func() {
		if !emittedDone {
			h.emitProbeStageDone(id, mySeq, probe.ProbeSnapshot{HostID: id})
		}
		h.probeMu.Lock()
		if cur, ok := h.probeCancels[id]; ok && cur.seq == mySeq {
			delete(h.probeCancels, id)
		}
		h.probeMu.Unlock()
	}()
	snap, err := probe.RunHostProbeWithProgress(ctx, h.deps.SSH, h.deps.Store, id, func(stage string, partial probe.ProbeSnapshot) {
		h.emitProbeStageProgress(id, mySeq, stage, "host.probe", partial)
	})
	level := "info"
	msg := fmt.Sprintf("Zero-write probe completed for %s (rtt=%dms)", id, snap.Network.AvgRTTMs)
	if err != nil {
		level = "warn"
		msg = h.deps.Vault.ScrubText(fmt.Sprintf("Probe failed for %s: %v", id, err))
		if snap.Error == "" {
			snap.Error = h.deps.Vault.ScrubText(err.Error())
		} else {
			snap.Error = h.deps.Vault.ScrubText(snap.Error)
		}
	}
	if patch, rem := probe.ExtractProbeSnapshotAutoTags(snap, "host.probe"); len(patch) > 0 || len(rem) > 0 {
		_, _ = h.deps.Store.UpsertHostAutoTags(context.Background(), id, patch, rem)
	}
	_, _ = h.deps.Store.AppendHostLog(context.Background(), h.deps.Vault, store.HostLogRecord{
		HostID:   id,
		Category: "probe",
		Level:    level,
		Source:   "probe.network",
		Message:  msg,
	})
	h.deps.Logs.Publish(CategorySystem, level, "probe.network", msg, map[string]any{"hostId": id})
	emittedDone = true
	h.emitProbeStageDone(id, mySeq, snap)
	if latest, gerr := h.deps.Store.GetHost(context.Background(), id); gerr == nil && latest.ID != "" {
		h.deps.Emit("vps:updated", latest)
	} else {
		h.deps.Emit("vps:updated", map[string]string{"hostId": id})
	}
	// Wails & HTTP bridge parity: when host exists and RunHostProbe returns a stale snapshot with scrubbed Error,
	// return (snap, nil) so both Wails and HTTP callers receive the exact same resolved ProbeSnapshot DTO.
	if err != nil && snap.HostID != "" && snap.Stale {
		return snap, nil
	}
	return snap, h.deps.scrubErr(err)
}

// SetHostMutedAutoTags updates the muted auto-tag dimension list on hosts.auto_tags_json
// without modifying manual tags_json, and emits vps:updated so host sidebar & details refresh immediately.
func (h *HostService) SetHostMutedAutoTags(hostID string, mutedDims []string) (store.HostRecord, error) {
	ctx := context.Background()
	for _, raw := range mutedDims {
		dim := strings.ToLower(strings.TrimSpace(raw))
		if dim == "" || !store.IsValidAutoTagDim(dim) {
			return store.HostRecord{}, fmt.Errorf("%w: unsupported auto-tag dimension %q (must be net_env|ip_type|ip_risk|unlock|speed|probe)", ErrInvalidHost, raw)
		}
	}
	updated, err := h.deps.Store.SetHostMutedAutoTags(ctx, hostID, mutedDims)
	if err != nil {
		return store.HostRecord{}, h.deps.scrubErr(err)
	}
	h.deps.Emit("vps:updated", updated)
	return updated, nil
}

func (h *HostService) ListHostLogs(hostID string, limit int) ([]store.HostLogRecord, error) {
	return h.deps.Store.ListHostLogs(context.Background(), hostID, limit)
}

func (h *HostService) ListHostWorkflowRuns(hostID string, limit int) ([]store.HostWorkflowRunRecord, error) {
	return h.deps.Store.ListHostWorkflowRuns(context.Background(), hostID, limit)
}

// ListPhysicalNICs enumerates non-TUN, non-loopback local physical adapters (WLAN / Ethernet).
func (h *HostService) ListPhysicalNICs() ([]ssh.PhysicalNICInfo, error) {
	nics, err := probe.ListPhysicalNICs()
	if nics == nil {
		nics = []ssh.PhysicalNICInfo{}
	}
	return nics, h.deps.scrubErr(err)
}

// ProbePhysicalDirect binds a local physical NIC (bypassing OS TUN) to test direct TCP reachability & RTT,
// incrementally merging ONLY the directProbe dimension into hosts.probe_json.
func (h *HostService) ProbePhysicalDirect(hostID string, preferredNIC string) (probe.PhysicalDirectProbeResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host, err := h.deps.Store.GetHost(ctx, hostID)
	if err != nil {
		return probe.PhysicalDirectProbeResult{}, h.deps.scrubErr(err)
	}
	nic := strings.TrimSpace(preferredNIC)
	if nic == "" {
		nic = strings.TrimSpace(host.SSHBindNIC)
	}
	res := probe.ProbePhysicalDirectTCP(ctx, host.Host, host.Port, nic)
	if res.PhysicalDirectError != "" && h.deps.Vault != nil {
		res.PhysicalDirectError = h.deps.Vault.ScrubText(res.PhysicalDirectError)
	}
	_, _ = h.deps.Store.MergeHostProbeDimensions(context.Background(), h.deps.Vault, host.ID, "", -1, "", map[string]any{
		"directProbe": res,
		"probedAt":    res.ProbedAt,
	}, 0)
	latest, _ := h.deps.Store.GetHost(context.Background(), host.ID)
	h.deps.Emit("probe:updated", map[string]any{"hostId": host.ID, "directProbe": res, "probedAt": res.ProbedAt})
	if latest.ID != "" {
		h.deps.Emit("vps:updated", latest)
	}
	return res, nil
}

// RunReadOnlyAudit runs Wave 17 Steps ① (HostFacts + Physical NIC Direct Probe) & ② (privacy-mode xykt/IPQuality)
// with graceful degradation and incremental probe_json merge (never clobbering protocolDeploy or speedtest).
func (h *HostService) RunReadOnlyAudit(hostID string, preferredNIC string) (probe.ProbeSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	mySeq := h.beginProbeSeq(hostID, cancel)
	h.emitProbeStageStart(hostID, mySeq)
	emittedDone := false
	defer func() {
		if !emittedDone {
			h.emitProbeStageDone(hostID, mySeq, probe.ProbeSnapshot{HostID: hostID})
		}
		h.probeMu.Lock()
		if cur, ok := h.probeCancels[hostID]; ok && cur.seq == mySeq {
			delete(h.probeCancels, hostID)
		}
		h.probeMu.Unlock()
	}()
	snap, err := probe.RunReadOnlyAuditWithProgress(ctx, h.deps.SSH, h.deps.Store, hostID, preferredNIC, func(stage string, partial probe.ProbeSnapshot) {
		h.emitProbeStageProgress(hostID, mySeq, stage, "host.audit", partial)
	})
	level := "info"
	msg := fmt.Sprintf("Read-only audit (Steps 1-2) completed for %s (ssh=%dms)", hostID, snap.Network.AvgRTTMs)
	if err != nil {
		level = "warn"
		msg = h.deps.Vault.ScrubText(fmt.Sprintf("Read-only audit degraded for %s: %v", hostID, err))
		if snap.Error == "" {
			snap.Error = h.deps.Vault.ScrubText(err.Error())
		} else {
			snap.Error = h.deps.Vault.ScrubText(snap.Error)
		}
	}
	if patch, rem := probe.ExtractProbeSnapshotAutoTags(snap, "host.audit"); len(patch) > 0 || len(rem) > 0 {
		_, _ = h.deps.Store.UpsertHostAutoTags(context.Background(), hostID, patch, rem)
	}
	_, _ = h.deps.Store.AppendHostLog(context.Background(), h.deps.Vault, store.HostLogRecord{
		HostID:   hostID,
		Category: "probe",
		Level:    level,
		Source:   "probe.audit",
		Message:  msg,
	})
	h.deps.Logs.Publish(CategorySystem, level, "probe.audit", msg, map[string]any{"hostId": hostID})
	emittedDone = true
	h.emitProbeStageDone(hostID, mySeq, snap)
	if latest, gerr := h.deps.Store.GetHost(context.Background(), hostID); gerr == nil && latest.ID != "" {
		h.deps.Emit("vps:updated", latest)
	} else {
		h.deps.Emit("vps:updated", map[string]string{"hostId": hostID})
	}
	if err != nil && snap.HostID != "" && snap.Stale {
		return snap, nil
	}
	return snap, h.deps.scrubErr(err)
}

// BuildSingBoxClientBundle builds strict sing-box 1.12+ / 1.14.3 mobile & desktop client configs and share URIs
// strictly offline without persisting any private keys or credentials in SQLite.
func (h *HostService) BuildSingBoxClientBundle(req probe.SingBoxClientBundleRequest) (probe.SingBoxClientBundle, error) {
	res, err := probe.BuildSingBoxClientBundle(req)
	return res, h.deps.scrubErr(err)
}

// RunProtocolQuickSpeedtest executes Wave 17 Step ⑤ local physical-NIC isolated lightweight protocol speedtest
// and incrementally merges ONLY the speedtest dimension into hosts.probe_json when hostId exists.
func (h *HostService) RunProtocolQuickSpeedtest(req probe.SpeedtestV1Request) (probe.SpeedtestV1Report, error) {
	if strings.TrimSpace(req.DataDir) == "" && h.deps != nil {
		req.DataDir = h.deps.Paths.DataDir
	}
	if strings.TrimSpace(req.CustomSingBoxPath) == "" && h.deps != nil && h.deps.Config != nil {
		req.CustomSingBoxPath = strings.TrimSpace(h.deps.Config.Get().LocalProxy.CustomBinPath)
	}
	if h.deps != nil && !probe.HasSpeedtestRunnerForTest() {
		baseCtx := context.Background()
		if h.deps.bgCtx != nil {
			baseCtx = h.deps.bgCtx
		}
		_ = h.deps.ensureManagedSingBoxForSpeedtest(baseCtx, req.DataDir, req.CustomSingBoxPath)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rep, err := probe.RunProtocolQuickSpeedtest(ctx, req)
	if h.deps.Vault != nil {
		if rep.Error != "" {
			rep.Error = h.deps.Vault.ScrubText(rep.Error)
		}
		if rep.Summary != "" {
			rep.Summary = h.deps.Vault.ScrubText(rep.Summary)
		}
		if rep.Note != "" {
			rep.Note = h.deps.Vault.ScrubText(rep.Note)
		}
		for i := range rep.Results {
			if rep.Results[i].Error != "" {
				rep.Results[i].Error = h.deps.Vault.ScrubText(rep.Results[i].Error)
			}
		}
		for i := range rep.Protocols {
			if rep.Protocols[i].Error != "" {
				rep.Protocols[i].Error = h.deps.Vault.ScrubText(rep.Protocols[i].Error)
			}
		}
	}
	if strings.TrimSpace(req.HostID) != "" {
		if _, gerr := h.deps.Store.GetHost(context.Background(), req.HostID); gerr == nil {
			_, _ = h.deps.Store.MergeHostProbeDimensions(context.Background(), h.deps.Vault, req.HostID, "", -1, "", map[string]any{
				"speedtest": rep,
				"probedAt":  rep.ProbedAt,
			}, 0)
			if patch, rem := probe.ExtractSpeedtestAutoTags(rep, "official.speedtest.nic"); len(patch) > 0 || len(rem) > 0 {
				_, _ = h.deps.Store.UpsertHostAutoTags(context.Background(), req.HostID, patch, rem)
			}
			if latest, lerr := h.deps.Store.GetHost(context.Background(), req.HostID); lerr == nil && latest.ID != "" {
				h.deps.Emit("probe:updated", map[string]any{"hostId": req.HostID, "speedtest": rep, "probedAt": rep.ProbedAt})
				h.deps.Emit("vps:updated", latest)
			}
		}
	}
	return rep, h.deps.scrubErr(err)
}

// --- SSHService ---

type SSHService struct{ deps *Deps }

func NewSSHService(deps *Deps) *SSHService { return &SSHService{deps: deps} }

func (s *SSHService) OpenOrAttachPTY(hostID string, cols, rows int) (ssh.SessionSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	snap, err := s.deps.SSH.OpenOrAttachPTY(ctx, hostID, cols, rows)
	if err != nil {
		return snap, s.deps.scrubErr(err)
	}
	return snap, nil
}

func (s *SSHService) SendInput(sessionID, data string) error {
	return s.deps.scrubErr(s.deps.SSH.SendInput(sessionID, data))
}

func (s *SSHService) ResizePTY(sessionID string, cols, rows int) error {
	return s.deps.scrubErr(s.deps.SSH.ResizePTY(sessionID, cols, rows))
}

func (s *SSHService) CloseSession(sessionID string) error {
	return s.deps.scrubErr(s.deps.SSH.CloseSession(sessionID))
}

func (s *SSHService) ListActiveSessions() []ssh.ActiveSessionInfo {
	return s.deps.SSH.ListActiveSessions()
}

func (s *SSHService) PrepareAgentDiagnostic(hostID, excerpt string) string {
	scrubbed := s.deps.SSH.ScrubForAgent(excerpt)
	_, _ = s.deps.Store.AppendHostLog(context.Background(), s.deps.Vault, store.HostLogRecord{
		HostID:   hostID,
		Category: "agent_audit",
		Level:    "info",
		Source:   "ssh.diagnostic",
		Message:  fmt.Sprintf("Prepared %d chars of scrubbed PTY output for Agent diagnosis", len(scrubbed)),
	})
	s.deps.Logs.Publish(CategoryAgentAudit, "info", "ssh.diagnostic", fmt.Sprintf("Sent scrubbed SSH excerpt from %s to Agent", hostID), map[string]any{
		"hostId": hostID,
	})
	return scrubbed
}

// --- SFTPService ---

type SFTPService struct{ deps *Deps }

func NewSFTPService(deps *Deps) *SFTPService { return &SFTPService{deps: deps} }

func (s *SFTPService) ListDir(hostID, remoteDir string) ([]ssh.RemoteFileEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := s.deps.SSH.ListDir(ctx, hostID, remoteDir)
	return res, s.deps.scrubErr(err)
}

func (s *SFTPService) Stat(hostID, remotePath string) (ssh.RemoteFileEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := s.deps.SSH.Stat(ctx, hostID, remotePath)
	return res, s.deps.scrubErr(err)
}

func (s *SFTPService) ReadTextPreview(hostID, remotePath string) (ssh.TextPreview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := s.deps.SSH.ReadTextPreview(ctx, hostID, remotePath, ssh.DefaultTextPreviewMaxBytes)
	return res, s.deps.scrubErr(err)
}

func (s *SFTPService) SaveTextFile(hostID, remotePath, content string, createBackup bool) (ssh.SaveFileResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := s.deps.SSH.SaveTextFile(ctx, hostID, remotePath, content, createBackup)
	return res, s.deps.scrubErr(err)
}

func (s *SFTPService) UploadBase64(hostID, remotePath, base64Data string) error {
	raw, err := base64.StdEncoding.DecodeString(base64Data)
	if err != nil {
		return fmt.Errorf("%w: decode upload base64: %v", ssh.ErrInvalidInput, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return s.deps.scrubErr(s.deps.SSH.UploadBytes(ctx, hostID, remotePath, raw))
}

func (s *SFTPService) DownloadBase64(hostID, remotePath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	raw, err := s.deps.SSH.DownloadBytes(ctx, hostID, remotePath)
	if err != nil {
		return "", s.deps.scrubErr(err)
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

func (s *SFTPService) Mkdir(hostID, remoteDir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return s.deps.scrubErr(s.deps.SSH.Mkdir(ctx, hostID, remoteDir))
}

func (s *SFTPService) Remove(hostID, remotePath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return s.deps.scrubErr(s.deps.SSH.Remove(ctx, hostID, remotePath))
}

func (s *SFTPService) Rename(hostID, oldPath, newPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return s.deps.scrubErr(s.deps.SSH.Rename(ctx, hostID, oldPath, newPath))
}

func (s *SFTPService) Chmod(hostID, remotePath, modeOctal string) (ssh.RemoteFileEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	entry, err := s.deps.SSH.Chmod(ctx, hostID, remotePath, modeOctal)
	return entry, s.deps.scrubErr(err)
}

var reSlug = lazyre.Regexp{Pattern: `[^a-z0-9-]+`}

func makeHostSlug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = reSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "host-" + uuid.NewString()[:8]
	}
	return s
}
