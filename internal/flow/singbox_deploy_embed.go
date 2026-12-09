package flow

import (
	"bytes"
	"embed"
	"io/fs"
	"strings"
)

//go:embed all:singbox_deploy
var singboxDeployFS embed.FS

// loadSingboxDeployBundleFiles returns a fresh map of relative paths (e.g. "install.sh",
// "lib/platform.sh", "scripts/05-configure-server.sh", "config/inbound-anytls.template.json")
// normalized to LF line endings so materialized flows and inline provisioning bundles share
// identical deterministic digests across Windows, macOS, and Linux hosts.
func loadSingboxDeployBundleFiles(prefix string) map[string][]byte {
	out := make(map[string][]byte, 18)
	cleanPrefix := strings.Trim(strings.ReplaceAll(prefix, "\\", "/"), "/")
	_ = fs.WalkDir(singboxDeployFS, "singbox_deploy", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		raw, rerr := singboxDeployFS.ReadFile(p)
		if rerr != nil {
			return nil
		}
		rel := strings.TrimPrefix(p, "singbox_deploy/")
		if cleanPrefix != "" {
			rel = cleanPrefix + "/" + rel
		}
		normalized := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
		out[rel] = normalized
		return nil
	})
	return out
}
