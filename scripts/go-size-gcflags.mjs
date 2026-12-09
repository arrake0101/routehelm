#!/usr/bin/env node
// Single source of truth for selective Go `-gcflags=<pkg>=-l` flags on cold packages
// in production/release builds (used by .github/workflows/release.yml and Taskfile.yml build:prod).
//
// Policy:
// - NEVER emit global `all=-l`.
// - Exclude hot/data-plane/crypto/compression/benchmarked packages:
//   - crypto/..., golang.org/x/crypto/...
//   - compress/..., github.com/ulikunitz/xz/...
//   - routehelm/internal/vault (scrubbing hot path)
//   - routehelm/internal/subscription (parser/compiler hot path)
//   - routehelm/internal/flow, gopkg.in/yaml.v3 (flow parser & risk eval)
//   - routehelm/internal/agent (benchmarked: -l regressed ToolDefinitions +25% & SanitizeToolCallArgs +10%)
//   - routehelm/internal/proxy, routehelm/internal/proxyservice (proxy data path)
//   - routehelm/internal/ssh, github.com/pkg/sftp (SSH/SFTP data path)
//   - hot stdlib (runtime, reflect, strings, bytes, strconv, sync, encoding/json, regexp)

const COLD_PACKAGES = [
  'github.com/wailsapp/wails/v3/...',
  'github.com/go-ole/go-ole/...',
  'github.com/coder/websocket/...',
  'routehelm/cmd/routehelm',
  'routehelm/internal/app',
  'routehelm/internal/probe',
  'routehelm/internal/probe/cfsmassets',
  'routehelm/internal/store',
  'routehelm/internal/config',
  'routehelm/internal/updater',
  'routehelm/internal/i18n',
  'routehelm/internal/netsec',
  'net/http/...',
  'database/sql',
  'encoding/xml',
  'mime/multipart',
];

const args = new Set(process.argv.slice(2));
const flags = COLD_PACKAGES.map((pkg) => `-gcflags=${pkg}=-l`);

if (args.has('--inline')) {
  process.stdout.write(flags.join(' ') + '\n');
} else {
  process.stdout.write(flags.join('\n') + '\n');
}
