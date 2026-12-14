// The style sheets and style attributes of a message, rewritten so that
// they load nothing and move nothing.
//
// A message's CSS names pictures with `url()`. Each one is replaced by a
// custom property with no value, such as `var(--sl-u3, none)`, and the page
// gives the property a value once the host has sent the picture. The browser
// reads the CSS and writes it out again, so what is kept is in its own
// spelling: no comment, no markup and no rule the page did not see.

/** Gives the custom property that stands for a picture's address. */
export type Named = (url: string) => string;

/** A `url()` as the browser writes it out, or as a style attribute may hold it. */
const urlToken = /url\(\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|([^)]*))\s*\)/gi;

/** The text a CSS string or address stands for. */
function unescape(text: string): string {
  return text.replace(/\\(?:([0-9a-f]{1,6})\s?|([^]))/gi, (_, hex: string | undefined, char: string | undefined) =>
    hex ? String.fromCodePoint(Math.min(parseInt(hex, 16), 0x10ffff) || 0xfffd) : (char ?? ""),
  );
}

/**
 * Rewrites the declarations of one rule or one style attribute, in place.
 * Animations and transitions go, because a picture that moves is drawn in
 * the terminal again with every step. An element fixed to the window is put
 * back in the text.
 */
export function declarations(style: CSSStyleDeclaration, named: Named): void {
  for (const name of Array.from(style)) {
    const value = style.getPropertyValue(name);
    if (/^(-webkit-)?(animation|transition)/.test(name) || name === "behavior" || name === "-moz-binding") {
      style.removeProperty(name);
      continue;
    }
    if (name === "position" && /fixed|sticky/i.test(value)) {
      style.setProperty(name, "static", style.getPropertyPriority(name));
      continue;
    }
    if (!/url\(|image-set\(|image\(/i.test(value)) continue;
    if (name === "cursor" || /image-set\(|image\(/i.test(value)) {
      style.removeProperty(name);
      continue;
    }
    const held = value.replace(urlToken, (_, a?: string, b?: string, c?: string) => {
      const url = unescape(a ?? b ?? (c ?? "").trim());
      return `var(${named(url)}, none)`;
    });
    style.setProperty(name, held, style.getPropertyPriority(name));
    // A value the browser will not take back as rewritten is dropped.
    if (/url\(/i.test(style.getPropertyValue(name))) style.removeProperty(name);
  }
}

interface Grouping {
  cssRules: CSSRuleList;
  deleteRule(index: number): void;
}

/** Rewrites the rules of a sheet or of a group in it, and drops those of a kind not known to be harmless. */
function rules(group: Grouping, named: Named, depth: number): void {
  for (let i = group.cssRules.length - 1; i >= 0; i--) {
    const rule = group.cssRules[i];
    if (rule instanceof CSSStyleRule) {
      declarations(rule.style, named);
      if (rule.cssRules?.length) rules(rule, named, depth + 1);
    } else if (
      depth < 8 &&
      (rule instanceof CSSMediaRule ||
        rule instanceof CSSSupportsRule ||
        rule instanceof CSSLayerBlockRule ||
        rule instanceof CSSContainerRule)
    ) {
      rules(rule, named, depth + 1);
    } else if (!(rule instanceof CSSLayerStatementRule)) {
      // @import, @font-face, @keyframes, @namespace, @page and what comes later.
      group.deleteRule(i);
    }
  }
}

/** The longest sheet read. A longer one is left out whole. */
const longest = 2 * 1024 * 1024;

/** Returns the text of a style sheet with nothing in it that loads, moves or is markup. */
export function sheet(text: string, named: Named): string {
  if (text.length > longest) return "";
  const parsed = new CSSStyleSheet();
  try {
    parsed.replaceSync(text);
    rules(parsed, named, 0);
  } catch {
    return "";
  }
  const out = Array.from(parsed.cssRules, (rule) => rule.cssText).join("\n");
  // A "<" can stand in a string, as in `content: "<b>"`. Written as an
  // escape it is the same string, and the sheet holds nothing that reads as
  // a tag where it is put into the document.
  return out.replaceAll("<", "\\3c ");
}
