package probe_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"routehelm/internal/config"
	"routehelm/internal/probe"
	"routehelm/internal/ssh"
	"routehelm/internal/store"
	"routehelm/internal/vault"
)

func TestEvaluatePanelHostEligibility(t *testing.T) {
	t.Run("eligible public IP host", func(t *testing.T) {
		elig := probe.EvaluatePanelHostEligibility(store.HostRecord{
			ID:          "vps-pub-1",
			Name:        "154.49.152.2",
			Host:        "154.49.152.2",
			Port:        20020,
			NetworkMode: "public_ip",
			FactsJSON:   `{"networkMode":"public_ip","ramTotalMb":2048,"diskTotalGb":30.0,"diskUsedGb":2.0}`,
		})
		if !elig.Eligible {
			t.Fatalf("expected public 2GB/28GB host eligible, got %+v", elig)
		}
		if elig.MemTotalMB != 2048 || elig.DiskAvailGB != 28.0 {
			t.Fatalf("unexpected metrics: mem=%d diskAvail=%.2f", elig.MemTotalMB, elig.DiskAvailGB)
		}
	})

	t.Run("unprobed mock host with empty networkMode and 0 mem/disk stays eligible", func(t *testing.T) {
		elig := probe.EvaluatePanelHostEligibility(store.HostRecord{
			ID:        "mock-host",
			Name:      "Mock Public",
			Host:      "203.0.113.10",
			Port:      22,
			FactsJSON: "{}",
			ProbeJSON: "{}",
		})
		if !elig.Eligible {
			t.Fatalf("expected unprobed mock host eligible for backward test compat, got %+v", elig)
		}
	})

	t.Run("NAT + low RAM + low disk rejected with all reasons", func(t *testing.T) {
		elig := probe.EvaluatePanelHostEligibility(store.HostRecord{
			ID:          "nat-256",
			Name:        "绿云软银",
			Host:        "167.253.156.4",
			Port:        31133,
			NetworkMode: "nat",
			ProbeJSON:   `{"hostfacts":{"networkMode":"nat","ramTotalMb":256,"diskTotalGb":2.0,"diskUsedGb":1.0}}`,
		})
		if elig.Eligible {
			t.Fatalf("expected NAT + 256MB + 1.0GB host rejected, got %+v", elig)
		}
		if len(elig.Reasons) != 3 || len(elig.ReasonsEn) != 3 {
			t.Fatalf("expected 3 reasons (NAT, RAM, disk), got zh=%v en=%v", elig.Reasons, elig.ReasonsEn)
		}
	})

	t.Run("probeJson hostfacts networkMode=nat overrides empty record networkMode", func(t *testing.T) {
		elig := probe.EvaluatePanelHostEligibility(store.HostRecord{
			ID:          "nat-probe-only",
			Name:        "NAT-ProbeOnly",
			Host:        "64.120.92.167",
			Port:        36032,
			NetworkMode: "public_ip",
			ProbeJSON:   `{"hostfacts":{"networkMode":"nat","ramTotalMb":1024,"diskTotalGb":10.0,"diskUsedGb":2.0}}`,
		})
		if elig.Eligible || !strings.Contains(elig.Reason, "NAT") || !strings.Contains(elig.ReasonEn, "NAT") {
			t.Fatalf("expected probeJson hostfacts.networkMode=nat to reject host, got %+v", elig)
		}
	})

	t.Run("public IP host with <512MB RAM rejected", func(t *testing.T) {
		elig := probe.EvaluatePanelHostEligibility(store.HostRecord{
			ID:          "low-ram",
			Name:        "LowRAM-384",
			Host:        "198.51.100.20",
			Port:        22,
			NetworkMode: "public_ip",
			FactsJSON:   `{"ramTotalMb":384,"diskTotalGb":10.0,"diskUsedGb":1.0}`,
		})
		if elig.Eligible || !strings.Contains(elig.Reason, "512") {
			t.Fatalf("expected <512MB host rejected, got %+v", elig)
		}
	})

	t.Run("public IP host with <1.5GB free disk rejected", func(t *testing.T) {
		elig := probe.EvaluatePanelHostEligibility(store.HostRecord{
			ID:          "low-disk",
			Name:        "LowDisk",
			Host:        "198.51.100.21",
			Port:        22,
			NetworkMode: "public_ip",
			FactsJSON:   `{"ramTotalMb":1024,"diskTotalGb":5.0,"diskUsedGb":3.8}`,
		})
		if elig.Eligible || !strings.Contains(elig.Reason, "1.5") {
			t.Fatalf("expected <1.5GB avail disk host rejected, got %+v", elig)
		}
	})
}

func TestDeployHostProbeHubRejectsIneligibleHostsBeforeSSH(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "rh.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	v, err := vault.Open(st.DB(), filepath.Join(tmp, "vault.key"))
	if err != nil {
		t.Fatalf("vault.Open: %v", err)
	}
	defer v.Close()
	cfg, err := config.NewManager(filepath.Join(tmp, "settings.json"))
	if err != nil {
		t.Fatalf("config.NewManager: %v", err)
	}
	sshMgr := ssh.NewManager(st, v, cfg, nil, nil)

	cases := []struct {
		name string
		rec  store.HostRecord
	}{
		{
			name: "NAT host",
			rec: store.HostRecord{
				ID:          "nat-1",
				Name:        "NAT-Host",
				Host:        "198.51.100.50",
				Port:        30022,
				Username:    "root",
				CredRef:     "vault://hosts/nat-1",
				NetworkMode: "nat",
				FactsJSON:   `{"ramTotalMb":1024,"diskTotalGb":20.0,"diskUsedGb":2.0}`,
			},
		},
		{
			name: "low RAM host",
			rec: store.HostRecord{
				ID:          "ram-256",
				Name:        "RAM-256",
				Host:        "198.51.100.51",
				Port:        22,
				Username:    "root",
				CredRef:     "vault://hosts/ram-256",
				NetworkMode: "public_ip",
				FactsJSON:   `{"ramTotalMb":256,"diskTotalGb":20.0,"diskUsedGb":2.0}`,
			},
		},
		{
			name: "low disk host",
			rec: store.HostRecord{
				ID:          "disk-low",
				Name:        "Disk-Low",
				Host:        "198.51.100.52",
				Port:        22,
				Username:    "root",
				CredRef:     "vault://hosts/disk-low",
				NetworkMode: "public_ip",
				FactsJSON:   `{"ramTotalMb":1024,"diskTotalGb":2.0,"diskUsedGb":1.2}`,
			},
		},
	}

	deps := &probe.HubDeployDeps{
		Config: cfg,
		Store:  st,
		Vault:  v,
		SSH:    sshMgr,
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := st.UpsertHost(ctx, tc.rec); err != nil {
				t.Fatalf("UpsertHost: %v", err)
			}
			_, err := probe.DeployHostProbeHub(ctx, deps, probe.DeployHostHubRequest{
				HostID:           tc.rec.ID,
				PublicBaseURL:    "https://probe.example.com",
				ConfirmCaddyInit: true,
			})
			if !errors.Is(err, probe.ErrHostIneligibleForPanel) {
				t.Fatalf("expected ErrHostIneligibleForPanel for %s, got: %v", tc.name, err)
			}
		})
	}
}
