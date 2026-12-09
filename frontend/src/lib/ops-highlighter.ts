export interface OpsThemedToken {
  content: string;
  offset: number;
  color?: string;
}

/** Exact GitHub Dark Default token foreground palette (matches @shikijs/themes/github-dark-default). */
export const GITHUB_DARK_DEFAULT_COLORS = {
  plain: '#e6edf3',
  comment: '#8b949e',
  keyword: '#ff7b72',
  string: '#a5d6ff',
  constant: '#79c0ff',
  func: '#d2a8ff',
  tag: '#7ee787',
  variable: '#ffa657',
  deleted: '#ffa198',
} as const;

const C = GITHUB_DARK_DEFAULT_COLORS;

type LangFamily =
  | 'shell'
  | 'json'
  | 'yaml'
  | 'toml'
  | 'ini'
  | 'docker'
  | 'diff'
  | 'js'
  | 'nginx'
  | 'python'
  | 'markdown'
  | 'go'
  | 'sql';

const LANG_FAMILY_MAP: Record<string, LangFamily> = {
  bash: 'shell',
  sh: 'shell',
  shell: 'shell',
  zsh: 'shell',
  shellscript: 'shell',
  json: 'json',
  jsonc: 'json',
  yaml: 'yaml',
  yml: 'yaml',
  toml: 'toml',
  ini: 'ini',
  conf: 'ini',
  properties: 'ini',
  nginx: 'nginx',
  go: 'go',
  golang: 'go',
  python: 'python',
  py: 'python',
  sql: 'sql',
  dockerfile: 'docker',
  docker: 'docker',
  diff: 'diff',
  patch: 'diff',
  markdown: 'markdown',
  md: 'markdown',
  javascript: 'js',
  js: 'js',
  mjs: 'js',
  cjs: 'js',
  typescript: 'js',
  ts: 'js',
  mts: 'js',
  cts: 'js',
};

const SHELL_KEYWORDS = new Set([
  'if', 'then', 'else', 'elif', 'fi', 'for', 'in', 'do', 'done', 'while', 'until',
  'case', 'esac', 'function', 'return', 'exit', 'export', 'local', 'readonly',
  'declare', 'typeset', 'unset', 'set', 'shift', 'source', 'exec', 'eval',
  'break', 'continue', 'trap', 'wait', 'select', 'time', 'coproc',
]);

const SHELL_BUILTINS = new Set([
  'echo', 'printf', 'cd', 'pwd', 'ls', 'cat', 'head', 'tail', 'grep', 'egrep',
  'fgrep', 'awk', 'sed', 'cut', 'sort', 'uniq', 'wc', 'tr', 'tee', 'xargs',
  'find', 'chmod', 'chown', 'mkdir', 'rmdir', 'rm', 'cp', 'mv', 'ln', 'touch',
  'tar', 'gzip', 'gunzip', 'unzip', 'zip', 'curl', 'wget', 'ssh', 'scp', 'sftp',
  'rsync', 'systemctl', 'journalctl', 'service', 'docker', 'podman', 'kubectl',
  'helm', 'git', 'sudo', 'su', 'apt', 'apt-get', 'yum', 'dnf', 'apk', 'pacman',
  'brew', 'npm', 'npx', 'node', 'go', 'python', 'python3', 'pip', 'pip3',
  'sing-box', 'xray', 'mihomo', 'clash', 'nginx', 'caddy', 'ufw', 'iptables',
  'nft', 'ip', 'ss', 'netstat', 'ping', 'traceroute', 'mtr', 'dig', 'nslookup',
  'nc', 'socat', 'openssl', 'crontab', 'ps', 'top', 'htop', 'kill', 'pkill',
  'df', 'du', 'free', 'uname', 'uptime', 'whoami', 'id', 'env', 'which', 'test',
  'true', 'false', 'read', 'sleep', 'date', 'mktemp', 'dirname', 'basename',
]);

const JS_KEYWORDS = new Set([
  'import', 'export', 'from', 'default', 'const', 'let', 'var', 'function', 'async',
  'await', 'return', 'if', 'else', 'for', 'while', 'do', 'switch', 'case', 'break',
  'continue', 'try', 'catch', 'finally', 'throw', 'new', 'delete', 'typeof',
  'instanceof', 'in', 'of', 'class', 'extends', 'implements', 'interface', 'type',
  'enum', 'namespace', 'readonly', 'private', 'public', 'protected', 'abstract',
  'as', 'satisfies', 'keyof', 'infer', 'is', 'declare', 'void', 'yield', 'static',
  'get', 'set', 'override', 'debugger', 'with',
]);

const JS_CONSTANTS = new Set([
  'true', 'false', 'null', 'undefined', 'NaN', 'Infinity', 'this', 'super',
  'string', 'number', 'boolean', 'any', 'unknown', 'never', 'object', 'symbol', 'bigint',
]);

