#!/usr/bin/env node
/**
 * RouteHelm Reusable Visual Audit & Geometric Verification Pipeline (F_VISUAL_AUDIT_PIPELINE)
 *
 * Usage:
 *   node scripts/visual-audit.mjs --verify [--out <dir>] [--bin <path>]
 *
 * Rules:
 * - Zero extra global dependencies (resolves Playwright from frontend/ or frontend/e2e/).
 * - NEVER touches W:\project\routehelm\data\; always uses an isolated temp ROUTEHELM_HOME.
 * - Spins up an isolated ephemeral mock Magpie LLM server so Agent chat/history shows real
 *   Markdown, code blocks, and tool traces without external network access.
 * - Captures 12 standardized 1280x800 Light & Dark screenshots and writes report.json.
 */

import { spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..');

function parseArgs(argv) {
  const opts = {
    verify: false,
    outDir: path.join(REPO_ROOT, '.visual-audit'),
    binPath: path.join(REPO_ROOT, 'bin', process.platform === 'win32' ? 'routehelm.exe' : 'routehelm'),
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--verify') {
      opts.verify = true;
    } else if (a === '--out' && argv[i + 1]) {
      opts.outDir = path.resolve(argv[++i]);
    } else if (a === '--bin' && argv[i + 1]) {
      opts.binPath = path.resolve(argv[++i]);
    }
  }
  return opts;
}

function loadPlaywright() {
  const candidateBases = [
    path.join(REPO_ROOT, 'frontend', 'package.json'),
    path.join(REPO_ROOT, 'frontend', 'e2e', 'package.json'),
  ];
  for (const base of candidateBases) {
    if (!fs.existsSync(base)) continue;
    const req = createRequire(base);
    for (const pkg of ['playwright', 'playwright-core', '@playwright/test']) {
      try {
        const mod = req(pkg);
        if (mod && mod.chromium) return mod;
      } catch {
        // try next candidate
      }
    }
  }
  throw new Error(
    'Unable to resolve playwright or playwright-core from frontend/node_modules or frontend/e2e/node_modules',
  );
}

function resolveChromiumExecutable() {
  if (process.env.PW_CHROMIUM_PATH && fs.existsSync(process.env.PW_CHROMIUM_PATH)) {
    return process.env.PW_CHROMIUM_PATH;
  }
  const localAppData = process.env.LOCALAPPDATA || '';
  const candidates = [
    path.join(localAppData, 'ms-playwright', 'chromium-1255', 'chrome-win64', 'chrome.exe'),
    path.join(
      localAppData,
      'ms-playwright',
      'chromium_headless_shell-1255',
      'chrome-headless-shell-win64',
      'chrome-headless-shell.exe',
    ),
  ];
  // Also auto-scan ms-playwright for any installed chromium version
  const pwCacheDir = path.join(localAppData, 'ms-playwright');
  if (localAppData && fs.existsSync(pwCacheDir)) {
    for (const entry of fs.readdirSync(pwCacheDir)) {
      if (entry.startsWith('chromium-')) {
        candidates.push(path.join(pwCacheDir, entry, 'chrome-win64', 'chrome.exe'));
      }
      if (entry.startsWith('chromium_headless_shell-')) {
        candidates.push(
          path.join(pwCacheDir, entry, 'chrome-headless-shell-win64', 'chrome-headless-shell.exe'),
        );
      }
    }
  }
  for (const candidate of candidates) {
    if (candidate && fs.existsSync(candidate)) {
      return candidate;
    }
  }
  return undefined;
}

function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      const port = typeof addr === 'object' && addr ? addr.port : 0;
      srv.close(() => resolve(port));
    });
  });
}

