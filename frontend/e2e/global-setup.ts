import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..', '..');

export interface E2eEnvReadyPayload {
  ctrlUrl: string;
  ssh?: Record<string, unknown>;
  agentHttp?: Record<string, unknown>;
  release?: Record<string, unknown>;
  [key: string]: unknown;
}

function parseReadyLine(line: string): E2eEnvReadyPayload | null {
  const idx = line.indexOf('E2E_ENV_READY:');
  if (idx < 0) return null;
  const raw = line.slice(idx + 'E2E_ENV_READY:'.length).trim();
  if (!raw) return null;
  return JSON.parse(raw) as E2eEnvReadyPayload;
}

export default async function globalSetup(): Promise<() => Promise<void>> {
  // If parent Go test runner already injected RH_E2E_ENV_JSON, reuse it without spawning another e2eenv.
  if (process.env.RH_E2E_ENV_JSON) {
    const parsed = JSON.parse(process.env.RH_E2E_ENV_JSON) as E2eEnvReadyPayload;
    if (!parsed.ctrlUrl) {
      throw new Error('RH_E2E_ENV_JSON is set but missing ctrlUrl');
    }
    return async () => {};
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'rh-pw-e2eenv-'));
  const exeName = process.platform === 'win32' ? 'e2eenv.exe' : 'e2eenv';
  const exePath = path.join(tmpDir, exeName);
  const envFile = path.join(tmpDir, 'e2eenv.json');

  const e2eMain = path.join(REPO_ROOT, 'tests', 'e2e', 'cmd', 'e2eenv', 'main.go');
  if (!fs.existsSync(e2eMain)) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
    throw new Error(
      `tests/e2e/cmd/e2eenv/main.go not found at ${e2eMain}. Build/provide e2eenv before running Playwright tests.`,
    );
  }

  execFileSync('go', ['build', '-o', exePath, './tests/e2e/cmd/e2eenv'], {
    cwd: REPO_ROOT,
    stdio: 'inherit',
  });

  const child: ChildProcess = spawn(exePath, [], {
    cwd: REPO_ROOT,
    stdio: ['pipe', 'pipe', 'pipe'],
    env: {
      ...process.env,
      PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD: '1',
    },
  });

  const payload = await new Promise<E2eEnvReadyPayload>((resolve, reject) => {
    let stdoutBuf = '';
    let stderrBuf = '';
    const timer = setTimeout(() => {
      try {
        child.kill('SIGTERM');
      } catch {
        // ignore
      }
      reject(
        new Error(
          `Timed out waiting for E2E_ENV_READY from e2eenv.\nstdout:\n${stdoutBuf}\nstderr:\n${stderrBuf}`,
        ),
      );
    }, 30_000);

    child.stdout?.on('data', (chunk: Buffer) => {
      stdoutBuf += chunk.toString('utf8');
      const lines = stdoutBuf.split(/\r?\n/);
      for (const line of lines) {
        try {
          const parsed = parseReadyLine(line);
          if (parsed && parsed.ctrlUrl) {
            clearTimeout(timer);
            resolve(parsed);
            return;
          }
        } catch (err) {
          clearTimeout(timer);
          reject(err);
          return;
        }
      }
    });

    child.stderr?.on('data', (chunk: Buffer) => {
      stderrBuf += chunk.toString('utf8');
    });

    child.on('exit', (code, signal) => {
      clearTimeout(timer);
      reject(
        new Error(
          `e2eenv exited prematurely (code=${code}, signal=${signal}).\nstdout:\n${stdoutBuf}\nstderr:\n${stderrBuf}`,
        ),
      );
    });
  });

  fs.writeFileSync(envFile, JSON.stringify(payload, null, 2), 'utf8');
  process.env.RH_E2E_ENV_JSON = JSON.stringify(payload);
  process.env.RH_E2E_ENV_FILE = envFile;

  return async () => {
    try {
      try {
        child.stdin?.end();
      } catch {
        // ignore
      }
      if (child.pid) {
        if (process.platform === 'win32') {
          try {
            execFileSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], {
              stdio: 'ignore',
            });
          } catch {
            child.kill('SIGTERM');
          }
        } else {
          child.kill('SIGTERM');
        }
      }
    } finally {
      try {
        fs.rmSync(tmpDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
      } catch {
        // ignore transient Windows file lock on teardown
      }
    }
  };
}
