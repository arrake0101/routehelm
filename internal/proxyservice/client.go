package proxyservice

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client communicates with routehelm-service over local OS IPC and manages installation lifecycle.
type Client struct {
	ipcAddr   string
	tokenPath string
	dataDir   string
	timeout   time.Duration

	mu            sync.RWMutex
	cachedToken   string
	explicitToken string
}

// NewClient constructs a Client bound to the platform default IPC endpoint and token file.
func NewClient(dataDir string) *Client {
	return NewClientWithConfig(DefaultIPCAddr(), DefaultTokenPath(), dataDir)
}

// NewClientWithConfig constructs a Client with custom IPC endpoint and token file paths.
func NewClientWithConfig(ipcAddr, tokenPath, dataDir string) *Client {
	addr := strings.TrimSpace(ipcAddr)
	if addr == "" {
		addr = DefaultIPCAddr()
	}
	tokPath := strings.TrimSpace(tokenPath)
	if tokPath == "" {
		tokPath = DefaultTokenPath()
	}
	return &Client{
		ipcAddr:   addr,
		tokenPath: tokPath,
		dataDir:   strings.TrimSpace(dataDir),
		timeout:   ipcClientTimeout,
	}
}

// SetToken explicitly sets the IPC authentication token (primarily for unit tests).
func (c *Client) SetToken(token string) {
	c.mu.Lock()
	c.explicitToken = strings.TrimSpace(token)
	c.cachedToken = c.explicitToken
	c.mu.Unlock()
}

func (c *Client) loadToken(forceReload bool) string {
	c.mu.RLock()
	if c.explicitToken != "" {
		tok := c.explicitToken
		c.mu.RUnlock()
		return tok
	}
	if !forceReload && c.cachedToken != "" {
		tok := c.cachedToken
		c.mu.RUnlock()
		return tok
	}
	c.mu.RUnlock()

	tok, err := ReadToken(c.tokenPath)
	if err != nil {
		return ""
	}
	c.mu.Lock()
	c.cachedToken = tok
	c.mu.Unlock()
	return tok
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var payload []byte
	if reqBody != nil {
		var err error
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return err
		}
	}

	attempt := func(forceTokenReload bool) (int, []byte, error) {
		timeout := c.timeout
		if timeout <= 0 {
			timeout = ipcClientTimeout
		}
		deadline := time.Now().Add(timeout)
		if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(deadline) {
			deadline = ctxDL
		}
		reqCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()

		conn, err := DialIPC(reqCtx, c.ipcAddr)
		if err != nil {
			return 0, nil, fmt.Errorf("%w: %v", ErrServiceUnavailable, err)
		}
		stopClose := context.AfterFunc(reqCtx, func() {
			_ = conn.Close()
		})
		defer func() {
			stopClose()
			_ = conn.Close()
		}()
		_ = conn.SetDeadline(deadline)

		tok := c.loadToken(forceTokenReload)
		if err := writeIPCRequest(conn, method, path, tok, payload); err != nil {
			return 0, nil, fmt.Errorf("%w: %v", ErrServiceUnavailable, err)
		}
		resp, err := readIPCResponse(bufio.NewReaderSize(conn, 4096), ipcMaxResponseBody)
		if err != nil {
			return 0, nil, fmt.Errorf("%w: %v", ErrServiceUnavailable, err)
		}
		return resp.StatusCode, resp.Body, nil
	}

	status, raw, err := attempt(false)
	if err != nil {
		return err
	}
	if status == statusUnauthorized {
		status, raw, err = attempt(true)
		if err != nil {
			return err
		}
	}
	if status == statusUnauthorized {
		return ErrServiceUnauthorized
	}
	if status < 200 || status >= 300 {
		var errObj struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errObj)
		msg := strings.TrimSpace(errObj.Error)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		switch errObj.Code {
		case "invalid_binary":
			return fmt.Errorf("%w: %s", ErrInvalidBinary, msg)
		case "invalid_config":
			return fmt.Errorf("%w: %s", ErrInvalidConfig, msg)
		default:
			return fmt.Errorf("core service %s returned HTTP %d: %s", path, status, msg)
		}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode core service response: %w", err)
		}
	}
	return nil
}

// Health queries GET /v1/health on the core service daemon.
func (c *Client) Health(ctx context.Context) (HealthResponse, error) {
	var resp HealthResponse
	if err := c.doJSON(ctx, httpMethodGet, "/v1/health", nil, &resp); err != nil {
		return HealthResponse{}, err
	}
	return resp, nil
}

