// Widths of what a line shows before its text, for the hanging indent in live.ts.

const cache = new Map<string, number>();
let box: HTMLElement | null = null;

/**
 * The width, in em of the editor's font, of what `fill` puts in an empty
 * line. `key` names the content: a width is measured once per key. The
 * answer is 0 where nothing can be measured, as in a test with no page.
 */
export function measure(key: string, fill: (line: HTMLElement) => void): number {
  const known = cache.get(key);
  if (known !== undefined) return known;
  const root = typeof document === "undefined" ? null : document.getElementById("root");
  if (!root) return 0;
  if (!box) {
    box = document.createElement("div");
    box.className = "sl-measure";
  }
  if (!box.isConnected) root.append(box);
  box.textContent = "";
  fill(box);
  const size = parseFloat(getComputedStyle(box).fontSize);
  const width = box.getBoundingClientRect().width;
  box.textContent = "";
  if (!(size > 0) || !(width > 0)) return 0;
  cache.set(key, width / size);
  return width / size;
}

/** Drops the measured widths. For a change of font. */
export function forget(): void {
  cache.clear();
}
