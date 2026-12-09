import type { HighlighterCore, ThemedToken } from '@shikijs/core';
import {
  AlertTriangleIcon,
  ArrowUpIcon,
  BotIcon,
  CheckCircle2Icon,
  Code2Icon,
  DownloadIcon,
  EyeIcon,
  FileTextIcon,
  FolderIcon,
  FolderPlusIcon,
  Loader2,
  MoreVerticalIcon,
  RefreshCwIcon,
  SaveIcon,
  ShieldCheckIcon,
  ShieldIcon,
  UploadIcon,
  XIcon,
} from 'lucide-react';
import type * as React from 'react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Checkbox,
  ConfirmDialog,
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogPopup,
  DialogTitle,
  Input,
  Menu,
  MenuItem,
  MenuPopup,
  MenuTrigger,
  Progress,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Textarea,
  Tree,
  TreeItem,
} from '@/components/ui';
import {
  HostsApi,
  LogsApi,
  SftpApi,
  type HostRecord,
  type RemoteFileEntry,
  type SftpProgressEvent,
} from '@/lib/bridge';
import { isHostKeyMismatchError } from '@/lib/host-format';
import { hasCjk, stripCjkInMono, translate } from '@/lib/i18n';

export interface SftpFilesTabProps {
  host: HostRecord;
  locale: string;
  onHostMutated: () => void;
  onAttachToAgent: (payload: { hostIds: string[]; prompt: string }) => void;
}

export interface SyntaxValidationResult {
  applicable: boolean;
  valid: boolean;
  line?: number;
  message?: string;
}

interface PermBits {
  owner: { r: boolean; w: boolean; x: boolean };
  group: { r: boolean; w: boolean; x: boolean };
  other: { r: boolean; w: boolean; x: boolean };
}

const OCTAL_RE = /^0?([0-7]{3})$/;
const SHIKI_THEME = 'github-dark-default';
const CHMOD_PRESETS = ['0600', '0644', '0755'] as const;

let cachedSftpHighlighter: HighlighterCore | null = null;
let sftpHighlighterPromise: Promise<HighlighterCore | null> | null = null;

async function loadSftpShikiHighlighter(): Promise<HighlighterCore | null> {
  if (cachedSftpHighlighter) return cachedSftpHighlighter;
  if (sftpHighlighterPromise) return sftpHighlighterPromise;
  sftpHighlighterPromise = (async () => {
    try {
      const [
        { createHighlighterCoreSync },
        { createJavaScriptRegexEngine },
        { default: themeDark },
        { default: langJson },
        { default: langYaml },
        { default: langBash },
        { default: langNginx },
        { default: langIni },
      ] = await Promise.all([
        import('@shikijs/core'),
        import('@shikijs/engine-javascript'),
        import('@shikijs/themes/github-dark-default'),
        import('@shikijs/langs/json'),
        import('@shikijs/langs/yaml'),
        import('@shikijs/langs/shellscript'),
        import('@shikijs/langs/nginx'),
        import('@shikijs/langs/ini'),
      ]);
      cachedSftpHighlighter = createHighlighterCoreSync({
        themes: [themeDark],
        langs: [langJson, langYaml, langBash, langNginx, langIni],
        engine: createJavaScriptRegexEngine({ forgiving: true }),
      });
      return cachedSftpHighlighter;
    } catch {
      return null;
    }
  })();
  return sftpHighlighterPromise;
}

export function detectSftpEditorLang(filePath: string): 'json' | 'yaml' | 'shellscript' | 'nginx' | 'ini' | null {
  const lower = (filePath || '').trim().toLowerCase();
  const base = lower.split('/').pop() || '';
  if (!base) return null;
  if (base.endsWith('.json') || base.endsWith('.jsonc')) return 'json';
  if (base.endsWith('.yaml') || base.endsWith('.yml')) return 'yaml';
  if (
    base.endsWith('.sh') ||
    base.endsWith('.bash') ||
    base.endsWith('.zsh') ||
    base === '.bashrc' ||
    base === '.profile'
  ) {
    return 'shellscript';
  }
  if (base === 'caddyfile' || base.endsWith('.caddy') || base.endsWith('.nginx') || base.endsWith('.conf')) {
    return 'nginx';
  }
  if (base.endsWith('.ini') || base.endsWith('.service') || base.endsWith('.toml') || base.endsWith('.env')) {
    return 'ini';
  }
  return null;
}

/** Strip JSONC // and block comments while preserving line count and string literals. */
function stripJsoncComments(raw: string): string {
  let out = '';
  let inString = false;
  let escaped = false;
  let i = 0;
  while (i < raw.length) {
    const ch = raw[i];
    const next = raw[i + 1];
    if (inString) {
      out += ch;
      if (escaped) {
        escaped = false;
      } else if (ch === '\\') {
        escaped = true;
      } else if (ch === '"') {
        inString = false;
      }
      i += 1;
      continue;
    }
    if (ch === '"') {
      inString = true;
      out += ch;
      i += 1;
      continue;
    }
    if (ch === '/' && next === '/') {
      i += 2;
      while (i < raw.length && raw[i] !== '\n') i += 1;
      continue;
    }
    if (ch === '/' && next === '*') {
      i += 2;
      while (i < raw.length && !(raw[i] === '*' && raw[i + 1] === '/')) {
        if (raw[i] === '\n') out += '\n';
        i += 1;
      }
      i += 2;
      continue;
    }
    out += ch;
    i += 1;
  }
  // Remove trailing commas before closing } or ]
  return out.replace(/,\s*([}\]])/g, '$1');
}

function lineFromJsonError(source: string, message: string): number | undefined {
  const lineMatch = /line\s+(\d+)/i.exec(message);
  if (lineMatch) {
    const n = Number(lineMatch[1]);
    if (Number.isFinite(n) && n > 0) return n;
  }
  const posMatch = /position\s+(\d+)/i.exec(message);
  if (posMatch) {
    const pos = Number(posMatch[1]);
    if (Number.isFinite(pos) && pos >= 0) {
      return source.slice(0, pos).split('\n').length;
    }
  }
  return undefined;
}