const GO_KEYWORDS = new Set([
  'package', 'import', 'func', 'return', 'type', 'struct', 'interface', 'map',
  'chan', 'go', 'defer', 'select', 'case', 'default', 'if', 'else', 'for', 'range',
  'switch', 'break', 'continue', 'fallthrough', 'goto', 'var', 'const',
]);

const GO_BUILTINS = new Set([
  'true', 'false', 'nil', 'iota', 'bool', 'byte', 'rune', 'string', 'error', 'any',
  'int', 'int8', 'int16', 'int32', 'int64', 'uint', 'uint8', 'uint16', 'uint32',
  'uint64', 'uintptr', 'float32', 'float64', 'complex64', 'complex128',
  'make', 'new', 'len', 'cap', 'append', 'copy', 'delete', 'close', 'panic', 'recover',
  'clear', 'min', 'max', 'print', 'println',
]);

const PY_KEYWORDS = new Set([
  'def', 'class', 'return', 'yield', 'if', 'elif', 'else', 'for', 'while', 'break',
  'continue', 'pass', 'try', 'except', 'finally', 'raise', 'with', 'as', 'import',
  'from', 'global', 'nonlocal', 'lambda', 'and', 'or', 'not', 'in', 'is', 'del',
  'assert', 'async', 'await', 'match', 'case',
]);

const PY_BUILTINS = new Set([
  'True', 'False', 'None', 'self', 'cls', 'print', 'len', 'range', 'dict', 'list',
  'set', 'tuple', 'str', 'int', 'float', 'bool', 'bytes', 'type', 'object',
  'isinstance', 'issubclass', 'enumerate', 'zip', 'map', 'filter', 'open', 'super',
  'Exception', 'ValueError', 'TypeError', 'KeyError', 'RuntimeError', 'OSError',
]);

const SQL_KEYWORDS = new Set([
  'SELECT', 'FROM', 'WHERE', 'INSERT', 'INTO', 'VALUES', 'UPDATE', 'SET', 'DELETE',
  'CREATE', 'ALTER', 'DROP', 'TABLE', 'INDEX', 'VIEW', 'TRIGGER', 'PRAGMA', 'BEGIN',
  'COMMIT', 'ROLLBACK', 'TRANSACTION', 'SAVEPOINT', 'RELEASE', 'JOIN', 'LEFT',
  'RIGHT', 'INNER', 'OUTER', 'FULL', 'CROSS', 'NATURAL', 'ON', 'USING', 'AS', 'AND',
  'OR', 'NOT', 'IN', 'IS', 'NULL', 'TRUE', 'FALSE', 'LIKE', 'ILIKE', 'GLOB',
  'BETWEEN', 'EXISTS', 'CASE', 'WHEN', 'THEN', 'ELSE', 'END', 'GROUP', 'BY',
  'HAVING', 'ORDER', 'ASC', 'DESC', 'NULLS', 'FIRST', 'LAST', 'LIMIT', 'OFFSET',
  'UNION', 'INTERSECT', 'EXCEPT', 'ALL', 'DISTINCT', 'PRIMARY', 'KEY', 'FOREIGN',
  'REFERENCES', 'UNIQUE', 'CHECK', 'DEFAULT', 'AUTOINCREMENT', 'IF', 'CASCADE',
  'RESTRICT', 'CONFLICT', 'DO', 'NOTHING', 'REPLACE', 'WITH', 'RECURSIVE',
  'EXPLAIN', 'QUERY', 'PLAN', 'VACUUM', 'ANALYZE', 'ATTACH', 'DETACH', 'ADD',
  'COLUMN', 'RENAME', 'TO', 'RETURNING', 'TEMP', 'TEMPORARY', 'WITHOUT', 'ROWID',
]);

const SQL_TYPES = new Set([
  'INTEGER', 'INT', 'BIGINT', 'SMALLINT', 'TINYINT', 'TEXT', 'VARCHAR', 'CHAR',
  'NVARCHAR', 'BLOB', 'REAL', 'FLOAT', 'DOUBLE', 'NUMERIC', 'DECIMAL', 'BOOLEAN',
  'BOOL', 'DATE', 'DATETIME', 'TIMESTAMP', 'TIME', 'JSON', 'JSONB', 'UUID',
]);

const DOCKER_INSTRUCTIONS = new Set([
  'FROM', 'RUN', 'CMD', 'LABEL', 'MAINTAINER', 'EXPOSE', 'ENV', 'ADD', 'COPY',
  'ENTRYPOINT', 'VOLUME', 'USER', 'WORKDIR', 'ARG', 'ONBUILD', 'STOPSIGNAL',
  'HEALTHCHECK', 'SHELL',
]);