function startMockMagpieServer() {
  return new Promise((resolve, reject) => {
    const server = http.createServer((req, res) => {
      const chunks = [];
      req.on('data', (c) => chunks.push(c));
      req.on('end', () => {
        const bodyRaw = Buffer.concat(chunks).toString('utf8');
        if (req.url && req.url.includes('/models')) {
          res.writeHead(200, { 'Content-Type': 'application/json' });
          res.end(
            JSON.stringify({
              object: 'list',
              data: [
                { id: 'magpie/qwen3-32b', object: 'model' },
                { id: 'magpie/deepseek-v3', object: 'model' },
              ],
            }),
          );
          return;
        }

        if (req.url && req.url.includes('/chat/completions')) {
          let parsed = {};
          try {
            parsed = JSON.parse(bodyRaw || '{}');
          } catch {
            parsed = {};
          }
          const msgs = Array.isArray(parsed.messages) ? parsed.messages : [];
          const hasToolResult = msgs.some((m) => m.role === 'tool');

          res.writeHead(200, {
            'Content-Type': 'text/event-stream',
            'Cache-Control': 'no-cache',
            Connection: 'keep-alive',
          });

          const sendDelta = (delta, finishReason = null) => {
            const payload = {
              id: 'chatcmpl-audit',
              object: 'chat.completion.chunk',
              model: parsed.model || 'magpie/qwen3-32b',
              choices: [{ index: 0, delta, finish_reason: finishReason }],
            };
            res.write(`data: ${JSON.stringify(payload)}\n\n`);
          };

          if (!hasToolResult) {
            sendDelta({
              role: 'assistant',
              reasoning_content: 'Reading host facts and checking DoH resolver health...',
            });
            sendDelta({
              tool_calls: [
                {
                  index: 0,
                  id: 'tc_audit_facts_1',
                  type: 'function',
                  function: {
                    name: 'vps_facts_read',
                    arguments: JSON.stringify({ hostId: 'jp-tokyo-01' }),
                  },
                },
              ],
            });
            sendDelta({}, 'tool_calls');
          } else {
            const mdReply = [
              '### 巡检与 DoH 排查结论',
              '',
              '已完成 **JP-Tokyo-01** 只读画像与延迟核验：',
              '- 当前直连延迟正常，未触发写盘变更（零写入状态保持）',
              '- 建议备用 DNS 切换至 `https://1.1.1.1/dns-query` 避免晚高峰丢包',
              '',
              '| 指标 | 当前值 | 门控阈值 |',
              '| --- | --- | --- |',
              '| Direct RTT | 38ms | <= 120ms |',
              '| Fraud Score | 12/100 | <= 45 |',
              '',
              '```bash',
              'sing-box check -c /etc/sing-box/config.json',
              'systemctl reload sing-box',
              '```',
            ].join('\n');
            sendDelta({ role: 'assistant', content: mdReply });
            sendDelta({}, 'stop');
          }
          res.write('data: [DONE]\n\n');
          res.end();
          return;
        }

        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: 'not found' }));
      });
    });

    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address();
      const port = typeof addr === 'object' && addr ? addr.port : 0;
      resolve({
        url: `http://127.0.0.1:${port}/v1`,
        close: () => new Promise((r) => server.close(() => r())),
      });
    });
  });
}

