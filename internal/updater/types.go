package updater

import (
	"context"
	"errors"
	"time"

	"routehelm/internal/config"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

var (
	ErrInvalidManifest    = errors.New("invalid or malformed release manifest")
	ErrMissingSignature   = errors.New("release manifest missing required sha256 or ed25519 signature")
	ErrDigestMismatch     = errors.New("downloaded package SHA-256 digest mismatch")
	ErrSignatureInvalid   = errors.New("downloaded package Ed25519 signature verification failed")
	ErrDownloadCanceled   = errors.New("update download canceled")
	ErrGuardBlocked       = errors.New("restart blocked by active operations")
	ErrNoStagedUpdate     = errors.New("no verified staged update available")
	ErrSnapshotNotFound   = errors.New("backup snapshot not found")
	ErrInvalidProxyConfig = errors.New("invalid custom proxy configuration")
)

type GuardChoice string

const (
	GuardWaitCompletion       GuardChoice = "wait_completion"
	GuardInstallOnQuit        GuardChoice = "install_on_quit"
	GuardForceSnapshotRestart GuardChoice = "force_snapshot_restart"
)

type ManifestAsset struct {
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Ed25519Sig string `json:"ed25519Sig"`
}

type Manifest struct {
	Version     string                   `json:"version"`
	Channel     string                   `json:"channel"`
	PublishedAt string                   `json:"publishedAt"`
	Changelog   string                   `json:"changelog"`
	Assets      map[string]ManifestAsset `json:"assets"`
}

type ActiveTaskCounts struct {
	SSHSessions        int  `json:"sshSessions"`
	SFTPTransfers      int  `json:"sftpTransfers"`
	WorkflowRuns       int  `json:"workflowRuns"`
	AgentRuns          int  `json:"agentRuns"`
	PendingHITL        int  `json:"pendingHitl"`
	UpdaterDownloading bool `json:"updaterDownloading"`
	TotalBlocking      int  `json:"totalBlocking"`
}

type RestartGuardStatus struct {
	Allowed bool             `json:"allowed"`
	Reasons []string         `json:"reasons,omitempty"`
	Counts  ActiveTaskCounts `json:"counts"`
}

type StatusDTO struct {
	CurrentVersion   string              `json:"currentVersion"`
	LatestVersion    string              `json:"latestVersion,omitempty"`
	Channel          string              `json:"channel"`
	CheckInterval    string              `json:"checkInterval"`
	DownloadPolicy   string              `json:"downloadPolicy"`
	ProxyMode        string              `json:"proxyMode"`
	State            string              `json:"state"`
	UpdateAvailable  bool                `json:"updateAvailable"`
	Skipped          bool                `json:"skipped"`
	SkippedVersion   string              `json:"skippedVersion,omitempty"`
	Changelog        string              `json:"changelog,omitempty"`
	PublishedAt      string              `json:"publishedAt,omitempty"`
	AssetURL         string              `json:"assetUrl,omitempty"`
	AssetSize        int64               `json:"assetSize"`
	DownloadedBytes  int64               `json:"downloadedBytes"`
	TotalBytes       int64               `json:"totalBytes"`
	ProgressPercent  float64             `json:"progressPercent"`
	VerifyStatus     string              `json:"verifyStatus,omitempty"`
	Verified         bool                `json:"verified"`
	StagedPath       string              `json:"stagedPath,omitempty"`
	InstallOnQuit    bool                `json:"installOnQuit"`
	LastCheckedAt    string              `json:"lastCheckedAt,omitempty"`
	LastError        string              `json:"lastError,omitempty"`
	ActiveSnapshotID string              `json:"activeSnapshotId,omitempty"`
	GuardStatus      *RestartGuardStatus `json:"guardStatus,omitempty"`
	PendingChoice    string              `json:"pendingChoice,omitempty"`
	RestartPending   bool                `json:"restartPending"`
}

type SnapshotInfo struct {
	ID             string   `json:"id"`
	CreatedAt      string   `json:"createdAt"`
	Version        string   `json:"version"`
	Reason         string   `json:"reason,omitempty"`
	Dir            string   `json:"dir"`
	SettingsSHA256 string   `json:"settingsSha256"`
	DBSHA256       string   `json:"dbSha256"`
	VaultKeySHA256 string   `json:"vaultKeySha256,omitempty"`
	FlowsSHA256    string   `json:"flowsSha256,omitempty"`
	Files          []string `json:"files"`
}

type ManagerConfig struct {
	Paths             config.HomePaths
	Store             *store.Store
	Vault             *vault.Vault
	Config            *config.Manager
	Emit              func(event string, data any)
	Log               func(category, level, source, msg string, meta map[string]any)
	InspectGuard      func(ctx context.Context) RestartGuardStatus
	TerminateTasks    func(ctx context.Context) error
	OnRollback        func(ctx context.Context)
	ApplyHook         func(ctx context.Context, stagedPath string, manifest Manifest) error
	HTTPTimeout       time.Duration
	GuardPollInterval time.Duration
}