const NGINX_BLOCKS = new Set([
  'http', 'server', 'location', 'upstream', 'events', 'stream', 'mail', 'if',
  'map', 'geo', 'types', 'limit_except', 'split_clients',
]);

const YAML_BOOLS = new Set([
  'true', 'false', 'null', 'yes', 'no', 'on', 'off', '~',
  'True', 'False', 'Null', 'NULL', 'TRUE', 'FALSE', 'Yes', 'No',
]);

const NUMBER_RE = /^(?:0[xX][0-9a-fA-F_]+|0[bB][01_]+|0[oO][0-7_]+|\d[\d_]*(?:\.\d[\d_]*)?(?:[eE][+-]?\d+)?)/;
const IDENT_RE = /^[A-Za-z_$][A-Za-z0-9_$]*/;
const SHELL_WORD_RE = /^[A-Za-z0-9_./:@%+=,-]+/;
const YAML_NUMBER_RE = /^-?(?:0x[0-9a-fA-F]+|\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)$/;

class LineBuilder {
  private readonly tokens: OpsThemedToken[] = [];
  private offset: number;

  constructor(lineStartOffset: number) {
    this.offset = lineStartOffset;
  }

  push(text: string, color?: string): void {
    if (!text) return;
    const prev = this.tokens[this.tokens.length - 1];
    if (prev && prev.color === color) {
      prev.content += text;
    } else {
      this.tokens.push({ content: text, offset: this.offset, color });
    }
    this.offset += text.length;
  }

  finish(): OpsThemedToken[] {
    return this.tokens;
  }
}

function scanQuoted(line: string, start: number, quote: string, allowEscape: boolean): number {
  let i = start + 1;
  while (i < line.length) {
    const ch = line[i];
    if (allowEscape && ch === '\\' && i + 1 < line.length) {
      i += 2;
      continue;
    }
    if (ch === quote) {
      return i + 1;
    }
    i += 1;
  }
  return line.length;
}

interface MultiLineState {
  mode: 'none' | 'block-comment' | 'backtick' | 'triple-dq' | 'triple-sq' | 'md-fence';
  fenceChar?: '`' | '~';
  fenceLen?: number;
}

function tokenizeDiffLine(line: string, b: LineBuilder): void {
  if (line.startsWith('@@')) {
    const end = line.indexOf('@@', 2);
    if (end !== -1) {
      b.push(line.slice(0, end + 2), C.func);
      b.push(line.slice(end + 2), C.comment);
    } else {
      b.push(line, C.func);
    }
    return;
  }
  if (line.startsWith('diff ') || line.startsWith('index ') || line.startsWith('new file') || line.startsWith('deleted file')) {
    b.push(line, C.constant);
    return;
  }
  if (line.startsWith('+++') || line.startsWith('+')) {
    b.push(line, C.tag);
    return;
  }
  if (line.startsWith('---') || line.startsWith('-')) {
    b.push(line, C.deleted);
    return;
  }
  b.push(line, C.plain);
}

function tokenizeJsonLine(line: string, b: LineBuilder, state: MultiLineState): void {
  let i = 0;
  while (i < line.length) {
    if (state.mode === 'block-comment') {
      const end = line.indexOf('*/', i);
      if (end === -1) {
        b.push(line.slice(i), C.comment);
        return;
      }
      b.push(line.slice(i, end + 2), C.comment);
      state.mode = 'none';
      i = end + 2;
      continue;
    }
    const ch = line[i];
    if (ch === ' ' || ch === '\t' || ch === '\r') {
      let j = i + 1;
      while (j < line.length && (line[j] === ' ' || line[j] === '\t' || line[j] === '\r')) j += 1;
      b.push(line.slice(i, j), C.plain);
      i = j;
      continue;
    }
    if (ch === '/' && line[i + 1] === '/') {
      b.push(line.slice(i), C.comment);
      return;
    }
    if (ch === '/' && line[i + 1] === '*') {
      state.mode = 'block-comment';
      const end = line.indexOf('*/', i + 2);
      if (end === -1) {
        b.push(line.slice(i), C.comment);
        return;
      }
      b.push(line.slice(i, end + 2), C.comment);
      state.mode = 'none';
      i = end + 2;
      continue;
    }
    if (ch === '"') {
      const end = scanQuoted(line, i, '"', true);
      let look = end;
      while (look < line.length && (line[look] === ' ' || line[look] === '\t')) look += 1;
      const isKey = line[look] === ':';
      b.push(line.slice(i, end), isKey ? C.tag : C.string);
      i = end;
      continue;
    }
    const rest = line.slice(i);
    const numMatch = rest.match(/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/);
    if (numMatch && (ch === '-' || (ch >= '0' && ch <= '9'))) {
      b.push(numMatch[0], C.constant);
      i += numMatch[0].length;
      continue;
    }
    const kwMatch = rest.match(/^(?:true|false|null)\b/);
    if (kwMatch) {
      b.push(kwMatch[0], C.constant);
      i += kwMatch[0].length;
      continue;
    }
    b.push(ch, C.plain);
    i += 1;
  }
}

