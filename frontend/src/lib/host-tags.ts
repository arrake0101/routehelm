export type AutoTagDim = 'net_env' | 'ip_type' | 'ip_risk' | 'unlock' | 'speed' | 'probe';
export type AutoTagTone = 'success' | 'primary' | 'warn' | 'danger' | 'neutral';

export interface AutoTagEntry {
  value: string;
  labelZh: string;
  labelEn: string;
  tone: AutoTagTone;
  source: string;
  updatedAt: string;
}

export interface HostAutoTags {
  dims: Partial<Record<AutoTagDim, AutoTagEntry>> & Record<string, AutoTagEntry | undefined>;
  muted: string[];
}

export interface ActiveAutoTagItem {
  dim: AutoTagDim | string;
  entry: AutoTagEntry;
  label: string;
  muted: boolean;
}

export interface HostDisplayTag {
  label: string;
  isAuto: boolean;
  dim?: string;
  value?: string;
  tone: AutoTagTone;
  source?: string;
  updatedAt?: string;
}

export const AUTO_TAG_DIM_ORDER: AutoTagDim[] = [
  'probe',
  'ip_type',
  'ip_risk',
  'unlock',
  'speed',
  'net_env',
];

const AUTO_TAGS_PARSE_CACHE_MAX = 256;
const autoTagsParseCache = new Map<string, HostAutoTags>();

function cloneParsedAutoTags(src: HostAutoTags): HostAutoTags {
  return {
    dims: { ...src.dims },
    muted: [...src.muted],
  };
}

/** Safely parse `HostRecord.autoTagsJson` into canonical `{ dims, muted }` (bounded string-keyed parse cache). */
export function parseHostAutoTags(autoTagsJson?: string | null): HostAutoTags {
  if (!autoTagsJson || typeof autoTagsJson !== 'string') {
    return { dims: {}, muted: [] };
  }
  const hit = autoTagsParseCache.get(autoTagsJson);
  if (hit) {
    return cloneParsedAutoTags(hit);
  }
  try {
    const parsed = JSON.parse(autoTagsJson) as {
      dims?: Record<string, Partial<AutoTagEntry> | null>;
      muted?: unknown[];
    };
    const dims: Record<string, AutoTagEntry | undefined> = {};
    if (parsed && typeof parsed === 'object' && parsed.dims && typeof parsed.dims === 'object') {
      for (const [k, raw] of Object.entries(parsed.dims)) {
        const dim = k.trim();
        if (!dim || !raw || typeof raw !== 'object') continue;
        const value = String(raw.value || '').trim();
        const labelZh = String(raw.labelZh || raw.labelEn || value).trim();
        const labelEn = String(raw.labelEn || raw.labelZh || value).trim();
        if (!value && !labelZh) continue;
        const rawTone = String(raw.tone || 'neutral').trim();
        const tone: AutoTagTone =
          rawTone === 'success' ||
          rawTone === 'primary' ||
          rawTone === 'warn' ||
          rawTone === 'danger'
            ? rawTone
            : 'neutral';
        dims[dim] = {
          value: value || labelEn.toLowerCase(),
          labelZh,
          labelEn,
          tone,
          source: String(raw.source || '').trim(),
          updatedAt: String(raw.updatedAt || '').trim(),
        };
      }
    }
    const muted = Array.isArray(parsed?.muted)
      ? Array.from(
          new Set(
            parsed.muted
              .map((item) => String(item).trim())
              .filter(Boolean),
          ),
        )
      : [];
    const result: HostAutoTags = { dims, muted };
    if (autoTagsParseCache.size >= AUTO_TAGS_PARSE_CACHE_MAX) {
      const oldestKey = autoTagsParseCache.keys().next().value;
      if (oldestKey !== undefined) autoTagsParseCache.delete(oldestKey);
    }
    autoTagsParseCache.set(autoTagsJson, result);
    return cloneParsedAutoTags(result);
  } catch {
    return { dims: {}, muted: [] };
  }
}

function orderedAutoTagDims(dims: Record<string, AutoTagEntry | undefined>): string[] {
  const known = AUTO_TAG_DIM_ORDER.filter((d) => Boolean(dims[d]));
  const extra = Object.keys(dims)
    .filter((d) => dims[d] && !(AUTO_TAG_DIM_ORDER as string[]).includes(d))
    .sort((a, b) => a.localeCompare(b));
  return [...known, ...extra];
}

/** Return ALL auto-tag entries (including muted ones) ordered by priority for detail/edit views. */
export function getAllAutoTags(
  autoTagsJson?: string | null,
  locale = 'zh-CN',
): ActiveAutoTagItem[] {
  const parsed = parseHostAutoTags(autoTagsJson);
  const mutedSet = new Set(parsed.muted);
  const isEn = locale.toLowerCase().startsWith('en');
  return orderedAutoTagDims(parsed.dims).map((dim) => {
    const entry = parsed.dims[dim]!;
    return {
      dim,
      entry,
      label: isEn ? entry.labelEn || entry.labelZh : entry.labelZh || entry.labelEn,
      muted: mutedSet.has(dim),
    };
  });
}

/** Return ONLY active (unmuted) auto-tag entries ordered by priority. */
export function getActiveAutoTags(
  autoTagsJson?: string | null,
  locale = 'zh-CN',
): ActiveAutoTagItem[] {
  return getAllAutoTags(autoTagsJson, locale).filter((item) => !item.muted);
}

/** Return lowercased union of manual tags + active auto-tag `value`/`labelZh`/`labelEn` for dynamic host matching. */
export function getHostMergedTagTokens(
  tagsJson?: string | null,
  autoTagsJson?: string | null,
): string[] {
  const tokens = new Set<string>();
  if (tagsJson && typeof tagsJson === 'string') {
    try {
      const parsed = JSON.parse(tagsJson);
      if (Array.isArray(parsed)) {
        for (const item of parsed) {
          const clean = String(item).trim().toLowerCase();
          if (clean) tokens.add(clean);
        }
      }
    } catch {
      // Ignore malformed tagsJson
    }
  }
  for (const item of getActiveAutoTags(autoTagsJson, 'zh-CN')) {
    if (item.entry.value) tokens.add(item.entry.value.trim().toLowerCase());
    if (item.entry.labelZh) tokens.add(item.entry.labelZh.trim().toLowerCase());
    if (item.entry.labelEn) tokens.add(item.entry.labelEn.trim().toLowerCase());
  }
  return Array.from(tokens);
}

/** Return merged display tags (active auto tags + manual tags, deduplicated by lowercased label). */
export function getHostDisplayTags(
  tagsJson?: string | null,
  autoTagsJson?: string | null,
  locale = 'zh-CN',
): HostDisplayTag[] {
  const out: HostDisplayTag[] = [];
  const seen = new Set<string>();
  for (const item of getActiveAutoTags(autoTagsJson, locale)) {
    const key = item.label.trim().toLowerCase();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push({
      label: item.label,
      isAuto: true,
      dim: item.dim,
      value: item.entry.value,
      tone: item.entry.tone,
      source: item.entry.source,
      updatedAt: item.entry.updatedAt,
    });
  }
  if (tagsJson && typeof tagsJson === 'string') {
    try {
      const parsed = JSON.parse(tagsJson);
      if (Array.isArray(parsed)) {
        for (const raw of parsed) {
          const label = String(raw).trim();
          const key = label.toLowerCase();
          if (!label || seen.has(key)) continue;
          seen.add(key);
          out.push({
            label,
            isAuto: false,
            tone: 'neutral',
          });
        }
      }
    } catch {
      // Ignore malformed tagsJson
    }
  }
  return out;
}