// Start requests the core service daemon to launch sing-box with the validated binary and config.
func (c *Client) Start(ctx context.Context, req StartRequest) (StartResponse, error) {
	var resp StartResponse
	if err := c.doJSON(ctx, httpMethodPost, "/v1/start", req, &resp); err != nil {
		return StartResponse{}, err
	}
	return resp, nil
}

// Stop requests the core service daemon to gracefully stop the running sing-box child.
func (c *Client) Stop(ctx context.Context, graceMs int) error {
	var resp StopResponse
	return c.doJSON(ctx, httpMethodPost, "/v1/stop", StopRequest{GraceMs: graceMs}, &resp)
}

// Logs fetches scrubbed sing-box log entries emitted after sequence number since.
func (c *Client) Logs(ctx context.Context, since uint64) (LogsResponse, error) {
	var resp LogsResponse
	path := "/v1/logs?since=" + strconv.FormatUint(since, 10)
	if err := c.doJSON(ctx, httpMethodGet, path, nil, &resp); err != nil {
		return LogsResponse{}, err
	}
	return resp, nil
}

// Status inspects OS service registration, installed binary paths, and IPC health.
func (c *Client) Status(ctx context.Context) ServiceStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	st := ServiceStatus{
		Supported:       platformSupported(),
		BinaryPath:      ResolveServiceBinary(c.dataDir),
		ServiceBinary:   DefaultInstalledBinaryPath(),
		Platform:        runtime.GOOS,
		ElevationMethod: platformElevationMethod(),
	}
	if !st.Supported {
		return st
	}

	installed, running := queryPlatformServiceState()
	st.Installed = installed
	st.Running = running

	healthCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	health, err := c.Health(healthCtx)
	if err == nil && health.OK {
		st.Healthy = true
		st.Running = true
		st.Version = health.Version
		if !st.Installed && isRegularLocalFile(st.ServiceBinary) {
			st.Installed = true
		}
		st.NeedsUpgrade = st.Version != "" && st.Version != ServiceVersion
	} else if err != nil && st.Running {
		st.Error = err.Error()
	}
	return st
}

// Install installs and starts routehelm-service with a single OS privilege elevation prompt.
func (c *Client) Install(ctx context.Context) (ServiceStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !platformSupported() {
		return c.Status(ctx), ErrUnsupportedPlatform
	}
	srcBin := ResolveServiceBinary(c.dataDir)
	if srcBin == "" {
		return c.Status(ctx), ErrServiceBinaryNotFound
	}
	if err := InstallElevated(ctx, srcBin); err != nil {
		st := c.Status(ctx)
		st.Error = err.Error()
		return st, err
	}
	if err := c.waitUntilHealthy(ctx, 10*time.Second); err != nil {
		st := c.Status(ctx)
		st.Error = err.Error()
		return st, err
	}
	return c.Status(ctx), nil
}

// Uninstall stops and removes routehelm-service with OS privilege elevation.
func (c *Client) Uninstall(ctx context.Context) (ServiceStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !platformSupported() {
		return c.Status(ctx), ErrUnsupportedPlatform
	}
	_ = c.Stop(ctx, defaultGraceMs)

	helperBin := DefaultInstalledBinaryPath()
	if !isRegularLocalFile(helperBin) {
		helperBin = ResolveServiceBinary(c.dataDir)
	}
	if helperBin == "" {
		return c.Status(ctx), ErrServiceBinaryNotFound
	}
	if err := UninstallElevated(ctx, helperBin); err != nil {
		st := c.Status(ctx)
		st.Error = err.Error()
		return st, err
	}
	c.mu.Lock()
	c.cachedToken = ""
	c.mu.Unlock()
	return c.Status(ctx), nil
}

// Restart restarts the installed core service and waits for IPC health.
func (c *Client) Restart(ctx context.Context) (ServiceStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !platformSupported() {
		return c.Status(ctx), ErrUnsupportedPlatform
	}
	helperBin := DefaultInstalledBinaryPath()
	if !isRegularLocalFile(helperBin) {
		helperBin = ResolveServiceBinary(c.dataDir)
	}
	if helperBin == "" {
		return c.Status(ctx), ErrServiceBinaryNotFound
	}
	if err := RestartElevated(ctx, helperBin); err != nil {
		st := c.Status(ctx)
		st.Error = err.Error()
		return st, err
	}
	if err := c.waitUntilHealthy(ctx, 10*time.Second); err != nil {
		st := c.Status(ctx)
		st.Error = err.Error()
		return st, err
	}
	return c.Status(ctx), nil
}

func (c *Client) waitUntilHealthy(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		checkCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		health, err := c.Health(checkCtx)
		cancel()
		if err == nil && health.OK {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("core service did not become healthy within %s: %w", timeout, err)
			}
			return errors.New("core service did not become healthy in time")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}