function tokenizeYamlScalar(raw: string, b: LineBuilder): void {
  // Split off inline comment (` #...`) outside quotes
  let commentIdx = -1;
  let inQuote: string | null = null;
  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (inQuote) {
      if (inQuote === '"' && ch === '\\') {
        i += 1;
        continue;
      }
      if (ch === inQuote) inQuote = null;
      continue;
    }
    if (ch === '"' || ch === "'") {
      inQuote = ch;
    } else if (ch === '#' && (i === 0 || raw[i - 1] === ' ' || raw[i - 1] === '\t')) {
      commentIdx = i;
      break;
    }
  }
  const valuePart = commentIdx === -1 ? raw : raw.slice(0, commentIdx);
  const commentPart = commentIdx === -1 ? '' : raw.slice(commentIdx);

  const leadMatch = valuePart.match(/^(\s*)(.*?)(\s*)$/);
  const lead = leadMatch ? leadMatch[1] : '';
  const body = leadMatch ? leadMatch[2] : valuePart;
  const trail = leadMatch ? leadMatch[3] : '';
  b.push(lead, C.plain);
  if (body) {
    if (
      (body.startsWith('"') && body.endsWith('"')) ||
      (body.startsWith("'") && body.endsWith("'"))
    ) {
      b.push(body, C.string);
    } else if (body.startsWith('&') || body.startsWith('*') || body.startsWith('!')) {
      b.push(body, C.variable);
    } else if (YAML_BOOLS.has(body) || YAML_NUMBER_RE.test(body)) {
      b.push(body, C.constant);
    } else if (body === '|' || body === '>' || body === '|-' || body === '>-') {
      b.push(body, C.keyword);
    } else if (body.startsWith('[') || body.startsWith('{')) {
      // Inline flow sequence/mapping
      tokenizeJsonLine(body, b, { mode: 'none' });
    } else {
      b.push(body, C.string);
    }
  }
  b.push(trail, C.plain);
  if (commentPart) {
    b.push(commentPart, C.comment);
  }
}

