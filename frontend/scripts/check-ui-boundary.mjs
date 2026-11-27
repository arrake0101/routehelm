import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const srcRoot = path.resolve(__dirname, '../src');

function walk(dir) {
  const results = [];
  if (!fs.existsSync(dir)) return results;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...walk(full));
    } else if (/\.(ts|tsx|js|jsx|mjs|cjs)$/.test(entry.name)) {
      results.push(full);
    }
  }
  return results;
}

const forbiddenRe = /(?:from\s+['"]@base-ui\/|import\(\s*['"]@base-ui\/|require\(\s*['"]@base-ui\/)/g;
const violations = [];

const restrictedTargets = [
  ...walk(path.join(srcRoot, 'features')),
  ...walk(path.join(srcRoot, 'lib')),
];
const appFile = path.join(srcRoot, 'App.tsx');
if (fs.existsSync(appFile)) {
  restrictedTargets.push(appFile);
}

for (const file of restrictedTargets) {
  const content = fs.readFileSync(file, 'utf8');
  if (forbiddenRe.test(content)) {
    violations.push(`Direct @base-ui/* import forbidden in ${path.relative(srcRoot, file)}`);
  }
}

const uiDir = path.join(srcRoot, 'components/ui');
const uiFiles = walk(uiDir).filter((f) => !f.includes('__tests__'));
if (uiFiles.length === 0) {
  violations.push('No UI wrapper files found under src/components/ui/');
}

if (violations.length > 0) {
  console.error('Route A UI Boundary Check FAILED:');
  for (const v of violations) {
    console.error('  -', v);
  }
  process.exit(1);
}

console.log(`Route A UI Boundary Check PASSED (${restrictedTargets.length} restricted files checked, ${uiFiles.length} ui wrappers verified).`);
