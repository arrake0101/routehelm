/**
 * Zero-dependency noop shim for `rehype-raw` (`parse5` + `hast-util-raw` + `entities`).
 *
 * `streamdown` unconditionally imports `rehype-raw` solely to populate its
 * `defaultRehypePlugins.raw` map entry. RouteHelm's `MarkdownMessage` explicitly
 * passes `rehypePlugins={[defaultRehypePlugins.sanitize]}` and handles safe
 * `<details><summary>` / `<kbd>` without `parse5`, saving ~180 KB raw from
 * `vendor-markdown` and the Go embedded binary.
 */
export default function rehypeRawNoop(): undefined {
  return undefined;
}