function tokenizeYamlLine(line: string, b: LineBuilder): void {
  const trimmed = line.trimStart();
  if (!trimmed) {
    b.push(line, C.plain);
    return;
  }
  const indentLen = line.length - trimmed.length;
  if (trimmed.startsWith('#')) {
    b.push(line.slice(0, indentLen), C.plain);
    b.push(trimmed, C.comment);
    return;
  }
  if (trimmed === '---' || trimmed === '...' || trimmed.startsWith('--- ') || trimmed.startsWith('... ')) {
    b.push(line, C.keyword);
    return;
  }
  b.push(line.slice(0, indentLen), C.plain);
  let rest = trimmed;
  const listDash = rest.match(/^(-\s+)/);
  if (listDash) {
    b.push(listDash[1], C.keyword);
    rest = rest.slice(listDash[1].length);
  }
  // Key: value
  const keyMatch = rest.match(/^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^:#[\]{},\s][^:#[\]{},]*?)(\s*:)(\s|$)/);
  if (keyMatch) {
    b.push(keyMatch[1], C.tag);
    b.push(keyMatch[2], C.plain);
    const afterColon = rest.slice(keyMatch[1].length + keyMatch[2].length);
    if (afterColon) {
      tokenizeYamlScalar(afterColon, b);
    }
    return;
  }
  tokenizeYamlScalar(rest, b);
}

function tokenizeTomlOrIniLine(
  line: string,
  b: LineBuilder,
  state: MultiLineState,
  isToml: boolean,
): void {
  if (isToml && (state.mode === 'triple-dq' || state.mode === 'triple-sq')) {
    const delim = state.mode === 'triple-dq' ? '"""' : "'''";
    const end = line.indexOf(delim);
    if (end === -1) {
      b.push(line, C.string);
      return;
    }
    b.push(line.slice(0, end + 3), C.string);
    state.mode = 'none';
    tokenizeTomlOrIniLine(line.slice(end + 3), b, state, isToml);
    return;
  }
  const trimmed = line.trimStart();
  const indent = line.slice(0, line.length - trimmed.length);
  if (!trimmed) {
    b.push(line, C.plain);
    return;
  }
  if (trimmed.startsWith('#') || (!isToml && trimmed.startsWith(';'))) {
    b.push(indent, C.plain);
    b.push(trimmed, C.comment);
    return;
  }
  if (trimmed.startsWith('[')) {
    const closeIdx = trimmed.lastIndexOf(']');
    if (closeIdx > 0) {
      b.push(indent, C.plain);
      b.push(trimmed.slice(0, closeIdx + 1), C.func);
      const tail = trimmed.slice(closeIdx + 1);
      if (tail) {
        const tailTrim = tail.trimStart();
        const pad = tail.slice(0, tail.length - tailTrim.length);
        b.push(pad, C.plain);
        b.push(tailTrim, tailTrim.startsWith('#') || (!isToml && tailTrim.startsWith(';')) ? C.comment : C.plain);
      }
      return;
    }
  }
  const eqMatch = trimmed.match(/^([A-Za-z0-9_.-]+|"(?:[^"\\]|\\.)*"|'[^']*')(\s*[=:]\s*)/);
  if (eqMatch) {
    b.push(indent, C.plain);
    b.push(eqMatch[1], C.constant);
    b.push(eqMatch[2], C.keyword);
    const val = trimmed.slice(eqMatch[0].length);
    if (isToml && (val.startsWith('"""') || val.startsWith("'''"))) {
      const delim = val.slice(0, 3);
      const end = val.indexOf(delim, 3);
      if (end === -1) {
        state.mode = delim === '"""' ? 'triple-dq' : 'triple-sq';
        b.push(val, C.string);
        return;
      }
      b.push(val.slice(0, end + 3), C.string);
      const rest = val.slice(end + 3);
      if (rest) b.push(rest, rest.trimStart().startsWith('#') ? C.comment : C.plain);
      return;
    }
    tokenizeYamlScalar(val, b);
    return;
  }
  b.push(line, C.plain);
}

function tokenizeShellSegment(
  line: string,
  startIdx: number,
  b: LineBuilder,
  expectCmdInitial: boolean,
): void {
  let i = startIdx;
  let expectCmd = expectCmdInitial;
  while (i < line.length) {
    const ch = line[i];
    if (ch === ' ' || ch === '\t' || ch === '\r') {
      let j = i + 1;
      while (j < line.length && (line[j] === ' ' || line[j] === '\t' || line[j] === '\r')) j += 1;
      b.push(line.slice(i, j), C.plain);
      i = j;
      continue;
    }
    if (ch === '#' && (i === startIdx || line[i - 1] === ' ' || line[i - 1] === '\t' || line[i - 1] === ';')) {
      b.push(line.slice(i), C.comment);
      return;
    }
    if (ch === "'" || ch === '"' || ch === '`') {
      const end = scanQuoted(line, i, ch, ch !== "'");
      if (ch === '"') {
        // Highlight $VAR / ${VAR} interpolations inside double-quoted strings
        let k = i;
        while (k < end) {
          if (line[k] === '\\' && k + 1 < end) {
            b.push(line.slice(k, k + 2), C.string);
            k += 2;
            continue;
          }
          if (line[k] === '$' && k + 1 < end) {
            const sub = line.slice(k, end);
            const vm = sub.match(/^\$(?:\{[^}]*\}|[A-Za-z_][A-Za-z0-9_]*|[0-9?$@#*-])/);
            if (vm) {
              b.push(vm[0], C.constant);
              k += vm[0].length;
              continue;
            }
          }
          b.push(line[k], C.string);
          k += 1;
        }
      } else {
        b.push(line.slice(i, end), C.string);
      }
      i = end;
      expectCmd = false;
      continue;
    }
    if (ch === '$') {
      const rest = line.slice(i);
      const vm = rest.match(/^\$(?:\{[^}]*\}|\([^)]*\)|[A-Za-z_][A-Za-z0-9_]*|[0-9?$@#*-])/);
      if (vm) {
        b.push(vm[0], C.constant);
        i += vm[0].length;
        expectCmd = false;
        continue;
      }
    }
    const rest = line.slice(i);
    const opMatch = rest.match(/^(?:&&|\|\||;;|>>|<<|[|;&<>()])/);
    if (opMatch) {
      b.push(opMatch[0], C.keyword);
      i += opMatch[0].length;
      if (opMatch[0] === '&&' || opMatch[0] === '||' || opMatch[0] === '|' || opMatch[0] === ';' || opMatch[0] === '(') {
        expectCmd = true;
      }
      continue;
    }
    // Assignment VAR=val in command position
    if (expectCmd) {
      const assignMatch = rest.match(/^([A-Za-z_][A-Za-z0-9_]*)(=)/);
      if (assignMatch) {
        b.push(assignMatch[1], C.variable);
        b.push(assignMatch[2], C.keyword);
        i += assignMatch[0].length;
        continue;
      }
    }
    // Flags like -c, --config
    if (!expectCmd && ch === '-' && rest.length > 1 && /[A-Za-z0-9-]/.test(rest[1])) {
      const flagMatch = rest.match(/^--?[A-Za-z0-9_-]+/);
      if (flagMatch) {
        b.push(flagMatch[0], C.constant);
        i += flagMatch[0].length;
        continue;
      }
    }
    const wordMatch = rest.match(SHELL_WORD_RE);
    if (wordMatch) {
      const word = wordMatch[0];
      if (SHELL_KEYWORDS.has(word)) {
        b.push(word, C.keyword);
        expectCmd = word === 'then' || word === 'do' || word === 'else' || word === 'elif' || word === 'if';
      } else if (expectCmd) {
        b.push(word, SHELL_BUILTINS.has(word) ? C.constant : C.func);
        expectCmd = word === 'sudo' || word === 'env' || word === 'nohup' || word === 'time';
      } else if (/^\d+$/.test(word)) {
        b.push(word, C.constant);
      } else {
        b.push(word, C.plain);
      }
      i += word.length;
      continue;
    }
    b.push(ch, C.plain);
    i += 1;
  }
}

function tokenizeDockerLine(line: string, b: LineBuilder): void {
  const trimmed = line.trimStart();
  const indent = line.slice(0, line.length - trimmed.length);
  if (!trimmed) {
    b.push(line, C.plain);
    return;
  }
  if (trimmed.startsWith('#')) {
    b.push(indent, C.plain);
    b.push(trimmed, C.comment);
    return;
  }
  const instrMatch = trimmed.match(/^([A-Za-z]+)(\s|$)/);
  if (instrMatch && DOCKER_INSTRUCTIONS.has(instrMatch[1].toUpperCase())) {
    b.push(indent, C.plain);
    b.push(instrMatch[1], C.keyword);
    const startIdx = indent.length + instrMatch[1].length;
    tokenizeShellSegment(line, startIdx, b, false);
    return;
  }
  tokenizeShellSegment(line, 0, b, true);
}

function tokenizeNginxLine(line: string, b: LineBuilder): void {
  let i = 0;
  let expectDirective = true;
  while (i < line.length) {
    const ch = line[i];
    if (ch === ' ' || ch === '\t' || ch === '\r') {
      let j = i + 1;
      while (j < line.length && (line[j] === ' ' || line[j] === '\t' || line[j] === '\r')) j += 1;
      b.push(line.slice(i, j), C.plain);
      i = j;
      continue;
    }
    if (ch === '#') {
      b.push(line.slice(i), C.comment);
      return;
    }
    if (ch === '"' || ch === "'") {
      const end = scanQuoted(line, i, ch, true);
      b.push(line.slice(i, end), C.string);
      i = end;
      expectDirective = false;
      continue;
    }
    if (ch === '$') {
      const vm = line.slice(i).match(/^\$(?:\{[A-Za-z0-9_]+\}|[A-Za-z0-9_]+)/);
      if (vm) {
        b.push(vm[0], C.variable);
        i += vm[0].length;
        expectDirective = false;
        continue;
      }
    }
    if (ch === '{' || ch === '}' || ch === ';') {
      b.push(ch, C.plain);
      i += 1;
      expectDirective = true;
      continue;
    }
    const rest = line.slice(i);
    const wordMatch = rest.match(/^[A-Za-z0-9_./:-]+/);
    if (wordMatch) {
      const word = wordMatch[0];
      if (expectDirective) {
        b.push(word, NGINX_BLOCKS.has(word) ? C.keyword : C.constant);
        expectDirective = false;
      } else if (/^\d+(?:[kKmMgGsShHdD]|ms)?$/.test(word) || word === 'on' || word === 'off') {
        b.push(word, C.constant);
      } else {
        b.push(word, C.string);
      }
      i += word.length;
      continue;
    }
    b.push(ch, C.plain);
    i += 1;
  }
}

function tokenizeMarkdownLine(line: string, b: LineBuilder, state: MultiLineState): void {
  const fenceMatch = line.match(/^(\s{0,3})(`{3,}|~{3,})(.*)$/);
  if (fenceMatch) {
    const fChar = fenceMatch[2][0] as '`' | '~';
    const fLen = fenceMatch[2].length;
    if (state.mode !== 'md-fence') {
      state.mode = 'md-fence';
      state.fenceChar = fChar;
      state.fenceLen = fLen;
    } else if (state.fenceChar === fChar && fLen >= (state.fenceLen ?? 3) && !fenceMatch[3].trim()) {
      state.mode = 'none';
    }
    b.push(line, C.constant);
    return;
  }
  if (state.mode === 'md-fence') {
    b.push(line, C.string);
    return;
  }
  if (/^\s{0,3}#{1,6}(?:\s|$)/.test(line)) {
    b.push(line, C.constant);
    return;
  }
  if (/^\s{0,3}>/.test(line)) {
    b.push(line, C.tag);
    return;
  }
  let i = 0;
  const listMatch = line.match(/^(\s*(?:[-*+]|\d+\.)\s+)/);
  if (listMatch) {
    b.push(listMatch[1], C.variable);
    i = listMatch[1].length;
  }
  while (i < line.length) {
    const ch = line[i];
    if (ch === '`') {
      const end = line.indexOf('`', i + 1);
      if (end !== -1) {
        b.push(line.slice(i, end + 1), C.constant);
        i = end + 1;
        continue;
      }
    }
    if (ch === '<') {
      const tagMatch = line.slice(i).match(/^<\/?[A-Za-z][A-Za-z0-9-]*(?:\s+[^>]*)?\/?>/);
      if (tagMatch) {
        b.push(tagMatch[0], C.tag);
        i += tagMatch[0].length;
        continue;
      }
    }
    if (ch === '[') {
      const linkMatch = line.slice(i).match(/^(\[[^\]]+\])(\([^)]+\))/);
      if (linkMatch) {
        b.push(linkMatch[1], C.string);
        b.push(linkMatch[2], C.constant);
        i += linkMatch[0].length;
        continue;
      }
    }
    b.push(ch, C.plain);
    i += 1;
  }
}

function tokenizeCodeFamilyLine(
  line: string,
  b: LineBuilder,
  state: MultiLineState,
  family: 'js' | 'go' | 'python' | 'sql',
): void {
  let i = 0;
  while (i < line.length) {
    if (state.mode === 'block-comment') {
      const end = line.indexOf('*/', i);
      if (end === -1) {
        b.push(line.slice(i), C.comment);
        return;
      }
      b.push(line.slice(i, end + 2), C.comment);
      state.mode = 'none';
      i = end + 2;
      continue;
    }
    if (state.mode === 'backtick') {
      let j = i;
      while (j < line.length) {
        if (family === 'js' && line[j] === '\\' && j + 1 < line.length) {
          j += 2;
          continue;
        }
        if (line[j] === '`') {
          b.push(line.slice(i, j + 1), C.string);
          state.mode = 'none';
          i = j + 1;
          break;
        }
        j += 1;
      }
      if (state.mode === 'backtick') {
        b.push(line.slice(i), C.string);
        return;
      }
      continue;
    }
    if (state.mode === 'triple-dq' || state.mode === 'triple-sq') {
      const delim = state.mode === 'triple-dq' ? '"""' : "'''";
      const end = line.indexOf(delim, i);
      if (end === -1) {
        b.push(line.slice(i), C.string);
        return;
      }
      b.push(line.slice(i, end + 3), C.string);
      state.mode = 'none';
      i = end + 3;
      continue;
    }

    const ch = line[i];
    if (ch === ' ' || ch === '\t' || ch === '\r') {
      let j = i + 1;
      while (j < line.length && (line[j] === ' ' || line[j] === '\t' || line[j] === '\r')) j += 1;
      b.push(line.slice(i, j), C.plain);
      i = j;
      continue;
    }

    // Comments
    if ((family === 'js' || family === 'go') && ch === '/' && line[i + 1] === '/') {
      b.push(line.slice(i), C.comment);
      return;
    }
    if (family === 'sql' && ch === '-' && line[i + 1] === '-') {
      b.push(line.slice(i), C.comment);
      return;
    }
    if (family === 'python' && ch === '#') {
      b.push(line.slice(i), C.comment);
      return;
    }
    if ((family === 'js' || family === 'go' || family === 'sql') && ch === '/' && line[i + 1] === '*') {
      state.mode = 'block-comment';
      const end = line.indexOf('*/', i + 2);
      if (end === -1) {
        b.push(line.slice(i), C.comment);
        return;
      }
      b.push(line.slice(i, end + 2), C.comment);
      state.mode = 'none';
      i = end + 2;
      continue;
    }

    // Python decorators
    if (family === 'python' && ch === '@') {
      const dm = line.slice(i).match(/^@[A-Za-z_][A-Za-z0-9_.]*/);
      if (dm) {
        b.push(dm[0], C.func);
        i += dm[0].length;
        continue;
      }
    }

    // Python triple-quoted strings
    if (family === 'python') {
      const tq = line.slice(i).match(/^[furbFURB]{0,2}("""|''')/);
      if (tq) {
        const delim = tq[1];
        const afterOpen = i + tq[0].length;
        const end = line.indexOf(delim, afterOpen);
        if (end === -1) {
          state.mode = delim === '"""' ? 'triple-dq' : 'triple-sq';
          b.push(line.slice(i), C.string);
          return;
        }
        b.push(line.slice(i, end + 3), C.string);
        i = end + 3;
        continue;
      }
    }

    // Backtick strings (JS/TS template literals, Go raw strings, SQL quoted idents)
    if (ch === '`') {
      if (family === 'sql') {
        const end = scanQuoted(line, i, '`', false);
        b.push(line.slice(i, end), C.variable);
        i = end;
        continue;
      }
      if (family === 'js' || family === 'go') {
        state.mode = 'backtick';
        let j = i + 1;
        while (j < line.length) {
          if (family === 'js' && line[j] === '\\' && j + 1 < line.length) {
            j += 2;
            continue;
          }
          if (line[j] === '`') {
            b.push(line.slice(i, j + 1), C.string);
            state.mode = 'none';
            i = j + 1;
            break;
          }
          j += 1;
        }
        if (state.mode === 'backtick') {
          b.push(line.slice(i), C.string);
          return;
        }
        continue;
      }
    }

    // Single / double quoted strings
    if (ch === '"' || ch === "'") {
      if (family === 'sql' && ch === '"') {
        const end = scanQuoted(line, i, '"', false);
        b.push(line.slice(i, end), C.variable);
        i = end;
        continue;
      }
      const end = scanQuoted(line, i, ch, family !== 'sql');
      b.push(line.slice(i, end), C.string);
      i = end;
      continue;
    }

    // Numbers
    if (ch >= '0' && ch <= '9') {
      const nm = line.slice(i).match(NUMBER_RE);
      if (nm) {
        b.push(nm[0], C.constant);
        i += nm[0].length;
        continue;
      }
    }

    // Identifiers / keywords / functions
    const rest = line.slice(i);
    const idMatch = rest.match(IDENT_RE);
    if (idMatch) {
      const id = idMatch[0];
      const nextCh = line[i + id.length];
      let color: string = C.plain;
      if (family === 'js') {
        if (JS_KEYWORDS.has(id)) color = C.keyword;
        else if (JS_CONSTANTS.has(id)) color = C.constant;
        else if (nextCh === '(') color = C.func;
        else if (/^[A-Z][A-Za-z0-9_]*$/.test(id)) color = C.variable;
      } else if (family === 'go') {
        if (GO_KEYWORDS.has(id)) color = C.keyword;
        else if (GO_BUILTINS.has(id)) color = C.constant;
        else if (nextCh === '(') color = C.func;
      } else if (family === 'python') {
        if (PY_KEYWORDS.has(id)) color = C.keyword;
        else if (PY_BUILTINS.has(id)) color = C.constant;
        else if (nextCh === '(') color = C.func;
      } else {
        const upper = id.toUpperCase();
        if (SQL_KEYWORDS.has(upper)) color = C.keyword;
        else if (SQL_TYPES.has(upper)) color = C.constant;
        else if (nextCh === '(') color = C.func;
      }
      b.push(id, color);
      i += id.length;
      continue;
    }

    // Operators
    if ('=+-*/%<>!&|^~?:'.includes(ch)) {
      let j = i + 1;
      while (j < line.length && '=+-*/%<>!&|^~?:'.includes(line[j])) j += 1;
      b.push(line.slice(i, j), C.keyword);
      i = j;
      continue;
    }

    b.push(ch, C.plain);
    i += 1;
  }
}

export function tokenizeOpsCode(code: string, rawLang: string): OpsThemedToken[][] | null {
  const family = LANG_FAMILY_MAP[rawLang.trim().toLowerCase()];
  if (!family) return null;

  const lines = code.split('\n');
  const out: OpsThemedToken[][] = new Array(lines.length);
  const state: MultiLineState = { mode: 'none' };
  let lineOffset = 0;

  for (let idx = 0; idx < lines.length; idx += 1) {
    const line = lines[idx];
    const b = new LineBuilder(lineOffset);
    switch (family) {
      case 'diff':
        tokenizeDiffLine(line, b);
        break;
      case 'json':
        tokenizeJsonLine(line, b, state);
        break;
      case 'yaml':
        tokenizeYamlLine(line, b);
        break;
      case 'toml':
        tokenizeTomlOrIniLine(line, b, state, true);
        break;
      case 'ini':
        tokenizeTomlOrIniLine(line, b, state, false);
        break;
      case 'shell':
        tokenizeShellSegment(line, 0, b, true);
        break;
      case 'docker':
        tokenizeDockerLine(line, b);
        break;
      case 'nginx':
        tokenizeNginxLine(line, b);
        break;
      case 'markdown':
        tokenizeMarkdownLine(line, b, state);
        break;
      case 'js':
      case 'go':
      case 'python':
      case 'sql':
        tokenizeCodeFamilyLine(line, b, state, family);
        break;
    }
    out[idx] = b.finish();
    lineOffset += line.length + 1;
  }

  return out;
}
