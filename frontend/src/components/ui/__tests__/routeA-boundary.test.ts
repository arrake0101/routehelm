import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

function walkFiles(dir: string): string[] {
  const out: string[] = [];
  if (!fs.existsSync(dir)) return out;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      out.push(...walkFiles(full));
    } else if (/\.(ts|tsx|js|jsx)$/.test(ent.name)) {
      out.push(full);
    }
  }
  return out;
}

describe('Route A UI Boundary Enforcement', () => {
  it('forbids direct @base-ui/* imports in features/**, lib/**, and App.tsx', () => {
    const srcRoot = path.resolve(__dirname, '../../..');
    const targets = [
      ...walkFiles(path.join(srcRoot, 'features')),
      ...walkFiles(path.join(srcRoot, 'lib')),
      path.join(srcRoot, 'App.tsx'),
    ];
    expect(targets.length).toBeGreaterThan(5);

    const directImportRe = /(?:from\s+['"]@base-ui\/|import\(\s*['"]@base-ui\/|require\(\s*['"]@base-ui\/)/;
    for (const file of targets) {
      const content = fs.readFileSync(file, 'utf8');
      expect(content, `Forbidden @base-ui/* import in ${file}`).not.toMatch(directImportRe);
    }
  });
});
