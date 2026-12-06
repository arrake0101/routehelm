/**
 * Zero-dependency noop shim for `rehype-harden`.
 *
 * `streamdown` unconditionally imports `harden` solely to populate
 * `defaultRehypePlugins.harden`. RouteHelm's `MarkdownMessage` explicitly
 * passes `rehypePlugins={[defaultRehypePlugins.sanitize]}` and
 * `urlTransform={sanitizeMarkdownUrl}`, so `rehype-harden` is never invoked.
 */
export function harden(): undefined {
  return undefined;
}
