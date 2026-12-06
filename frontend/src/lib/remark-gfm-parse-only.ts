import { gfmFromMarkdown } from 'mdast-util-gfm';
import { gfm, type Options } from 'micromark-extension-gfm';

interface UnifiedData {
  micromarkExtensions?: unknown[];
  fromMarkdownExtensions?: unknown[];
}

interface UnifiedProcessorLike {
  data(): UnifiedData;
}

const emptyOptions: Options = {};

/**
 * Parse-only drop-in replacement for `remark-gfm`.
 *
 * Upstream `remark-gfm` unconditionally pushes `gfmToMarkdown(options)` for
 * `remark-stringify`, dragging `mdast-util-to-markdown` + `markdown-table`
 * (~100 KB source) into a pure rendering pipeline that never stringifies MDAST.
 * All GFM parsing extensions (tables, tasklists, strikethrough, autolink
 * literals, footnotes) remain identical.
 */
export default function remarkGfmParseOnly(
  this: UnifiedProcessorLike,
  options?: Options | null,
): undefined {
  const settings = options || emptyOptions;
  const data = this.data();
  const micromarkExtensions =
    data.micromarkExtensions || (data.micromarkExtensions = []);
  const fromMarkdownExtensions =
    data.fromMarkdownExtensions || (data.fromMarkdownExtensions = []);

  micromarkExtensions.push(gfm(settings));
  fromMarkdownExtensions.push(gfmFromMarkdown());
  return undefined;
}
