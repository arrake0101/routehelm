package proxy

import (
	"fmt"
	"strings"
	"testing"
)

func TestBuildScrubber_OverlappingAndMultipleSecrets(t *testing.T) {
	mgr := &Manager{
		scrubFn: func(s string) string {
			return strings.ReplaceAll(s, "baseSecret999", "[VAULT_REDACTED]")
		},
	}
	// Overlapping prefix secrets: shorter "tok123" MUST NOT partially leak suffix of "tok123456789".
	scrub := mgr.buildScrubber([]string{"", "tok123", "tok123456789", "tok123", "anotherPass!@#"})
	in := "auth=tok123456789 fallback=tok123 pass=anotherPass!@# extra=baseSecret999"
	got := scrub(in)
	for _, forbidden := range []string{"tok123456789", "456789", "tok123", "anotherPass!@#", "baseSecret999"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("secret substring %q leaked in %q", forbidden, got)
		}
	}
	want := "auth=[REDACTED] fallback=[REDACTED] pass=[REDACTED] extra=[VAULT_REDACTED]"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func BenchmarkBuildScrubber_20Secrets(b *testing.B) {
	secrets := make([]string, 20)
	for i := range secrets {
		secrets[i] = fmt.Sprintf("proxy-node-secret-uuid-%02d-abcdef123456", i)
	}
	mgr := &Manager{}
	scrub := mgr.buildScrubber(secrets)
	cleanLine := "INFO[0042] [1234567890] outbound/vless[jp-tokyo-01]: outbound connection to api.github.com:443 established in 34ms"
	dirtyLine := "WARN[0043] auth failed with token " + secrets[17] + " on node jp-tokyo-01"

	b.Run("CleanLine", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = scrub(cleanLine)
		}
	})
	b.Run("DirtyLine", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = scrub(dirtyLine)
		}
	})
}
