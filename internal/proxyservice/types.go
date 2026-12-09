package proxyservice

import "errors"

// ServiceVersion identifies the RouteHelm Core Service binary and IPC protocol version.
const ServiceVersion = "1.0.0"

// HeaderToken is the HTTP header carrying the local authentication token over IPC.
const HeaderToken = "X-RouteHelm-Service-Token"

var (
	// ErrServiceUnavailable indicates the core service IPC endpoint could not be reached.
	ErrServiceUnavailable = errors.New("routehelm core service is unavailable")
	// ErrServiceUnauthorized indicates the service rejected the provided IPC token.
	ErrServiceUnauthorized = errors.New("routehelm core service token rejected")
	// ErrInvalidBinary indicates the requested sing-box binary failed allowlist validation.
	ErrInvalidBinary = errors.New("invalid sing-box binary path")
	// ErrInvalidConfig indicates the requested runtime-config.json failed validation.
	ErrInvalidConfig = errors.New("invalid runtime config path")
	// ErrElevationCanceled indicates the user dismissed or declined the OS privilege prompt.
	ErrElevationCanceled = errors.New("privilege elevation canceled by user")
	// ErrServiceBinaryNotFound indicates routehelm-service executable could not be located.
	ErrServiceBinaryNotFound = errors.New("routehelm-service binary not found")
	// ErrUnsupportedPlatform indicates the current OS does not support the core service.
	ErrUnsupportedPlatform = errors.New("core service is not supported on this platform")
)

// ServiceStatus describes the installed, running, and IPC health state of the core service.
type ServiceStatus struct {
	Supported       bool   `json:"supported"`
	Installed       bool   `json:"installed"`
	Running         bool   `json:"running"`
	Healthy         bool   `json:"healthy"`
	Version         string `json:"version,omitempty"`
	BinaryPath      string `json:"binaryPath,omitempty"`
	ServiceBinary   string `json:"serviceBinary,omitempty"`
	Platform        string `json:"platform"`
	ElevationMethod string `json:"elevationMethod,omitempty"`
	NeedsUpgrade    bool   `json:"needsUpgrade"`
	Error           string `json:"error,omitempty"`
}

// HealthResponse is returned by GET /v1/health on the core service IPC server.
type HealthResponse struct {
	OK            bool   `json:"ok"`
	Version       string `json:"version"`
	PID           int    `json:"pid"`
	Running       bool   `json:"running"`
	ChildPID      int    `json:"childPid,omitempty"`
	OwnerPID      int    `json:"ownerPid,omitempty"`
	StartedAt     string `json:"startedAt,omitempty"`
	LastExitError string `json:"lastExitError,omitempty"`
	LastExitAt    string `json:"lastExitAt,omitempty"`
}

// StartRequest is sent to POST /v1/start to launch a validated sing-box process.
type StartRequest struct {
	BinaryPath string `json:"binaryPath"`
	ConfigPath string `json:"configPath"`
	OwnerPID   int    `json:"ownerPid"`
	GraceMs    int    `json:"graceMs,omitempty"`
}

// StartResponse is returned by POST /v1/start.
type StartResponse struct {
	OK       bool `json:"ok"`
	ChildPID int  `json:"childPid"`
}

// StopRequest is sent to POST /v1/stop to gracefully terminate sing-box.
type StopRequest struct {
	GraceMs int `json:"graceMs,omitempty"`
}

// StopResponse is returned by POST /v1/stop.
type StopResponse struct {
	OK bool `json:"ok"`
}

// LogEntry represents a single scrubbed log line captured from sing-box stdout/stderr.
type LogEntry struct {
	Seq       uint64 `json:"seq"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Payload   string `json:"payload"`
}

// LogsResponse is returned by GET /v1/logs?since=<seq>.
type LogsResponse struct {
	Entries []LogEntry `json:"entries"`
	LastSeq uint64     `json:"lastSeq"`
}