/** Lightweight zero-dependency structural YAML syntax check with exact line reporting. */
function validateYamlSyntax(content: string): SyntaxValidationResult {
  const lines = content.split(/\r?\n/);
  let inBlockScalarIndent: number | null = null;
  let braceDepth = 0;
  let bracketDepth = 0;
  let openFlowLine: number | undefined;

  for (let idx = 0; idx < lines.length; idx += 1) {
    const rawLine = lines[idx];
    const lineNo = idx + 1;

    if (rawLine.trim() === '' || rawLine.trim().startsWith('#')) {
      continue;
    }

    const leadingMatch = /^([ \t]*)/.exec(rawLine);
    const leading = leadingMatch ? leadingMatch[1] : '';
    if (leading.includes('\t')) {
      return {
        applicable: true,
        valid: false,
        line: lineNo,
        message: 'YAML indentation cannot contain TAB characters',
      };
    }

    const indent = leading.length;
    if (inBlockScalarIndent !== null) {
      if (indent > inBlockScalarIndent) {
        continue;
      }
      inBlockScalarIndent = null;
    }

    const trimmed = rawLine.trim();
    if (trimmed === '---' || trimmed === '...') continue;

    // Track quotes, comments outside quotes, and flow braces/brackets (supporting multi-line flow!)
    const wasInFlow = braceDepth > 0 || bracketDepth > 0;
    let inSingle = false;
    let inDouble = false;
    let escaped = false;
    let commentStart = -1;
    for (let i = 0; i < trimmed.length; i += 1) {
      const ch = trimmed[i];
      if (inDouble) {
        if (escaped) escaped = false;
        else if (ch === '\\') escaped = true;
        else if (ch === '"') inDouble = false;
        continue;
      }
      if (inSingle) {
        if (ch === "'" && trimmed[i + 1] === "'") {
          i += 1;
        } else if (ch === "'") {
          inSingle = false;
        }
        continue;
      }
      if (ch === '#' && (i === 0 || trimmed[i - 1] === ' ' || trimmed[i - 1] === '\t')) {
        commentStart = i;
        break;
      }
      if (ch === '"') inDouble = true;
      else if (ch === "'") inSingle = true;
      else if (ch === '{') {
        if (braceDepth === 0 && bracketDepth === 0) openFlowLine = lineNo;
        braceDepth += 1;
      } else if (ch === '}') {
        braceDepth -= 1;
        if (braceDepth < 0) {
          return { applicable: true, valid: false, line: lineNo, message: 'Unexpected closing "}"' };
        }
      } else if (ch === '[') {
        if (braceDepth === 0 && bracketDepth === 0) openFlowLine = lineNo;
        bracketDepth += 1;
      } else if (ch === ']') {
        bracketDepth -= 1;
        if (bracketDepth < 0) {
          return { applicable: true, valid: false, line: lineNo, message: 'Unexpected closing "]"' };
        }
      }
    }
    if (inDouble || inSingle) {
      return { applicable: true, valid: false, line: lineNo, message: 'Unclosed string quote' };
    }

    const strippedComment = (commentStart >= 0 ? trimmed.slice(0, commentStart) : trimmed).trimEnd();
    if (strippedComment === '') continue;

    // Inside or closing a multi-line flow container ({...} / [...])
    if (wasInFlow || braceDepth > 0 || bracketDepth > 0) {
      continue;
    }

    // Detect block scalar header (`|` or `>` at end of value)
    if (/(?::|\-)\s+[|>][+-]?\d*$/.test(strippedComment)) {
      inBlockScalarIndent = indent;
      continue;
    }

    // Sequence entry or key-value mapping check
    if (strippedComment.startsWith('- ') || strippedComment === '-') {
      continue;
    }
    if (strippedComment.startsWith('{') || strippedComment.startsWith('[')) {
      continue;
    }
    if (!strippedComment.includes(':')) {
      return {
        applicable: true,
        valid: false,
        line: lineNo,
        message: 'Expected "key: value" mapping or "- item" sequence entry',
      };
    }
    if (/^:/.test(strippedComment)) {
      return {
        applicable: true,
        valid: false,
        line: lineNo,
        message: 'Missing mapping key before ":"',
      };
    }
  }

  if (braceDepth !== 0) {
    return { applicable: true, valid: false, line: openFlowLine, message: 'Unmatched inline mapping "{"' };
  }
  if (bracketDepth !== 0) {
    return { applicable: true, valid: false, line: openFlowLine, message: 'Unmatched inline sequence "["' };
  }

  return { applicable: true, valid: true };
}

/** Pre-save instant syntax validator for .json / .jsonc / .yaml / .yml remote files. */
export function validateRemoteConfigSyntax(filePath: string, content: string): SyntaxValidationResult {
  const lower = (filePath || '').trim().toLowerCase();
  if (lower.endsWith('.json') || lower.endsWith('.jsonc')) {
    const prepared = lower.endsWith('.jsonc') ? stripJsoncComments(content) : content;
    try {
      JSON.parse(prepared);
      return { applicable: true, valid: true };
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      return {
        applicable: true,
        valid: false,
        line: lineFromJsonError(prepared, msg),
        message: msg,
      };
    }
  }
  if (lower.endsWith('.yaml') || lower.endsWith('.yml')) {
    return validateYamlSyntax(content);
  }
  return { applicable: false, valid: true };
}

export function parseModeToOctal(mode: string): string {
  const trimmed = (mode || '').trim();
  const octMatch = OCTAL_RE.exec(trimmed);
  if (octMatch) return `0${octMatch[1]}`;
  // Parse rwx symbolic string like "-rw-r--r--" or "drwxr-xr-x"
  const sym = trimmed.length === 10 ? trimmed.slice(1) : trimmed;
  if (sym.length === 9 && /^[rwx-]+$/.test(sym)) {
    const calc = (chunk: string) =>
      (chunk[0] === 'r' ? 4 : 0) + (chunk[1] === 'w' ? 2 : 0) + (chunk[2] === 'x' ? 1 : 0);
    return `0${calc(sym.slice(0, 3))}${calc(sym.slice(3, 6))}${calc(sym.slice(6, 9))}`;
  }
  return '0644';
}

export function octalToPermBits(octal: string): PermBits | null {
  const m = OCTAL_RE.exec(octal.trim());
  if (!m) return null;
  const digits = m[1].split('').map((c) => Number.parseInt(c, 8));
  const decode = (d: number) => ({
    r: Boolean(d & 4),
    w: Boolean(d & 2),
    x: Boolean(d & 1),
  });
  return {
    owner: decode(digits[0]),
    group: decode(digits[1]),
    other: decode(digits[2]),
  };
}

export function permBitsToOctal(bits: PermBits): string {
  const encode = (g: { r: boolean; w: boolean; x: boolean }) =>
    (g.r ? 4 : 0) + (g.w ? 2 : 0) + (g.x ? 1 : 0);
  return `0${encode(bits.owner)}${encode(bits.group)}${encode(bits.other)}`;
}

function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