async function waitForHealth(baseUrl, timeoutMs = 20_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseUrl}/api/health`);
      if (res.ok) return;
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`Timed out waiting for RouteHelm headless server at ${baseUrl}`);
}

const bridgeTokenCache = new Map();

async function getBridgeToken(baseUrl) {
  if (bridgeTokenCache.has(baseUrl)) return bridgeTokenCache.get(baseUrl);
  const res = await fetch(`${baseUrl}/`);
  if (!res.ok) return '';
  const html = await res.text();
  const match = html.match(/<meta\s+name="rh-bridge-token"\s+content="([^"]+)"/i);
  const tok = match ? match[1] : '';
  if (tok) bridgeTokenCache.set(baseUrl, tok);
  return tok;
}

async function rpc(baseUrl, method, payload = {}) {
  const token = await getBridgeToken(baseUrl);
  const headers = { 'Content-Type': 'application/json' };
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(`${baseUrl}/api/rpc/${method}`, {
    method: 'POST',
    headers,
    body: JSON.stringify(payload),
  });
  const json = await res.json();
  if (!res.ok || json.error) {
    throw new Error(`RPC ${method} failed (${res.status}): ${JSON.stringify(json.error || json)}`);
  }
  return json.result;
}

async function seedDemoData(baseUrl) {
  // 1. Seed 4 realistic VPS hosts (skipProbe: true so audit runs fast and offline-safe)
  const hosts = [
    {
      id: 'jp-tokyo-01',
      name: 'JP-Tokyo-01',
      host: '103.82.14.91',
      port: 22,
      username: 'root',
      authKind: 'ssh_password',
      secret: 'DemoOnlyPass!2026',
      role: 'direct',
      tags: ['直连', '东京'],
      provider: 'Vultr',
      region: 'Tokyo',
      expireDate: '2027-06-15',
      monthlyBwGb: 2000,
      networkMode: 'public_ip',
      skipProbe: true,
    },
    {
      id: 'sg-bgp-02',
      name: 'SG-BGP-02',
      host: '45.76.188.24',
      port: 22,
      username: 'ubuntu',
      authKind: 'ssh_password',
      secret: 'DemoOnlyPass!2026',
      role: 'landing',
      tags: ['落地', '新加坡'],
      provider: 'Bandwagon',
      region: 'Singapore',
      expireDate: '2027-03-01',
      monthlyBwGb: 1000,
      networkMode: 'public_ip',
      skipProbe: true,
    },
    {
      id: 'hk-cn2-relay',
      name: 'HK-CN2-Relay',
      host: '154.17.22.108',
      port: 2222,
      username: 'root',
      authKind: 'ssh_password',
      secret: 'DemoOnlyPass!2026',
      role: 'relay',
      tags: ['中转', '香港'],
      provider: 'DMIT',
      region: 'Hong Kong',
      expireDate: '2026-12-30',
      monthlyBwGb: 1500,
      networkMode: 'public_ip',
      skipProbe: true,
    },
    {
      id: 'de-fra-back',
      name: 'DE-FRA-Back',
      host: '138.201.94.12',
      port: 22,
      username: 'root',
      authKind: 'ssh_password',
      secret: 'DemoOnlyPass!2026',
      role: 'general',
      tags: ['通用运维', '法兰克福'],
      provider: 'Hetzner',
      region: 'Frankfurt',
      expireDate: '2027-09-20',
      monthlyBwGb: 20000,
      networkMode: 'public_ip',
      skipProbe: true,
    },
  ];

  for (const h of hosts) {
    await rpc(baseUrl, 'HostService.AddHost', h);
  }

  // Confirm isolated DataDir so first-launch confirmation modal does not obscure audit screenshots
  await rpc(baseUrl, 'SettingsService.ConfirmDataDir', { targetDir: '' }).catch(() => {});

  // 2. Materialize Wave 29 Official Flow v2 Template (linear 5-step onboarding: 01-inspect -> 05-install-probe)
  const createdFlow = await rpc(baseUrl, 'FlowService.CreateFlow', {
    templateId: 'vps-5step-onboarding',
    slug: 'vps-5step-onboarding',
    name: '新主机五步上线与隔离快测',
    overwrite: true,
  });
  const flowSlug = createdFlow?.detail?.slug || 'vps-5step-onboarding';
  await rpc(baseUrl, 'FlowService.UpdateBinding', {
    slug: flowSlug,
    mode: 'static',
    hostIds: ['jp-tokyo-01', 'sg-bgp-02'],
  });

  // 3. Seed realistic Agent sessions (active chat with Markdown + tool trace, plus 3 history categories)
  await rpc(baseUrl, 'AgentService.CreateSession', {
    title: '每小时在役日志巡检 · JP-Tokyo-01',
    category: 'cron_report',
    hostIds: ['jp-tokyo-01'],
    unread: true,
  });
  await rpc(baseUrl, 'AgentService.CreateSession', {
    title: 'SG-BGP-02 sing-box 内存波动诊断',
    category: 'auto_diag',
    hostIds: ['sg-bgp-02'],
  });
  await rpc(baseUrl, 'AgentService.CreateSession', {
    title: '全量 BBR 与防火墙分批加固',
    category: 'multihost',
    hostIds: ['jp-tokyo-01', 'sg-bgp-02', 'hk-cn2-relay'],
  });

  // Trigger a real tool-call + Markdown reply session via mock Magpie
  const sendAck = await rpc(baseUrl, 'AgentService.SendMessage', {
    prompt: '排查 JP-Tokyo-01 的 DoH 超时与直连延迟状态，并给出重载建议',
    hostIds: ['jp-tokyo-01'],
    contextRefs: [
      { type: 'host', id: 'host:jp-tokyo-01', label: 'JP-Tokyo-01', hostId: 'jp-tokyo-01' },
    ],
    providerId: 'magpie-local',
    modelId: 'magpie/qwen3-32b',
  });

  // Poll until assistant message settles
  const waitEnd = Date.now() + 10_000;
  while (Date.now() < waitEnd) {
    const detail = await rpc(baseUrl, 'AgentService.GetSession', { sessionId: sendAck.sessionId });
    const hasAssistantText = (detail.messages || []).some(
      (m) => m.role === 'assistant' && (m.plainText || '').includes('sing-box'),
    );
    if (hasAssistantText) break;
    await new Promise((r) => setTimeout(r, 150));
  }

  return {
    flowSlug,
    primarySessionId: sendAck.sessionId,
  };
}

async function inspectScreen(page, label, { expect100vh = true, expectComposer = false, checkAppearanceSelects = false } = {}) {
  const metrics = await page.evaluate(
    ({ checkAppearanceSelects }) => {
      const CJK_RE =
        /[\u4E00-\u9FFF\u3400-\u4DBF\uF900-\uFAFF\u3040-\u309F\u30A0-\u30FF\uAC00-\uD7AF]/g;

      const isVisible = (el) => {
        if (!el) return false;
        const st = window.getComputedStyle(el);
        if (st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0') return false;
        const r = el.getBoundingClientRect();
        return r.width > 0.5 && r.height > 0.5;
      };

      const docEl = document.documentElement;
      const horizontalOverflow = docEl.scrollWidth > docEl.clientWidth + 1;
      const docScrollHeight = docEl.scrollHeight;
      const innerHeight = window.innerHeight;

      const logBar = document.querySelector('[data-testid="live-log-bar"]');
      const logRect = logBar ? logBar.getBoundingClientRect() : null;

      const drawer = document.querySelector('[data-testid="agent-drawer"]');
      const drawerVisible = isVisible(drawer);
      const composer = document.querySelector('[data-testid="agent-composer"]');
      const composerVisible = isVisible(composer);
      const composerRect = composerVisible && composer ? composer.getBoundingClientRect() : null;

      // Check CJK inside any monospace element
      const cjkMonoViolations = [];
      for (const el of Array.from(document.querySelectorAll('*'))) {
        if (!isVisible(el)) continue;
        const tag = el.tagName;
        if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'TEXTAREA' || tag === 'INPUT') continue;
        const cs = window.getComputedStyle(el);
        const ff = (cs.fontFamily || '').toLowerCase();
        const isMono =
          tag === 'CODE' ||
          tag === 'PRE' ||
          tag === 'KBD' ||
          el.classList.contains('mono') ||
          el.classList.contains('rh-term') ||
          ff.includes('jetbrains mono') ||
          ff.includes('cascadia code') ||
          ff.includes('monospace');
        if (!isMono) continue;
        for (const child of Array.from(el.childNodes)) {
          if (child.nodeType !== Node.TEXT_NODE) continue;
          const hits = (child.textContent || '').match(CJK_RE);
          if (hits && hits.length > 0) {
            cjkMonoViolations.push({
              selector:
                el.getAttribute('data-testid') ||
                `${tag}.${Array.from(el.classList).join('.')}`,
              sample: hits.join('').slice(0, 20),
            });
          }
        }
      }

      // Check bounding box intersection among Appearance mode / density / radius SelectTriggers
      const selectIntersections = [];
      if (checkAppearanceSelects) {
        const ids = [
          'appearance-mode-select',
          'appearance-density-select',
          'appearance-radius-select',
        ];
        const rects = ids
          .map((id) => {
            const el = document.querySelector(`[data-testid="${id}"]`);
            return el ? { id, r: el.getBoundingClientRect() } : null;
          })
          .filter(Boolean);
        for (let i = 0; i < rects.length; i++) {
          for (let j = i + 1; j < rects.length; j++) {
            const a = rects[i].r;
            const b = rects[j].r;
            const xOverlap = Math.min(a.right, b.right) - Math.max(a.left, b.left);
            const yOverlap = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
            if (xOverlap > 0.5 && yOverlap > 0.5) {
              selectIntersections.push(
                `${rects[i].id} overlaps ${rects[j].id} by ${xOverlap.toFixed(1)}x${yOverlap.toFixed(1)}px`,
              );
            }
          }
        }
      }

      return {
        horizontalOverflow,
        docScrollWidth: docEl.scrollWidth,
        docClientWidth: docEl.clientWidth,
        docScrollHeight,
        innerHeight,
        logRect: logRect
          ? { top: logRect.top, bottom: logRect.bottom, height: logRect.height }
          : null,
        drawerVisible,
        composerVisible,
        composerRect: composerRect
          ? { top: composerRect.top, bottom: composerRect.bottom, height: composerRect.height }
          : null,
        cjkMonoViolations,
        selectIntersections,
      };
    },
    { checkAppearanceSelects },
  );

  const violations = [];
  if (metrics.horizontalOverflow) {
    violations.push(
      `horizontal overflow: scrollWidth=${metrics.docScrollWidth} > clientWidth=${metrics.docClientWidth}`,
    );
  }
  if (expect100vh && metrics.docScrollHeight > metrics.innerHeight + 2) {
    violations.push(
      `100vh lock violated: scrollHeight=${metrics.docScrollHeight} > innerHeight+2=${metrics.innerHeight + 2}`,
    );
  }
  if (!metrics.logRect || metrics.logRect.bottom > 801 || metrics.logRect.top < 0) {
    violations.push(
      `live-log-bar outside viewport: ${JSON.stringify(metrics.logRect)}`,
    );
  }
  if (expectComposer && (!metrics.composerRect || metrics.composerRect.bottom > 801 || metrics.composerRect.top < 0)) {
    violations.push(
      `agent-composer outside viewport: ${JSON.stringify(metrics.composerRect)}`,
    );
  }
  if (metrics.cjkMonoViolations.length > 0) {
    violations.push(`CJK in mono: ${JSON.stringify(metrics.cjkMonoViolations)}`);
  }
  if (metrics.selectIntersections.length > 0) {
    violations.push(`Appearance select overlap: ${metrics.selectIntersections.join('; ')}`);
  }

  return { label, ...metrics, violations };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (!fs.existsSync(opts.binPath)) {
    throw new Error(`RouteHelm binary not found at ${opts.binPath}. Build first with: wails3 task build`);
  }

  fs.mkdirSync(opts.outDir, { recursive: true });
  const tempHome = fs.mkdtempSync(path.join(os.tmpdir(), 'routehelm-visual-audit-'));
  const port = await getFreePort();
  const baseUrl = `http://127.0.0.1:${port}`;
  const mockMagpie = await startMockMagpieServer();

  let child = null;
  let browser = null;
  const checks = [];
  const customViolations = [];

  try {
    child = spawn(
      opts.binPath,
      ['--headless', '--listen', `127.0.0.1:${port}`, '--home-dir', tempHome],
      {
        env: {
          ...process.env,
          ROUTEHELM_HOME: tempHome,
          ROUTEHELM_MAGPIE_URL: mockMagpie.url,
        },
        stdio: ['ignore', 'pipe', 'pipe'],
      },
    );

    await waitForHealth(baseUrl);
    const seeded = await seedDemoData(baseUrl);

    const pw = loadPlaywright();
    const executablePath = resolveChromiumExecutable();
    browser = await pw.chromium.launch({
      headless: true,
      ...(executablePath ? { executablePath } : {}),
      args: ['--disable-gpu', '--no-sandbox'],
    });

    const context = await browser.newContext({
      viewport: { width: 1280, height: 800 },
      deviceScaleFactor: 1,
    });
    const page = await context.newPage();

    const snap = async (filename, inspectOpts = {}) => {
      await page.waitForTimeout(220);
      const res = await inspectScreen(page, filename, inspectOpts);
      checks.push(res);
      await page.screenshot({ path: path.join(opts.outDir, filename), fullPage: false });
      return res;
    };

    // Load app
    await page.goto(baseUrl, { waitUntil: 'networkidle' });
    await page.getByTestId('host-workbench').waitFor({ state: 'visible' });

    // Open Agent drawer & select our seeded rich Markdown/tool-trace session
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-drawer').waitFor({ state: 'visible' });
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId(`agent-history-card-${seeded.primarySessionId}`).locator('button').first().click();
    await page.getByTestId('agent-markdown-body').waitFor({ state: 'visible', timeout: 10_000 });

    // 01: Light Hosts + Agent
    await snap('01-light-hosts-agent.png', { expect100vh: true, expectComposer: true });

    // 02: Light Agent Capabilities Modal (in-place, host-workbench MUST stay visible!)
    await page.getByTestId('agent-composer-caps-btn').click();
    await page.getByTestId('agent-capabilities-modal').waitFor({ state: 'visible' });
    const hostStillVisibleLight = await page.getByTestId('host-workbench').isVisible();
    if (!hostStillVisibleLight) {
      customViolations.push('02-light-agent-capabilities-modal.png: host-workbench disappeared after clicking capabilities button');
    }
    await snap('02-light-agent-capabilities-modal.png', { expect100vh: true, expectComposer: true });
    await page.keyboard.press('Escape');
    await page.getByTestId('agent-capabilities-modal').waitFor({ state: 'hidden' });

    // 03: Light Agent Model Picker (grouped Ready vs Catalog)
    await page.getByTestId('agent-model-picker-trigger').click();
    await page.getByTestId('agent-model-picker-popover').waitFor({ state: 'visible' });
    await snap('03-light-agent-model-picker.png', { expect100vh: true, expectComposer: true });
    await page.keyboard.press('Escape');

    // 04: Light Agent @ Mention Popover
    const composerInput = page.getByTestId('agent-composer-textarea');
    await composerInput.click();
    await composerInput.fill('请帮我检查 @');
    await page.getByTestId('agent-mention-popover').waitFor({ state: 'visible' });
    await snap('04-light-agent-mention-popover.png', { expect100vh: true, expectComposer: true });
    await composerInput.fill('');
    await page.keyboard.press('Escape');

    // 05: Light Agent History
    await page.getByTestId('agent-history-toggle-btn').click();
    await page.getByTestId('agent-history-view').waitFor({ state: 'visible' });
    await snap('05-light-agent-history.png', { expect100vh: true, expectComposer: false });
    await page.getByTestId('agent-history-back-btn').click();
    await page.getByTestId('agent-close-btn').click();

    // 06 & 07: Light Flow v2 Minimalist Workspace + On-Demand Right Step Inspector (Wave 29)
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('flow-workspace').waitFor({ state: 'visible' });
    await page.getByTestId('flow-sidebar').waitFor({ state: 'visible' });
    await page.getByTestId('flow-hosts-bar').waitFor({ state: 'visible' });
    await page.getByTestId('flow-policy-select').waitFor({ state: 'visible' });
    const seededItem = page.getByTestId(`flow-sidebar-item-${seeded.flowSlug}`);
    if (await seededItem.isVisible().catch(() => false)) {
      await seededItem.click();
    }
    await page.locator('[data-testid^="flow-step-row-"]').first().waitFor({ state: 'visible' });
    for (const stepId of ['01-inspect', '02-ip-quality', '03-deploy-singbox', '04-speedtest', '05-install-probe']) {
      const visible = await page.getByTestId(`flow-step-row-${stepId}`).isVisible().catch(() => false);
      if (!visible) {
        customViolations.push(`07-light-workflow-hub.png: Wave 29 5-step flow missing row flow-step-row-${stepId}`);
      }
    }
    const strayOutlineLight = await page.getByTestId('runbook-outline').count();
    if (strayOutlineLight > 0) {
      customViolations.push('07-light-workflow-hub.png: removed legacy runbook-outline rail still rendered');
    }
    const strayTopologyBtn = await page.getByTestId('wf-topology-btn').count();
    if (strayTopologyBtn > 0) {
      customViolations.push('07-light-workflow-hub.png: removed legacy wf-topology-btn still rendered');
    }
    await snap('07-light-workflow-hub.png', { expect100vh: true, expectComposer: false });

    // Open inline Runbook Step Sheet on first step row to verify Wave 34 sheet layout at 1280x800
    const firstStepRow = page.locator('[data-testid^="flow-step-row-"]').first();
    await firstStepRow.click();
    const firstStepSheet = page.locator('[data-testid^="flow-step-sheet-"]').first();
    await firstStepSheet.waitFor({ state: 'visible' });
    await snap('06-light-workflow-canvas.png', { expect100vh: true, expectComposer: false });
    await firstStepRow.click();
    await firstStepSheet.waitFor({ state: 'hidden' });

    // 08 & 09: Light Settings Appearance & Agent (with Agent drawer open to stress-test width!)
    await page.getByTestId('rail-settings').click();
    await page.getByTestId('appearance-tab').waitFor({ state: 'visible' });
    await page.keyboard.press('Control+j');
    await page.getByTestId('agent-drawer').waitFor({ state: 'visible' });
    await snap('08-light-settings-appearance.png', {
      expect100vh: true,
      expectComposer: true,
      checkAppearanceSelects: true,
    });

    await page.getByTestId('settings-nav-agent').click();
    await page.getByTestId('agent-settings-tab').waitFor({ state: 'visible' });
    await snap('09-light-settings-agent.png', { expect100vh: true, expectComposer: true });

    // Switch to Dark Theme (obsidian-charcoal-v2)
    await page.getByTestId('titlebar-theme').click();
    await page.waitForFunction(() => document.documentElement.getAttribute('data-theme') === 'dark');

    // 10: Dark Hosts + Agent
    await page.getByTestId('rail-hosts').click();
    await page.getByTestId('host-workbench').waitFor({ state: 'visible' });
    await snap('10-dark-hosts-agent.png', { expect100vh: true, expectComposer: true });

    // 12: Dark Agent Capabilities Modal (in-place on host-workbench)
    await page.getByTestId('agent-composer-caps-btn').click();
    await page.getByTestId('agent-capabilities-modal').waitFor({ state: 'visible' });
    const hostStillVisibleDark = await page.getByTestId('host-workbench').isVisible();
    if (!hostStillVisibleDark) {
      customViolations.push('12-dark-agent-capabilities-modal.png: host-workbench disappeared after clicking capabilities button');
    }
    await snap('12-dark-agent-capabilities-modal.png', { expect100vh: true, expectComposer: true });
    await page.keyboard.press('Escape');
    await page.getByTestId('agent-capabilities-modal').waitFor({ state: 'hidden' });

    // 11: Dark Flow v2 Minimalist Workspace (Wave 29)
    await page.getByTestId('agent-close-btn').click();
    await page.getByTestId('rail-workflows').click();
    await page.getByTestId('flow-workspace').waitFor({ state: 'visible' });
    await page.getByTestId('flow-hosts-bar').waitFor({ state: 'visible' });
    await page.locator('[data-testid^="flow-step-row-"]').first().waitFor({ state: 'visible' });
    await snap('11-dark-workflow-canvas.png', { expect100vh: true, expectComposer: false });

    const allViolations = [
      ...customViolations,
      ...checks.flatMap((c) => c.violations.map((v) => `${c.label}: ${v}`)),
    ];

    const report = {
      generatedAt: new Date().toISOString(),
      viewport: { width: 1280, height: 800 },
      outDir: opts.outDir,
      passed: allViolations.length === 0,
      violationCount: allViolations.length,
      violations: allViolations,
      screens: checks,
    };
    fs.writeFileSync(path.join(opts.outDir, 'report.json'), JSON.stringify(report, null, 2), 'utf8');

    console.log(
      `Visual Audit captured ${checks.length} screenshots into ${opts.outDir} (${allViolations.length} violations).`,
    );
    if (allViolations.length > 0) {
      for (const v of allViolations) {
        console.error('  [VIOLATION]', v);
      }
      if (opts.verify) {
        process.exitCode = 1;
      }
    }
  } finally {
    if (browser) {
      await browser.close().catch(() => {});
    }
    if (child && !child.killed) {
      child.kill();
      await new Promise((r) => setTimeout(r, 300));
    }
    await mockMagpie.close().catch(() => {});
    fs.rmSync(tempHome, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error('Visual Audit FAILED:', err);
  process.exit(1);
});
