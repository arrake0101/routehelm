package updater

import (
	"strings"
	"testing"

	"routehelm/internal/config"
)

// TestResolveManifestURLDefaultChannels pins the official update endpoints.
//
// Regression context: the default base used to be
// "https://github.com/routehelm/routehelm/releases/latest/download" (a repository
// that does not exist) and the path always appended "{channel}/manifest.json".
// GitHub Release assets are flat files, so neither "{channel}/manifest.json" nor
// a nonexistent repo can ever resolve — every public install failed its update
// check. These tests lock in the corrected stable/beta endpoints.
func TestResolveManifestURLDefaultChannels(t *testing.T) {
	orig := DefaultRepoBase
	t.Cleanup(func() { DefaultRepoBase = orig })
	DefaultRepoBase = "https://github.com/arrake0101/routehelm"
	t.Setenv("ROUTEHELM_UPDATER_URL", "")

	cases := []struct {
		name    string
		channel string
		want    string
	}{
		{
			name:    "stable reads latest.json from the latest non-prerelease release",
			channel: "stable",
			want:    "https://github.com/arrake0101/routehelm/releases/latest/download/latest.json",
		},
		{
			name:    "empty channel falls back to stable",
			channel: "",
			want:    "https://github.com/arrake0101/routehelm/releases/latest/download/latest.json",
		},
		{
			name:    "beta reads the rolling beta release because releases/latest skips prereleases",
			channel: "beta",
			want:    "https://github.com/arrake0101/routehelm/releases/download/beta/latest.json",
		},
		{
			name:    "channel matching is case-insensitive",
			channel: "BETA",
			want:    "https://github.com/arrake0101/routehelm/releases/download/beta/latest.json",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveManifestURL(config.UpdaterSettings{Channel: tc.channel})
			if got != tc.want {
				t.Fatalf("ResolveManifestURL(%q) = %q, want %q", tc.channel, got, tc.want)
			}
		})
	}
}

// TestResolveManifestURLNeverYieldsNestedChannelPath guards against reintroducing
// the "{channel}/manifest.json" asset layout, which GitHub Releases cannot host
// because release assets are a flat namespace.
func TestResolveManifestURLNeverYieldsNestedChannelPath(t *testing.T) {
	orig := DefaultRepoBase
	t.Cleanup(func() { DefaultRepoBase = orig })
	DefaultRepoBase = "https://github.com/arrake0101/routehelm"
	t.Setenv("ROUTEHELM_UPDATER_URL", "")

	for _, ch := range []string{"stable", "beta"} {
		got := ResolveManifestURL(config.UpdaterSettings{Channel: ch})
		if strings.Contains(got, "/"+ch+"/manifest.json") {
			t.Fatalf("channel %q still resolves to nested manifest path %q", ch, got)
		}
		if !strings.HasSuffix(got, "/latest.json") {
			t.Fatalf("channel %q must resolve to a flat latest.json asset, got %q", ch, got)
		}
	}
}

// TestResolveManifestURLMirrorAndEnvOverrides verifies the legacy override
// protocols still win over the official defaults and keep their documented
// mirror layout ({mirror}/releases/{channel}/manifest.json).
func TestResolveManifestURLMirrorAndEnvOverrides(t *testing.T) {
	orig := DefaultRepoBase
	t.Cleanup(func() { DefaultRepoBase = orig })
	DefaultRepoBase = "https://github.com/arrake0101/routehelm"

	t.Setenv("ROUTEHELM_UPDATER_URL", "")
	if got, want := ResolveManifestURL(config.UpdaterSettings{
		Channel:   "stable",
		MirrorURL: "https://mirror.example.com",
	}), "https://mirror.example.com/releases/stable/manifest.json"; got != want {
		t.Fatalf("mirrorURL without /releases suffix = %q, want %q", got, want)
	}
	if got, want := ResolveManifestURL(config.UpdaterSettings{
		Channel:   "beta",
		MirrorURL: "https://mirror.example.com/releases",
	}), "https://mirror.example.com/releases/beta/manifest.json"; got != want {
		t.Fatalf("mirrorURL with /releases suffix = %q, want %q", got, want)
	}

	t.Setenv("ROUTEHELM_UPDATER_URL", "https://env.example.com/releases")
	if got, want := ResolveManifestURL(config.UpdaterSettings{Channel: "stable"}),
		"https://env.example.com/releases/stable/manifest.json"; got != want {
		t.Fatalf("env override = %q, want %q", got, want)
	}
}

// TestDefaultRepoBaseIsLinkTimeOverridable ensures the default stays a var so
// release builds can rebake it from ${{ github.repository }} and fork builds
// don't silently point at the upstream repo's releases.
func TestDefaultRepoBaseIsLinkTimeOverridable(t *testing.T) {
	orig := DefaultRepoBase
	t.Cleanup(func() { DefaultRepoBase = orig })

	DefaultRepoBase = "https://github.com/some-fork/routehelm/"
	t.Setenv("ROUTEHELM_UPDATER_URL", "")
	got := ResolveManifestURL(config.UpdaterSettings{Channel: "stable"})
	want := "https://github.com/some-fork/routehelm/releases/latest/download/latest.json"
	if got != want {
		t.Fatalf("overridden DefaultRepoBase = %q, want %q (trailing slash must be trimmed)", got, want)
	}
}