export function SftpFilesTab({
  host,
  locale,
  onHostMutated,
  onAttachToAgent,
}: SftpFilesTabProps): React.ReactElement {
  const t = (k: string, vars?: Record<string, string | number>) => translate(locale, k, vars);
  const [cwd, setCwd] = useState('/');
  const [pathInput, setPathInput] = useState('/');
  const [entries, setEntries] = useState<RemoteFileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [creatingDir, setCreatingDir] = useState(false);
  const [chmodBusy, setChmodBusy] = useState(false);
  const [resettingHostKey, setResettingHostKey] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [statusMsg, setStatusMsg] = useState('');

  const [selectedFile, setSelectedFile] = useState<string>('');
  const [editorText, setEditorText] = useState<string>('');
  const [savedText, setSavedText] = useState<string>('');
  const [editorMode, setEditorMode] = useState<'edit' | 'preview'>('edit');
  const [highlightedLines, setHighlightedLines] = useState<ThemedToken[][] | null>(null);
  const [binaryNotice, setBinaryNotice] = useState(false);
  const [confirmBakOpen, setConfirmBakOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<RemoteFileEntry | null>(null);
  const [chmodTarget, setChmodTarget] = useState<RemoteFileEntry | null>(null);
  const [chmodOctal, setChmodOctal] = useState('0644');
  const [chmodError, setChmodError] = useState('');
  const [pendingSwitchFile, setPendingSwitchFile] = useState<string | null>(null);
  const [mkdirModalOpen, setMkdirModalOpen] = useState(false);
  const [newDirName, setNewDirName] = useState('');
  const [mkdirError, setMkdirError] = useState('');

  const [isDragOver, setIsDragOver] = useState(false);
  const [transferProgress, setTransferProgress] = useState<SftpProgressEvent | null>(null);

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const editorGutterRef = useRef<HTMLDivElement | null>(null);
  const dragDepthRef = useRef(0);
  const progressClearTimerRef = useRef<number | null>(null);
  const activeHostIdRef = useRef(host.id);
  activeHostIdRef.current = host.id;
  const mountedRef = useRef(true);
  const loadSeqRef = useRef(0);
  const openSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadSeqRef.current += 1;
      openSeqRef.current += 1;
      if (progressClearTimerRef.current !== null) {
        window.clearTimeout(progressClearTimerRef.current);
        progressClearTimerRef.current = null;
      }
    };
  }, []);

  // Subscribe to real-time sftp:progress events for active host (topic-filtered)
  useEffect(() => {
    const unsub = LogsApi.subscribe(
      (ev, data) => {
        if (ev !== 'sftp:progress' || !data || typeof data !== 'object') return;
        const prog = data as SftpProgressEvent;
        if (prog.hostId && prog.hostId !== activeHostIdRef.current) return;
        if (progressClearTimerRef.current !== null) {
          window.clearTimeout(progressClearTimerRef.current);
          progressClearTimerRef.current = null;
        }
        setTransferProgress(prog);
        if (prog.done && !prog.error) {
          progressClearTimerRef.current = window.setTimeout(() => {
            progressClearTimerRef.current = null;
            if (mountedRef.current) setTransferProgress(null);
          }, 4000);
        }
      },
      { events: ['sftp:progress'] },
    );
    return () => {
      unsub();
    };
  }, []);

  const loadDir = useCallback(
    async (dirPath: string) => {
      const reqHostId = host.id;
      const seq = ++loadSeqRef.current;
      setLoading(true);
      setErrorMsg('');
      try {
        const list = await SftpApi.listDir(reqHostId, dirPath);
        if (!mountedRef.current || seq !== loadSeqRef.current || activeHostIdRef.current !== reqHostId) {
          return;
        }
        setEntries(list);
        setCwd(dirPath);
        setPathInput(dirPath);
      } catch (err) {
        if (!mountedRef.current || seq !== loadSeqRef.current || activeHostIdRef.current !== reqHostId) {
          return;
        }
        const msg = err instanceof Error ? err.message : String(err);
        setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
      } finally {
        if (mountedRef.current && seq === loadSeqRef.current && activeHostIdRef.current === reqHostId) {
          setLoading(false);
        }
      }
    },
    [host.id],
  );

  useEffect(() => {
    openSeqRef.current += 1;
    setSelectedFile('');
    setEditorText('');
    setSavedText('');
    setEditorMode('edit');
    setHighlightedLines(null);
    setBinaryNotice(false);
    setPendingSwitchFile(null);
    setDeleteTarget(null);
    setChmodTarget(null);
    setTransferProgress(null);
    void loadDir('/');
  }, [host.id, loadDir]);

  const editorLang = useMemo(() => detectSftpEditorLang(selectedFile), [selectedFile]);
  const syntaxCheck = useMemo<SyntaxValidationResult>(() => {
    if (!selectedFile || binaryNotice) return { applicable: false, valid: true };
    return validateRemoteConfigSyntax(selectedFile, editorText);
  }, [selectedFile, binaryNotice, editorText]);

  const lineCount = useMemo(() => {
    if (!editorText) return 1;
    return editorText.split('\n').length;
  }, [editorText]);

  // Lazy pure-JS Shiki tokenization ONLY when Preview mode is active (0 WASM, 0 dangerouslySetInnerHTML)
  useEffect(() => {
    if (editorMode !== 'preview' || !selectedFile || binaryNotice) {
      setHighlightedLines(null);
      return;
    }
    let cancelled = false;
    void loadSftpShikiHighlighter().then((hl) => {
      if (cancelled) return;
      if (!hl || !editorLang) {
        setHighlightedLines(null);
        return;
      }
      try {
        const res = hl.codeToTokens(editorText, { lang: editorLang, theme: SHIKI_THEME });
        setHighlightedLines(res.tokens);
      } catch {
        setHighlightedLines(null);
      }
    });
    return () => {
      cancelled = true;
    };
  }, [editorMode, selectedFile, binaryNotice, editorText, editorLang]);

  const openFileNow = async (remotePath: string) => {
    const reqHostId = host.id;
    const seq = ++openSeqRef.current;
    setErrorMsg('');
    setStatusMsg('');
    setBinaryNotice(false);
    setEditorMode('edit');
    try {
      const prev = await SftpApi.readTextPreview(reqHostId, remotePath);
      if (!mountedRef.current || seq !== openSeqRef.current || activeHostIdRef.current !== reqHostId) {
        return;
      }
      setSelectedFile(remotePath);
      if (prev.isBinary || prev.tooLarge) {
        setBinaryNotice(true);
        setEditorText('');
        setSavedText('');
      } else {
        setEditorText(prev.content);
        setSavedText(prev.content);
      }
    } catch (err) {
      if (!mountedRef.current || seq !== openSeqRef.current || activeHostIdRef.current !== reqHostId) {
        return;
      }
      setErrorMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const dirty = selectedFile !== '' && !binaryNotice && editorText !== savedText;

  const requestOpenFile = (remotePath: string) => {
    if (dirty && remotePath !== selectedFile) {
      setPendingSwitchFile(remotePath);
      return;
    }
    void openFileNow(remotePath);
  };

  const handleRequestSave = () => {
    if (!selectedFile || binaryNotice || saving) return;
    if (syntaxCheck.applicable && !syntaxCheck.valid) {
      setErrorMsg(
        `${t('host.sftp.syntaxErrorTitle')}${syntaxCheck.line ? ` (L${syntaxCheck.line})` : ''}: ${syntaxCheck.message || ''}`,
      );
      return;
    }
    setConfirmBakOpen(true);
  };

  const handleSaveConfirmed = async () => {
    if (!selectedFile || saving) return;
    if (syntaxCheck.applicable && !syntaxCheck.valid) {
      setConfirmBakOpen(false);
      return;
    }
    setErrorMsg('');
    setStatusMsg('');
    setSaving(true);
    setConfirmBakOpen(false);
    try {
      const res = await SftpApi.saveTextFile(host.id, selectedFile, editorText, true);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setSavedText(editorText);
      setStatusMsg(t('host.sftp.savedOk', { bak: res.backupPath || `${selectedFile}.bak` }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      const msg = err instanceof Error ? err.message : String(err);
      setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
    } finally {
      if (mountedRef.current) setSaving(false);
    }
  };

  const uploadFiles = async (files: File[]) => {
    if (files.length === 0 || uploading) return;
    setErrorMsg('');
    setStatusMsg('');
    setUploading(true);
    let lastTarget = '';
    try {
      for (const file of files) {
        const target = cwd === '/' ? `/${file.name}` : `${cwd}/${file.name}`;
        lastTarget = target;
        await SftpApi.uploadFile(host.id, target, file);
        if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      }
      setStatusMsg(t('host.sftp.uploadedOk', { path: lastTarget }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      const msg = err instanceof Error ? err.message : String(err);
      setErrorMsg(/permission/i.test(msg) ? `${t('host.sftp.permissionDenied')} (${msg})` : msg);
    } finally {
      if (mountedRef.current) setUploading(false);
    }
  };

  const handleUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    await uploadFiles([file]);
  };

  const handleDropZoneDragEnter = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    dragDepthRef.current += 1;
    setIsDragOver(true);
  };

  const handleDropZoneDragOver = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    if (!isDragOver) setIsDragOver(true);
  };

  const handleDropZoneDragLeave = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setIsDragOver(false);
    }
  };

  const handleDropZoneDrop = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    dragDepthRef.current = 0;
    setIsDragOver(false);
    const dropped = Array.from(e.dataTransfer?.files ?? []);
    if (dropped.length > 0) {
      void uploadFiles(dropped);
    }
  };

  const openChmodDialog = (entry: RemoteFileEntry) => {
    setChmodTarget(entry);
    setChmodOctal(parseModeToOctal(entry.mode));
    setChmodError('');
  };

  const chmodPermBits = useMemo(() => octalToPermBits(chmodOctal), [chmodOctal]);
  const isChmodValid = chmodPermBits !== null;

  const toggleChmodBit = (scope: keyof PermBits, bit: 'r' | 'w' | 'x') => {
    const base = chmodPermBits ?? octalToPermBits('0644')!;
    const next: PermBits = {
      owner: { ...base.owner },
      group: { ...base.group },
      other: { ...base.other },
    };
    next[scope][bit] = !next[scope][bit];
    setChmodOctal(permBitsToOctal(next));
    setChmodError('');
  };

  const handleApplyChmod = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!chmodTarget || chmodBusy) return;
    const m = OCTAL_RE.exec(chmodOctal.trim());
    if (!m) {
      setChmodError(t('host.sftp.chmodErrInvalid'));
      return;
    }
    const normalized = `0${m[1]}`;
    setChmodError('');
    setChmodBusy(true);
    try {
      const updated = await SftpApi.chmod(host.id, chmodTarget.path, normalized);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setEntries((prev) =>
        prev.map((item) =>
          item.path === chmodTarget.path ? { ...item, mode: updated.mode || normalized } : item,
        ),
      );
      setChmodTarget(null);
      setStatusMsg(`${chmodTarget.path} -> ${updated.mode || normalized}`);
      onHostMutated();
    } catch (err) {
      if (!mountedRef.current) return;
      setChmodError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current) setChmodBusy(false);
    }
  };

  const handleCreateFolderSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (creatingDir) return;
    const clean = newDirName.trim();
    if (!clean || clean.includes('/') || clean.includes('\\') || clean === '.' || clean === '..') {
      setMkdirError(t('host.sftp.mkdirInvalidName'));
      return;
    }
    setMkdirError('');
    setErrorMsg('');
    setCreatingDir(true);
    const dir = cwd === '/' ? `/${clean}` : `${cwd}/${clean}`;
    try {
      await SftpApi.mkdir(host.id, dir);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setMkdirModalOpen(false);
      setNewDirName('');
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current) return;
      setMkdirError(err instanceof Error ? err.message : String(err));
    } finally {
      if (mountedRef.current) setCreatingDir(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    const targetPath = deleteTarget.path;
    setErrorMsg('');
    setStatusMsg('');
    setDeleting(true);
    try {
      await SftpApi.remove(host.id, targetPath);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      if (selectedFile === targetPath) {
        setSelectedFile('');
        setEditorText('');
        setSavedText('');
        setBinaryNotice(false);
      }
      setDeleteTarget(null);
      setStatusMsg(t('host.sftp.deletedOk', { path: targetPath }));
      onHostMutated();
      void loadDir(cwd);
    } catch (err) {
      if (!mountedRef.current) return;
      setErrorMsg(err instanceof Error ? err.message : String(err));
      setDeleteTarget(null);
    } finally {
      if (mountedRef.current) setDeleting(false);
    }
  };

  const handleDownload = async (remotePath: string) => {
    setErrorMsg('');
    try {
      const blob = await SftpApi.downloadFileBytes(host.id, remotePath);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = remotePath.split('/').pop() || 'download';
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      if (mountedRef.current) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    }
  };

  const handleUp = () => {
    if (cwd === '/') return;
    const parts = cwd.split('/').filter(Boolean);
    parts.pop();
    void loadDir(parts.length === 0 ? '/' : `/${parts.join('/')}`);
  };

  const handleAttach = () => {
    const targetPath = selectedFile || cwd;
    const snippet = editorText && !binaryNotice ? `\n\n${editorText.slice(0, 1200)}` : '';
    onAttachToAgent({
      hostIds: [host.id],
      prompt: `@${host.name}:${targetPath}${snippet}`,
    });
  };

  const handleTrustNewHostKey = async () => {
    if (resettingHostKey) return;
    setResettingHostKey(true);
    try {
      await HostsApi.resetHostKey(host.id);
      if (!mountedRef.current || activeHostIdRef.current !== host.id) return;
      setErrorMsg('');
      onHostMutated();
      await loadDir(pathInput || cwd || '/');
    } catch (err) {
      if (mountedRef.current) {
        setErrorMsg(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (mountedRef.current) setResettingHostKey(false);
    }
  };

  const dirEntries = entries.filter((e) => e.isDir);
  const isActionBusy = loading || saving || uploading || deleting || creatingDir || chmodBusy;

  return (
    <div className="flex flex-1 flex-col gap-2.5 p-3.5" data-testid="host-sftp-tab">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-1.5">
          <Button size="xs" variant="outline" disabled={loading || cwd === '/'} aria-label={t('host.sftp.up')} onClick={handleUp}>
            <ArrowUpIcon className="h-3 w-3" />
            <span>{t('host.sftp.up')}</span>
          </Button>
          <Input
            aria-label={t('host.sftp.pathAria')}
            value={pathInput}
            onChange={(e) => setPathInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') void loadDir(pathInput);
            }}
            className="mono h-7 min-w-[160px] flex-1 text-[12px]"
            data-testid="sftp-path-input"
          />
          <Button
            size="xs"
            variant="outline"
            disabled={loading}
            aria-label={t('host.sftp.refresh')}
            onClick={() => void loadDir(pathInput)}
          >
            <RefreshCwIcon className={`h-3 w-3 ${loading ? 'animate-spin' : ''}`} />
          </Button>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <input
            ref={fileInputRef}
            type="file"
            className="hidden"
            aria-label={t('host.sftp.upload')}
            data-testid="sftp-upload-input"
            onChange={(e) => void handleUpload(e)}
          />
          <Button
            size="xs"
            variant="outline"
            disabled={uploading}
            aria-label={t('host.sftp.upload')}
            onClick={() => fileInputRef.current?.click()}
          >
            {uploading ? <Loader2 className="h-3 w-3 animate-spin" /> : <UploadIcon className="h-3 w-3" />}
            <span>{t('host.sftp.upload')}</span>
          </Button>
          <Button
            size="xs"
            variant="outline"
            disabled={creatingDir}
            aria-label={t('host.sftp.newFolder')}
            data-testid="sftp-mkdir-btn"
            onClick={() => {
              setNewDirName('');
              setMkdirError('');
              setMkdirModalOpen(true);
            }}
          >
            <FolderPlusIcon className="h-3 w-3" />
            <span>{t('host.sftp.newFolder')}</span>
          </Button>
          <Button
            size="xs"
            variant="agent"
            aria-label={t('host.sftp.attachAgent')}
            data-testid="sftp-attach-agent-btn"
            onClick={handleAttach}
          >
            <BotIcon className="h-3 w-3" />
            <span>{t('host.sftp.attachAgent')}</span>
          </Button>
        </div>
      </div>

      {errorMsg && (
        <Alert variant="danger" className="items-center" data-testid="sftp-error-alert">
          <span className="min-w-0 flex-1 break-words">{errorMsg}</span>
          {isHostKeyMismatchError(errorMsg) && (
            <Button
              size="xs"
              variant="primary"
              disabled={resettingHostKey || loading}
              aria-label={t('host.hostKey.trustAndRetry')}
              data-testid="sftp-trust-new-key-btn"
              onClick={() => void handleTrustNewHostKey()}
            >
              {resettingHostKey ? (
                <Loader2 className="h-3 w-3 animate-spin" />
              ) : (
                <ShieldCheckIcon className="h-3 w-3" />
              )}
              <span>{t('host.hostKey.trustAndRetry')}</span>
            </Button>
          )}
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setErrorMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}
      {statusMsg && (
        <Alert variant="success" data-testid="sftp-status-alert">
          <span className="min-w-0 flex-1">{statusMsg}</span>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setStatusMsg('')}
          >
            <XIcon className="h-3.5 w-3.5" />
          </Button>
        </Alert>
      )}

      <div className="rh-sftp-split">
        <div className="flex flex-col rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2">
          <div className="mb-1.5 px-1 text-[11px] font-semibold text-[var(--rh-text-muted)]">
            {t('host.sftp.dirTree')}
          </div>
          <Tree aria-label={t('host.sftp.dirTree')}>
            <TreeItem
              selected={cwd === '/'}
              data-testid="sftp-bookmark-root"
              onClick={() => void loadDir('/')}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  void loadDir('/');
                }
              }}
            >
              <FolderIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span className="mono">/</span>
            </TreeItem>
            <TreeItem
              selected={cwd === '/etc/sing-box'}
              data-testid="sftp-bookmark-singbox"
              onClick={() => void loadDir('/etc/sing-box')}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  void loadDir('/etc/sing-box');
                }
              }}
            >
              <FolderIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
              <span className="mono truncate">/etc/sing-box</span>
            </TreeItem>
            {dirEntries.map((d) => (
              <TreeItem
                key={d.path}
                selected={cwd === d.path}
                onClick={() => void loadDir(d.path)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    void loadDir(d.path);
                  }
                }}
              >
                <FolderIcon className="h-3.5 w-3.5 text-[var(--rh-primary)]" />
                <span className="mono truncate">{stripCjkInMono(d.name)}</span>
              </TreeItem>
            ))}
          </Tree>
        </div>

        {/* File Table Dropzone */}
        <div
          className={`relative flex min-w-0 flex-col rounded-[var(--rh-radius-md)] border bg-[var(--rh-bg-surface)] transition-colors ${
            isDragOver
              ? 'border-[var(--rh-primary)] ring-2 ring-[var(--rh-primary-soft)]'
              : 'border-[var(--rh-border-default)]'
          }`}
          data-testid="sftp-dropzone"
          onDragEnter={handleDropZoneDragEnter}
          onDragOver={handleDropZoneDragOver}
          onDragLeave={handleDropZoneDragLeave}
          onDrop={handleDropZoneDrop}
        >
          {isDragOver && (
            <div
              className="pointer-events-none absolute inset-0 z-10 flex flex-col items-center justify-center gap-1.5 rounded-[var(--rh-radius-md)] bg-[var(--rh-bg-surface)]/90 backdrop-blur-[2px]"
              data-testid="sftp-drop-overlay"
            >
              <UploadIcon className="h-6 w-6 text-[var(--rh-primary)]" />
              <span className="text-[12.5px] font-medium text-[var(--rh-brand-text)]">
                {t('host.sftp.dropOverlayTitle')}
              </span>
              <span className="mono text-[11px] text-[var(--rh-text-muted)]">
                {stripCjkInMono(cwd)}
              </span>
            </div>
          )}

          {!loading && entries.length === 0 ? (
            <div
              className="flex flex-1 flex-col items-center justify-center gap-1.5 px-4 py-10 text-center text-[12px] text-[var(--rh-text-muted)]"
              data-testid="sftp-empty-dir"
            >
              <FolderIcon className="h-5 w-5 opacity-60" />
              <span>{t('host.sftp.emptyDir')}</span>
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('host.sftp.colName')}</TableHead>
                  <TableHead>{t('host.sftp.colSize')}</TableHead>
                  <TableHead>{t('host.sftp.colPerms')}</TableHead>
                  <TableHead>{t('host.sftp.colActions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map((item) => (
                  <TableRow
                    key={item.path}
                    className={selectedFile === item.path ? 'bg-[var(--rh-primary-soft)]' : undefined}
                  >
                    <TableCell>
                      <button
                        type="button"
                        aria-label={item.name}
                        onClick={() => {
                          if (item.isDir) void loadDir(item.path);
                          else requestOpenFile(item.path);
                        }}
                        className="mono flex cursor-pointer items-center gap-1.5 border-0 bg-transparent p-0 text-left text-[12px] text-[var(--rh-text-primary)] hover:underline"
                      >
                        {item.isDir ? (
                          <FolderIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-primary)]" />
                        ) : (
                          <FileTextIcon className="h-3.5 w-3.5 shrink-0 text-[var(--rh-text-muted)]" />
                        )}
                        <span className="truncate">{stripCjkInMono(item.name)}</span>
                      </button>
                    </TableCell>
                    <TableCell className="mono text-[11.5px] text-[var(--rh-text-muted)]">
                      {item.isDir ? '--' : `${item.size} B`}
                    </TableCell>
                    <TableCell
                      className="mono text-[11.5px] text-[var(--rh-text-muted)]"
                      data-testid={`sftp-mode-${item.name}`}
                    >
                      {stripCjkInMono(item.mode)}
                    </TableCell>
                    <TableCell>
                      {!item.isDir && (
                        <Menu>
                          <MenuTrigger
                            render={
                              <Button
                                size="icon"
                                variant="ghost"
                                disabled={isActionBusy}
                                className="h-6 w-6"
                                aria-label={t('host.sftp.fileActionsAria', { name: item.name })}
                                data-testid={`sftp-actions-${item.name}`}
                              >
                                <MoreVerticalIcon className="h-3.5 w-3.5" />
                              </Button>
                            }
                          />
                          <MenuPopup>
                            <MenuItem onClick={() => requestOpenFile(item.path)}>
                              <span>{t('host.sftp.edit')}</span>
                            </MenuItem>
                            <MenuItem onClick={() => void handleDownload(item.path)}>
                              <DownloadIcon className="h-3.5 w-3.5" />
                              <span>{t('host.sftp.download')}</span>
                            </MenuItem>
                            <MenuItem
                              data-testid={`sftp-chmod-action-${item.name}`}
                              onClick={() => openChmodDialog(item)}
                            >
                              <ShieldIcon className="h-3.5 w-3.5" />
                              <span>{t('host.sftp.chmodBtn')}</span>
                            </MenuItem>
                            <MenuItem
                              onClick={() =>
                                onAttachToAgent({
                                  hostIds: [host.id],
                                  prompt: `@${host.name}:${item.path}`,
                                })
                              }
                            >
                              <BotIcon className="h-3.5 w-3.5" />
                              <span>{t('host.sftp.attachAgent')}</span>
                            </MenuItem>
                            <MenuItem
                              variant="danger"
                              onClick={() => setDeleteTarget(item)}
                            >
                              <span>{t('host.sftp.delete')}</span>
                            </MenuItem>
                          </MenuPopup>
                        </Menu>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </div>

        {/* Remote Config Editor with Line Gutter, Shiki Highlight Preview & Pre-Save Validation */}
        <div className="flex min-w-0 flex-col gap-2 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] p-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--rh-border-subtle)] pb-2">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-[12px] font-semibold text-[var(--rh-text-primary)]">
                {t('host.sftp.editorTitle')}
              </span>
              {selectedFile && (
                <span className="mono truncate text-[11px] text-[var(--rh-text-muted)]">
                  {stripCjkInMono(selectedFile)}
                </span>
              )}
              {dirty && (
                <Badge variant="warning" data-testid="sftp-dirty-badge">
                  {t('host.sftp.unsaved')}
                </Badge>
              )}
              {selectedFile && !binaryNotice && syntaxCheck.applicable && syntaxCheck.valid && (
                <Badge
                  variant="success"
                  className="gap-1 px-1.5 py-0 text-[10px]"
                  data-testid="sftp-syntax-valid-badge"
                >
                  <CheckCircle2Icon className="h-2.5 w-2.5" />
                  <span>{t('host.sftp.syntaxValid')}</span>
                </Badge>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {selectedFile && !binaryNotice && (
                <div className="inline-flex rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] p-0.5">
                  <button
                    type="button"
                    aria-pressed={editorMode === 'edit'}
                    data-testid="sftp-editor-mode-edit"
                    onClick={() => setEditorMode('edit')}
                    className={`inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] px-1.5 py-0.5 text-[10.5px] font-medium transition-colors ${
                      editorMode === 'edit'
                        ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                        : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                    }`}
                  >
                    <Code2Icon className="h-3 w-3" />
                    <span>{t('host.sftp.editorModeEdit')}</span>
                  </button>
                  <button
                    type="button"
                    aria-pressed={editorMode === 'preview'}
                    data-testid="sftp-editor-mode-preview"
                    onClick={() => setEditorMode('preview')}
                    className={`inline-flex cursor-pointer items-center gap-1 rounded-[var(--rh-radius-sm)] px-1.5 py-0.5 text-[10.5px] font-medium transition-colors ${
                      editorMode === 'preview'
                        ? 'bg-[var(--rh-bg-surface)] text-[var(--rh-text-primary)] shadow-xs'
                        : 'text-[var(--rh-text-muted)] hover:text-[var(--rh-text-primary)]'
                    }`}
                  >
                    <EyeIcon className="h-3 w-3" />
                    <span>{t('host.sftp.editorModePreview')}</span>
                  </button>
                </div>
              )}
              <Button
                size="xs"
                variant="primary"
                disabled={!selectedFile || binaryNotice || saving}
                aria-label={t('host.sftp.saveWithBak')}
                data-testid="sftp-save-btn"
                onClick={handleRequestSave}
              >
                {saving ? <Loader2 className="h-3 w-3 animate-spin" /> : <SaveIcon className="h-3 w-3" />}
                <span>{t('host.sftp.saveWithBak')}</span>
              </Button>
            </div>
          </div>

          {selectedFile && !binaryNotice && syntaxCheck.applicable && !syntaxCheck.valid && (
            <Alert variant="danger" className="py-1.5 text-[11px]" data-testid="sftp-editor-syntax-error">
              <AlertTriangleIcon className="h-3.5 w-3.5 shrink-0" />
              <div className="min-w-0 flex-1">
                <span className="font-semibold">{t('host.sftp.syntaxErrorTitle')}</span>
                {syntaxCheck.line && (
                  <span className="mono ml-1.5 rounded bg-[var(--rh-danger-soft)] px-1 py-0.5 text-[10px]">
                    L{syntaxCheck.line}
                  </span>
                )}
                {syntaxCheck.message && (
                  <span className="ml-1.5 break-words">{syntaxCheck.message}</span>
                )}
              </div>
            </Alert>
          )}

          {!selectedFile ? (
            <div className="py-10 text-center text-[12px] text-[var(--rh-text-muted)]">
              {t('host.sftp.selectPrompt')}
            </div>
          ) : binaryNotice ? (
            <Alert variant="warning" data-testid="sftp-binary-notice">
              {t('host.sftp.binaryNotice')}
            </Alert>
          ) : editorMode === 'preview' ? (
            <div
              className="max-h-[320px] flex-1 overflow-auto rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-terminal)] p-2.5 text-[12px] leading-[1.5] text-[var(--rh-term-fg)]"
              data-testid="sftp-editor-preview"
            >
              {(highlightedLines ?? editorText.split('\n').map((line) => [{ content: line, offset: 0 } as ThemedToken])).map(
                (tokens, lineIdx) => (
                  <div key={lineIdx} className="flex items-start gap-2.5 whitespace-pre">
                    <span className="mono w-7 shrink-0 select-none text-right text-[10.5px] text-[var(--rh-term-muted)]">
                      {lineIdx + 1}
                    </span>
                    <span className="min-w-0 flex-1">
                      {tokens.length === 0 ? (
                        ' '
                      ) : (
                        tokens.map((tok, tokIdx) => {
                          const tokenHasCjk = hasCjk(tok.content);
                          return (
                            <span
                              key={tokIdx}
                              className={tokenHasCjk ? undefined : 'mono'}
                              style={{
                                color: tok.color || undefined,
                                ...(tokenHasCjk ? { fontFamily: 'var(--rh-font-sans)' } : {}),
                              }}
                            >
                              {tokenHasCjk ? tok.content : stripCjkInMono(tok.content)}
                            </span>
                          );
                        })
                      )}
                    </span>
                  </div>
                ),
              )}
            </div>
          ) : (
            <div className="flex min-h-[260px] flex-1 overflow-hidden rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-input)] focus-within:border-[var(--rh-primary)] focus-within:ring-2 focus-within:ring-[var(--rh-primary-border)]">
              <div
                ref={editorGutterRef}
                aria-hidden="true"
                data-testid="sftp-editor-gutter"
                className="mono w-9 shrink-0 select-none overflow-hidden border-r border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/70 px-1.5 py-2 text-right text-[11px] leading-[1.5] text-[var(--rh-text-muted)]"
              >
                {Array.from({ length: lineCount }, (_, idx) => (
                  <div key={idx}>{idx + 1}</div>
                ))}
              </div>
              <Textarea
                rows={14}
                aria-label={selectedFile}
                value={editorText}
                onChange={(e) => setEditorText(e.target.value)}
                onScroll={(e) => {
                  if (editorGutterRef.current) {
                    editorGutterRef.current.scrollTop = e.currentTarget.scrollTop;
                  }
                }}
                className="mono min-h-[260px] flex-1 resize-none border-0 bg-transparent px-2.5 py-2 text-[12px] leading-[1.5] focus:ring-0"
                data-testid="sftp-editor-textarea"
              />
            </div>
          )}
        </div>
      </div>

      {/* Compact Real-Time Transfer Progress Bar (sftp:progress) */}
      {transferProgress && (
        <div
          className="flex items-center gap-3 rounded-[var(--rh-radius-md)] border border-[var(--rh-border-default)] bg-[var(--rh-bg-surface)] px-3 py-2 text-[11.5px]"
          data-testid="sftp-transfer-progress"
        >
          <span className="shrink-0 font-medium text-[var(--rh-text-primary)]">
            {transferProgress.done
              ? t('host.sftp.progressDone')
              : transferProgress.direction === 'download'
                ? t('host.sftp.progressDownloading')
                : t('host.sftp.progressUploading')}
          </span>
          <span className="truncate text-[var(--rh-text-secondary)]" title={transferProgress.remotePath}>
            {transferProgress.fileName || transferProgress.remotePath}
          </span>
          <div className="min-w-[100px] flex-1">
            <Progress
              value={Math.min(100, Math.max(0, Math.round(transferProgress.percent)))}
              variant={transferProgress.error ? 'danger' : 'default'}
              aria-label={transferProgress.fileName || 'SFTP transfer progress'}
            />
          </div>
          <span className="mono shrink-0 tabular-nums text-[11px] text-[var(--rh-text-muted)]">
            {Math.min(100, Math.max(0, Math.round(transferProgress.percent)))}% |{' '}
            {formatByteSize(transferProgress.bytesSent)}/{formatByteSize(transferProgress.totalBytes)}
          </span>
          <Button
            size="icon"
            variant="ghost"
            className="h-5 w-5"
            aria-label={t('core.agent.drawer.close')}
            onClick={() => setTransferProgress(null)}
          >
            <XIcon className="h-3 w-3" />
          </Button>
        </div>
      )}

      {/* Chmod Permissions Dialog */}
      <Dialog
        open={Boolean(chmodTarget)}
        onOpenChange={(open) => {
          if (!open && !chmodBusy) {
            setChmodTarget(null);
            setChmodError('');
          }
        }}
      >
        <DialogPopup
          showCloseButton={!chmodBusy}
          closeLabel={t('host.add.cancel')}
          className="max-w-[440px]"
          data-testid="sftp-chmod-dialog"
        >
          <DialogHeader>
            <DialogTitle className="flex items-center gap-1.5">
              <ShieldIcon className="h-4 w-4 text-[var(--rh-primary)]" />
              <span>{t('host.sftp.chmodTitle')}</span>
            </DialogTitle>
            <DialogDescription>{t('host.sftp.chmodDesc')}</DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleApplyChmod(e)}>
            <div className="flex flex-col gap-3 p-4">
              {chmodTarget && (
                <div className="mono truncate rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px] text-[var(--rh-text-primary)]">
                  {stripCjkInMono(chmodTarget.path)}
                </div>
              )}

              {chmodError && (
                <Alert variant="danger" data-testid="sftp-chmod-error">
                  {chmodError}
                </Alert>
              )}

              <div className="flex flex-wrap items-end justify-between gap-2">
                <label className="flex flex-col gap-1 text-[11.5px] text-[var(--rh-text-secondary)]">
                  <span>{t('host.sftp.chmodOctalLabel')}</span>
                  <Input
                    aria-label={t('host.sftp.chmodOctalLabel')}
                    value={chmodOctal}
                    onChange={(e) => {
                      setChmodOctal(e.target.value);
                      setChmodError('');
                    }}
                    className="mono h-8 w-28 text-[12.5px]"
                    placeholder="0644"
                    data-testid="sftp-chmod-octal-input"
                  />
                </label>
                <div className="flex items-center gap-1.5">
                  {CHMOD_PRESETS.map((preset) => (
                    <Button
                      key={preset}
                      type="button"
                      size="xs"
                      variant={chmodOctal.trim() === preset ? 'primary' : 'outline'}
                      className="mono"
                      data-testid={`sftp-chmod-preset-${preset}`}
                      onClick={() => {
                        setChmodOctal(preset);
                        setChmodError('');
                      }}
                    >
                      {preset}
                    </Button>
                  ))}
                </div>
              </div>

              {!isChmodValid && !chmodError && (
                <div className="text-[11px] text-[var(--rh-danger)]" data-testid="sftp-chmod-invalid-hint">
                  {t('host.sftp.chmodErrInvalid')}
                </div>
              )}

              <div className="grid grid-cols-4 items-center gap-2 rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)]/50 p-2.5 text-[11.5px]">
                <span className="font-medium text-[var(--rh-text-muted)]" />
                <span className="text-center font-medium text-[var(--rh-text-secondary)]">
                  {t('host.sftp.chmodRead')}
                </span>
                <span className="text-center font-medium text-[var(--rh-text-secondary)]">
                  {t('host.sftp.chmodWrite')}
                </span>
                <span className="text-center font-medium text-[var(--rh-text-secondary)]">
                  {t('host.sftp.chmodExec')}
                </span>

                {(
                  [
                    { key: 'owner' as const, label: t('host.sftp.chmodOwner') },
                    { key: 'group' as const, label: t('host.sftp.chmodGroup') },
                    { key: 'other' as const, label: t('host.sftp.chmodOther') },
                  ] as const
                ).map((row) => {
                  const groupBits = chmodPermBits?.[row.key] ?? { r: false, w: false, x: false };
                  return (
                    <div key={row.key} className="contents">
                      <span className="font-medium text-[var(--rh-text-primary)]">{row.label}</span>
                      {(['r', 'w', 'x'] as const).map((bit) => (
                        <div key={bit} className="flex justify-center">
                          <Checkbox
                            checked={groupBits[bit]}
                            aria-label={`${row.label} ${bit}`}
                            data-testid={`sftp-chmod-${row.key}-${bit}`}
                            onCheckedChange={() => toggleChmodBit(row.key, bit)}
                          />
                        </div>
                      ))}
                    </div>
                  );
                })}
              </div>
            </div>
            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={chmodBusy}
                onClick={() => setChmodTarget(null)}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                variant="primary"
                disabled={chmodBusy || !isChmodValid}
                data-testid="sftp-chmod-apply-btn"
              >
                {chmodBusy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('host.sftp.chmodApplyBtn')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Save with .bak Dialog */}
      <Dialog open={confirmBakOpen} onOpenChange={(o) => !saving && setConfirmBakOpen(o)}>
        <DialogPopup
          showCloseButton={!saving}
          closeLabel={t('host.add.cancel')}
          className="max-w-[460px]"
          data-testid="sftp-bak-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('host.sftp.confirmBakTitle')}</DialogTitle>
            <DialogDescription>{t('host.sftp.confirmBakDesc')}</DialogDescription>
          </DialogHeader>
          <div className="p-4">
            <div className="rh-term">
              <pre>
                {stripCjkInMono(selectedFile)} -&gt; {stripCjkInMono(selectedFile)}.bak
              </pre>
            </div>
          </div>
          <DialogFooter>
            <Button
              size="sm"
              variant="outline"
              disabled={saving}
              aria-label={t('host.add.cancel')}
              data-testid="sftp-bak-cancel-btn"
              onClick={() => setConfirmBakOpen(false)}
            >
              {t('host.add.cancel')}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={saving}
              aria-label={t('host.sftp.confirmSave')}
              data-testid="sftp-bak-confirm-btn"
              onClick={() => void handleSaveConfirmed()}
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t('host.sftp.confirmSave')}
            </Button>
          </DialogFooter>
        </DialogPopup>
      </Dialog>

      {/* New Folder Dialog */}
      <Dialog
        open={mkdirModalOpen}
        onOpenChange={(o) => {
          if (!creatingDir) {
            setMkdirModalOpen(o);
            if (!o) {
              setNewDirName('');
              setMkdirError('');
            }
          }
        }}
      >
        <DialogPopup
          showCloseButton={!creatingDir}
          closeLabel={t('host.add.cancel')}
          className="max-w-[420px]"
          data-testid="sftp-mkdir-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('host.sftp.mkdirTitle')}</DialogTitle>
            <DialogDescription>
              {t('host.sftp.mkdirDesc', { dir: cwd })}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleCreateFolderSubmit(e)}>
            <div className="flex flex-col gap-2.5 p-4">
              {mkdirError && (
                <Alert variant="danger" data-testid="sftp-mkdir-error">
                  {mkdirError}
                </Alert>
              )}
              <Input
                autoFocus
                aria-label={t('host.sftp.mkdirInputLabel')}
                placeholder="new-folder"
                value={newDirName}
                onChange={(e) => setNewDirName(e.target.value)}
                className="mono"
                data-testid="sftp-mkdir-input"
              />
            </div>
            <DialogFooter>
              <Button
                size="sm"
                variant="outline"
                disabled={creatingDir}
                onClick={() => setMkdirModalOpen(false)}
              >
                {t('host.add.cancel')}
              </Button>
              <Button
                size="sm"
                type="submit"
                variant="primary"
                disabled={creatingDir || !newDirName.trim()}
                data-testid="sftp-mkdir-confirm-btn"
              >
                {creatingDir && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t('host.sftp.newFolder')}
              </Button>
            </DialogFooter>
          </form>
        </DialogPopup>
      </Dialog>

      {/* Delete Remote File Confirmation */}
      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) setDeleteTarget(null);
        }}
        title={t('host.sftp.deleteConfirmTitle')}
        description={t('host.sftp.deleteConfirmDesc')}
        detail={
          deleteTarget ? (
            <div className="mono rounded-[var(--rh-radius-sm)] border border-[var(--rh-border-subtle)] bg-[var(--rh-bg-subtle)] px-2.5 py-1.5 text-[11.5px]">
              {stripCjkInMono(deleteTarget.path)}
            </div>
          ) : null
        }
        confirmLabel={t('host.sftp.delete')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        busy={deleting}
        onConfirm={handleConfirmDelete}
        testId="sftp-delete-confirm"
      />

      {/* Discard Unsaved Changes Confirmation */}
      <ConfirmDialog
        open={Boolean(pendingSwitchFile)}
        onOpenChange={(open) => {
          if (!open) setPendingSwitchFile(null);
        }}
        title={t('host.sftp.discardTitle')}
        description={t('host.sftp.discardDesc')}
        confirmLabel={t('host.sftp.discardConfirm')}
        cancelLabel={t('host.add.cancel')}
        confirmVariant="danger"
        onConfirm={() => {
          const next = pendingSwitchFile;
          setPendingSwitchFile(null);
          if (next) void openFileNow(next);
        }}
        testId="sftp-discard-confirm"
      />
    </div>
  );
}
