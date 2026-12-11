package flow

import (
	"testing"
)

func BenchmarkRepoListFlows(b *testing.B) {
	repo, err := NewRepo(b.TempDir())
	if err != nil {
		b.Fatalf("NewRepo: %v", err)
	}
	if _, err := repo.MaterializeTemplate(TemplateVPSOnboarding, "vps-onboarding", "", false); err != nil {
		b.Fatalf("materialize vps-onboarding: %v", err)
	}
	if _, err := repo.MaterializeTemplate(TemplateReadOnlyInspect, "read-only-inspect", "", false); err != nil {
		b.Fatalf("materialize read-only-inspect: %v", err)
	}
	if _, err := repo.MaterializeTemplate(TemplateNodeSpeedtestScheduled, "node-speedtest", "", false); err != nil {
		b.Fatalf("materialize node-speedtest: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		list, err := repo.ListFlows()
		if err != nil || len(list) != 3 {
			b.Fatalf("ListFlows: len=%d err=%v", len(list), err)
		}
	}
}
