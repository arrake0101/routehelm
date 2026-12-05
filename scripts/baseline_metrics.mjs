#!/usr/bin/env node
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');

function parseArgs(argv) {
  const opts = { out: '', skipGoTests: false, skipFeTests: false, benchCount: 5 };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === '--out' && argv[i + 1]) {
      opts.out = argv[++i];
    } else if (a === '--bench-count' && argv[i + 1]) {
      opts.benchCount = Math.max(1, Number.parseInt(argv[++i], 10) || 5);
    } else if (a === '--skip-go-tests') {
      opts.skipGoTests = true;
    } else if (a === '--skip-fe-tests') {
      opts.skipFeTests = true;
    }
  }
  return opts;
}

function runCmd(cmd, args, cwd, extraEnv = {}) {
  const start = process.hrtime.bigint();
  const res = spawnSync(cmd, args, {
    cwd,
    env: { ...process.env, ...extraEnv },
    encoding: 'utf8',
    maxBuffer: 256 * 1024 * 1024,
    shell: process.platform === 'win32' && /\.(cmd|bat)$/i.test(cmd),
  });
  const durationMs = Number(process.hrtime.bigint() - start) / 1e6;
  return {
    status: res.status ?? 1,
    stdout: res.stdout || '',
    stderr: res.stderr || '',
    error: res.error ? String(res.error) : '',
    durationMs: Math.round(durationMs),
  };
}

function collectSourceFiles(dir, exts, out = []) {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name === 'node_modules' || entry.name === 'dist' || entry.name === '.git') continue;
      if (full.replace(/\\/g, '/').endsWith('frontend/bindings')) continue;
      collectSourceFiles(full, exts, out);
    } else if (exts.includes(path.extname(entry.name))) {
      const content = fs.readFileSync(full, 'utf8');
      const lines = content.length === 0 ? 0 : content.split(/\r?\n/).length;
      const rel = path.relative(repoRoot, full).replace(/\\/g, '/');
      out.push({ path: rel, lines, isTest: /(_test\.go|\.test\.tsx?)$/.test(rel) });
    }
  }
  return out;
}

function measureStructure() {
  const files = [
    ...collectSourceFiles(path.join(repoRoot, 'cmd'), ['.go']),
    ...collectSourceFiles(path.join(repoRoot, 'internal'), ['.go']),
    ...collectSourceFiles(path.join(repoRoot, 'frontend', 'src'), ['.ts', '.tsx']),
  ];
  files.sort((a, b) => b.lines - a.lines || a.path.localeCompare(b.path));
  const over1500All = files.filter((f) => f.lines > 1500);
  const over1500Prod = over1500All.filter((f) => !f.isTest);
  return {
    totalFiles: files.length,
    over1500AllCount: over1500All.length,
    over1500ProdCount: over1500Prod.length,
    top15All: files.slice(0, 15),
    top15Prod: files.filter((f) => !f.isTest).slice(0, 15),
  };
}

function measureGoTests() {
  const res = runCmd('go', ['test', '-race', '-count=1', '-json', './cmd/...', './internal/...'], repoRoot);
  const seen = new Map();
  let pkgPassed = 0;
  let pkgFailed = 0;
  for (const line of res.stdout.split(/\r?\n/)) {
    if (!line.trim().startsWith('{')) continue;
    let ev;
    try {
      ev = JSON.parse(line);
    } catch {
      continue;
    }
    if (ev.Test) {
      const key = `${ev.Package}::${ev.Test}`;
      if (ev.Action === 'pass' || ev.Action === 'fail' || ev.Action === 'skip') {
        seen.set(key, ev.Action);
      }
    } else if (ev.Action === 'pass') {
      pkgPassed += 1;
    } else if (ev.Action === 'fail') {
      pkgFailed += 1;
    }
  }
  let passed = 0;
  let failed = 0;
  let skipped = 0;
  for (const st of seen.values()) {
    if (st === 'pass') passed += 1;
    else if (st === 'fail') failed += 1;
    else if (st === 'skip') skipped += 1;
  }
  return {
    exitCode: res.status,
    durationMs: res.durationMs,
    packagesPassed: pkgPassed,
    packagesFailed: pkgFailed,
    totalTests: seen.size,
    passed,
    failed,
    skipped,
  };
}

function measureFrontendTests() {
  const tmpReport = path.join(os.tmpdir(), `routehelm-vitest-${Date.now()}.json`);
  const npxBin = process.platform === 'win32' ? 'npx.cmd' : 'npx';
  const res = runCmd(
    npxBin,
    ['vitest', 'run', '--reporter=json', `--outputFile=${tmpReport}`],
    path.join(repoRoot, 'frontend'),
  );
  let parsed = null;
  if (fs.existsSync(tmpReport)) {
    try {
      parsed = JSON.parse(fs.readFileSync(tmpReport, 'utf8'));
    } finally {
      fs.rmSync(tmpReport, { force: true });
    }
  }
  return {
    exitCode: res.status,
    durationMs: res.durationMs,
    totalFiles: parsed?.numTotalTestSuites ?? 0,
    passedFiles: parsed?.numPassedTestSuites ?? 0,
    totalTests: parsed?.numTotalTests ?? 0,
    passed: parsed?.numPassedTests ?? 0,
    failed: parsed?.numFailedTests ?? 0,
    skipped: (parsed?.numPendingTests ?? 0) + (parsed?.numTodoTests ?? 0),
  };
}

