import ts from 'typescript';

/**
 * Build-time locale key-table deduplication & static AST extraction helpers.
 * Imported only by Vite build config and unit tests (never bundled into app runtime).
 */
function unwrapTsExpr(expr: ts.Expression): ts.Expression {
  let cur = expr;
  while (
    ts.isParenthesizedExpression(cur) ||
    ts.isAsExpression(cur) ||
    ts.isSatisfiesExpression(cur)
  ) {
    cur = cur.expression;
  }
  return cur;
}

function evalStaticTsString(expr: ts.Expression): string | null {
  const unwrapped = unwrapTsExpr(expr);
  if (ts.isStringLiteral(unwrapped) || ts.isNoSubstitutionTemplateLiteral(unwrapped)) {
    return unwrapped.text;
  }
  if (
    ts.isBinaryExpression(unwrapped) &&
    unwrapped.operatorToken.kind === ts.SyntaxKind.PlusToken
  ) {
    const left = evalStaticTsString(unwrapped.left);
    const right = evalStaticTsString(unwrapped.right);
    if (left === null || right === null) return null;
    return left + right;
  }
  return null;
}

export function extractLocaleDictFromSource(
  src: string,
  fileName = 'locale.ts',
): Record<string, string> | null {
  const sf = ts.createSourceFile(fileName, src, ts.ScriptTarget.Latest, false, ts.ScriptKind.TS);
  let objExpr: ts.ObjectLiteralExpression | null = null;

  for (const stmt of sf.statements) {
    if (ts.isVariableStatement(stmt)) {
      const isExported = Boolean(
        stmt.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword),
      );
      if (!isExported) continue;
      for (const decl of stmt.declarationList.declarations) {
        if (!decl.initializer) continue;
        const init = unwrapTsExpr(decl.initializer);
        if (ts.isObjectLiteralExpression(init)) {
          objExpr = init;
          break;
        }
      }
      if (objExpr) break;
    } else if (ts.isExportAssignment(stmt) && !stmt.isExportEquals) {
      const init = unwrapTsExpr(stmt.expression);
      if (ts.isObjectLiteralExpression(init)) {
        objExpr = init;
        break;
      }
    }
  }

  if (!objExpr) return null;
  const out: Record<string, string> = Object.create(null) as Record<string, string>;
  for (const prop of objExpr.properties) {
    if (!ts.isPropertyAssignment(prop)) return null;
    let key: string | null = null;
    if (
      ts.isStringLiteral(prop.name) ||
      ts.isNoSubstitutionTemplateLiteral(prop.name) ||
      ts.isIdentifier(prop.name) ||
      ts.isNumericLiteral(prop.name)
    ) {
      key = prop.name.text;
    }
    if (key === null) return null;
    const val = evalStaticTsString(prop.initializer);
    if (val === null) return null;
    out[key] = val;
  }
  return out;
}

export function buildDeduplicatedLocaleModules(
  zh: Record<string, string>,
  en: Record<string, string>,
): { zhCode: string; enCode: string } | null {
  const keys = Object.keys(zh).sort();
  const enKeys = Object.keys(en).sort();
  if (keys.length === 0 || keys.length !== enKeys.length) return null;
  for (let i = 0; i < keys.length; i++) {
    if (keys[i] !== enKeys[i]) return null;
    if (keys[i].includes('\n') || keys[i].includes(' ')) return null;
  }

  let prev = '';
  const deltaLines: string[] = new Array(keys.length);
  const zhVals: string[] = new Array(keys.length);
  const enVals: Array<string | 0> = new Array(keys.length);
  for (let i = 0; i < keys.length; i++) {
    const k = keys[i];
    let p = 0;
    const max = Math.min(prev.length, k.length);
    while (p < max && prev.charCodeAt(p) === k.charCodeAt(p)) p++;
    deltaLines[i] = `${p} ${k.slice(p)}`;
    prev = k;
    const zv = zh[k];
    const ev = en[k];
    zhVals[i] = zv;
    enVals[i] = ev === zv ? 0 : ev;
  }

  const zhCode = [
    'const __k = [];',
    '{',
    '  let p = "";',
    `  const raw = ${JSON.stringify(deltaLines.join('\n'))};`,
    '  for (let i = 0, len = raw.length; i < len; ) {',
    '    const sp = raw.indexOf(" ", i);',
    '    let nl = raw.indexOf("\\n", sp + 1);',
    '    if (nl < 0) nl = len;',
    '    p = p.slice(0, Number(raw.slice(i, sp))) + raw.slice(sp + 1, nl);',
    '    __k.push(p);',
    '    i = nl + 1;',
    '  }',
    '}',
    `const __zhVals = ${JSON.stringify(zhVals)};`,
    'export function __rhInflateLocale(vals) {',
    '  const out = {};',
    '  for (let i = 0; i < __k.length; i++) {',
    '    const v = vals[i];',
    '    out[__k[i]] = v === 0 ? __zhVals[i] : v;',
    '  }',
    '  return out;',
    '}',
    'export const zhCN = __rhInflateLocale(__zhVals);',
  ].join('\n');

  const enCode = [
    'import { __rhInflateLocale } from "./zh-CN";',
    `export const enUS = __rhInflateLocale(${JSON.stringify(enVals)});`,
  ].join('\n');

  return { zhCode, enCode };
}