function dirStats(dir) {
  let totalBytes = 0;
  let maxJs = { file: '', bytes: 0, gzipBytes: 0 };
  function walk(cur) {
    if (!fs.existsSync(cur)) return;
    for (const entry of fs.readdirSync(cur, { withFileTypes: true })) {
      const full = path.join(cur, entry.name);
      if (entry.isDirectory()) {
        walk(full);
      } else {
        const buf = fs.readFileSync(full);
        totalBytes += buf.length;
        if (entry.name.endsWith('.js') && buf.length > maxJs.bytes) {
          maxJs = {
            file: path.relative(dir, full).replace(/\\/g, '/'),
            bytes: buf.length,
            gzipBytes: zlib.gzipSync(buf).length,
          };
        }
      }
    }
  }
  walk(dir);
  return { totalBytes, maxJs };
}

function measureBuilds() {
  const npmBin = process.platform === 'win32' ? 'npm.cmd' : 'npm';
  const viteRes = runCmd(npmBin, ['--prefix', 'frontend', 'run', 'build'], repoRoot);
  const distInfo = dirStats(path.join(repoRoot, 'frontend', 'dist'));

  const tmpBin = path.join(
    os.tmpdir(),
    `routehelm-bench-bin-${Date.now()}${process.platform === 'win32' ? '.exe' : ''}`,
  );
  const goRes = runCmd(
    'go',
    ['build', '-tags', 'production', '-trimpath', '-ldflags=-w -s', '-o', tmpBin, './cmd/routehelm'],
    repoRoot,
    { CGO_ENABLED: '0' },
  );
  let goBinaryBytes = 0;
  if (fs.existsSync(tmpBin)) {
    goBinaryBytes = fs.statSync(tmpBin).size;
    fs.rmSync(tmpBin, { force: true });
  }

  return {
    vite: {
      exitCode: viteRes.status,
      durationMs: viteRes.durationMs,
      distTotalBytes: distInfo.totalBytes,
      maxJsChunk: distInfo.maxJs,
    },
    goProd: {
      exitCode: goRes.status,
      durationMs: goRes.durationMs,
      binaryBytes: goBinaryBytes,
    },
  };
}

function median(values) {
  if (!values.length) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
}

function measureBenchmarks(benchCount) {
  const pkgs = ['./internal/vault', './internal/subscription', './internal/flow', './internal/agent'];
  const res = runCmd(
    'go',
    ['test', '-run=^$', '-bench=.', '-benchmem', `-count=${benchCount}`, ...pkgs],
    repoRoot,
  );
  const grouped = new Map();
  const re = /^(Benchmark\S+)\s+(\d+)\s+([\d.]+)\s+ns\/op(?:\s+([\d.]+)\s+B\/op)?(?:\s+([\d.]+)\s+allocs\/op)?/;
  for (const line of res.stdout.split(/\r?\n/)) {
    const m = line.match(re);
    if (!m) continue;
    const name = m[1];
    if (!grouped.has(name)) {
      grouped.set(name, { nsPerOp: [], bytesPerOp: [], allocsPerOp: [] });
    }
    const g = grouped.get(name);
    g.nsPerOp.push(Number.parseFloat(m[3]));
    if (m[4] !== undefined) g.bytesPerOp.push(Number.parseFloat(m[4]));
    if (m[5] !== undefined) g.allocsPerOp.push(Number.parseFloat(m[5]));
  }
  const summary = {};
  for (const [name, g] of grouped.entries()) {
    summary[name] = {
      runs: g.nsPerOp.length,
      nsPerOpMedian: Number(median(g.nsPerOp).toFixed(2)),
      nsPerOpMin: Math.min(...g.nsPerOp),
      nsPerOpMax: Math.max(...g.nsPerOp),
      bytesPerOpMedian: Number(median(g.bytesPerOp).toFixed(2)),
      allocsPerOpMedian: Number(median(g.allocsPerOp).toFixed(2)),
    };
  }
  return {
    exitCode: res.status,
    durationMs: res.durationMs,
    count: benchCount,
    benchmarks: summary,
  };
}

function gitHead() {
  const sha = runCmd('git', ['rev-parse', '--short', 'HEAD'], repoRoot).stdout.trim();
  const branch = runCmd('git', ['branch', '--show-current'], repoRoot).stdout.trim();
  return { branch, sha };
}

const opts = parseArgs(process.argv.slice(2));
const snapshot = {
  capturedAt: new Date().toISOString(),
  git: gitHead(),
  host: {
    platform: process.platform,
    arch: process.arch,
    cpus: os.cpus().length,
  },
  structure: measureStructure(),
  tests: {
    go: opts.skipGoTests ? null : measureGoTests(),
    frontend: opts.skipFeTests ? null : measureFrontendTests(),
  },
  builds: measureBuilds(),
  benchmarks: measureBenchmarks(opts.benchCount),
};

if (opts.out) {
  fs.mkdirSync(path.dirname(path.resolve(opts.out)), { recursive: true });
  fs.writeFileSync(path.resolve(opts.out), JSON.stringify(snapshot, null, 2) + '\n', 'utf8');
}

console.log(JSON.stringify(snapshot, null, 2));
if (
  (snapshot.tests.go && snapshot.tests.go.exitCode !== 0) ||
  (snapshot.tests.frontend && snapshot.tests.frontend.exitCode !== 0) ||
  snapshot.builds.vite.exitCode !== 0 ||
  snapshot.builds.goProd.exitCode !== 0 ||
  snapshot.benchmarks.exitCode !== 0
) {
  process.exit(1);
}
