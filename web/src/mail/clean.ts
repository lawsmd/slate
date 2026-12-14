// A message's HTML, made safe to show.
//
// DOMPurify parses the HTML into a document that loads and runs nothing, and
// takes out what a message has no business holding: scripts, frames, forms,
// event handlers. What it keeps is then changed here, still in that
// document, so that showing it asks no server for anything:
//
//   - A link keeps its address in `data-sl-href` and gets `#` as its `href`.
//     The browser connects to a link's server when the mouse button goes
//     down on it, before any script hears of the click.
//   - A picture's address goes to a list. The page asks the host for each
//     picture and shows what the host sends.

import DOMPurify from "dompurify";
import { declarations, sheet, type Named } from "./css";

/** One picture a message shows. */
export interface Picture {
  /** The address as the message has it: `cid:`, `data:` or `http(s):`. */
  url: string;
  /** Whether the address is on the web. Such a picture is shown only when the host allows it. */
  remote: boolean;
  /** Shows the picture, given a `data:` address the host sent. */
  set(src: string): void;
}

export interface Cleaned {
  /** The message's `html` element, in a document of its own. */
  root: HTMLElement;
  /** The document type the message declares, or "" for none. */
  doctype: string;
  pictures: Picture[];
}

/** A transparent picture one pixel wide, shown where a picture is waited for. */
export const blank = "data:image/gif;base64,R0lGODlhAQABAAAAACH5BAEKAAEALAAAAAABAAEAAAICTAEAOw==";

/** The most pictures asked for. A message with more shows the first ones. */
const mostPictures = 400;

/** Elements a message is shown without. Their text stays. */
const forbidden = [
  "form", "input", "button", "select", "option", "optgroup", "textarea", "datalist", "output",
  "video", "audio", "source", "track", "canvas", "template", "marquee", "meter", "progress", "slot",
];

/** Tells an address on the web from one inside the message. Null is an address that names neither. */
function kind(url: string): "local" | "remote" | null {
  const u = url.trim();
  if (/^cid:/i.test(u) || /^data:image\//i.test(u)) return "local";
  if (/^https?:\/\//i.test(u) || u.startsWith("//")) return "remote";
  return null;
}

/** The address of the first picture in a `srcset`. */
function firstOf(srcset: string): string {
  return srcset.trim().split(/\s+/)[0]?.replace(/,$/, "") ?? "";
}

/** The style sheets are rewritten while DOMPurify walks the document: see the hook. */
let naming: Named = () => "--sl-none";

DOMPurify.addHook("beforeSanitizeElements", (node) => {
  // DOMPurify drops a style element whose text holds anything like a tag,
  // and the "<!--" that Outlook and Word put around their CSS is one. The
  // rewritten sheet holds none.
  if (node.nodeName === "STYLE") node.textContent = sheet(node.textContent ?? "", naming);
});

/** Returns a message's HTML as a document that is safe to show, and the pictures it wants. */
export function clean(html: string): Cleaned {
  const pictures: Picture[] = [];
  const want = (url: string, set: (src: string) => void): boolean => {
    const k = kind(url);
    if (!k || pictures.length >= mostPictures) return false;
    pictures.push({ url: url.trim().startsWith("//") ? "https:" + url.trim() : url.trim(), remote: k === "remote", set });
    return true;
  };

  // A picture named in CSS is shown through a custom property of the root.
  const properties = new Map<string, string>();
  naming = (url) => {
    let name = properties.get(url);
    if (!name) {
      name = `--sl-u${properties.size}`;
      properties.set(url, name);
    }
    return name;
  };

  const root = DOMPurify.sanitize(html, {
    WHOLE_DOCUMENT: true,
    RETURN_DOM: true,
    USE_PROFILES: { html: true },
    FORBID_TAGS: forbidden,
    FORBID_ATTR: ["ping", "action", "formaction", "poster", "usemap", "contenteditable", "autofocus", "tabindex"],
    ALLOW_DATA_ATTR: false, // the data-sl- attributes below are the page's own
  }) as unknown as HTMLElement;

  for (const el of root.querySelectorAll<HTMLElement>("[style]")) declarations(el.style, naming);

  for (const a of root.querySelectorAll("a[href], area[href]")) {
    const href = (a.getAttribute("href") ?? "").trim();
    a.setAttribute("data-sl-href", href);
    a.setAttribute("href", "#");
    for (const name of ["target", "download", "rel"]) a.removeAttribute(name);
  }

  for (const img of root.querySelectorAll("img")) {
    const src = img.getAttribute("src") || firstOf(img.getAttribute("srcset") ?? "");
    for (const name of ["srcset", "sizes", "loading", "crossorigin", "referrerpolicy"]) img.removeAttribute(name);
    // A picture one pixel large shows nothing and tells its sender the message was opened.
    const tiny = (name: string) => /^[01](px)?$/.test((img.getAttribute(name) ?? "").trim());
    if (tiny("width") && tiny("height")) {
      img.remove();
      continue;
    }
    img.setAttribute("src", blank);
    // The blank picture is square. Until the message's own picture is in,
    // the place it takes has the shape its width and height attributes give.
    const [w, h] = ["width", "height"].map((name) => Number(img.getAttribute(name)));
    const shaped = w > 0 && h > 0 && !img.style.aspectRatio;
    if (
      want(src, (to) => {
        img.setAttribute("src", to);
        img.removeAttribute("data-sl-wait");
        if (shaped) img.style.aspectRatio = "";
        if (!img.getAttribute("style")) img.removeAttribute("style");
      })
    ) {
      img.setAttribute("data-sl-wait", kind(src) === "remote" ? "remote" : "");
      if (shaped) img.style.aspectRatio = `${w} / ${h}`;
    }
  }

  for (const el of root.querySelectorAll<HTMLElement>("[background]")) {
    const url = el.getAttribute("background") ?? "";
    el.removeAttribute("background");
    want(url, (to) => {
      el.style.backgroundImage = `url("${to}")`;
    });
  }

  for (const [url, name] of properties) {
    want(url, (to) => root.style.setProperty(name, `url("${to}")`));
  }

  return { root, doctype: doctypeOf(root.ownerDocument), pictures };
}

/** The document type a message declares, written out again from its parts. */
function doctypeOf(doc: Document): string {
  const t = doc.doctype;
  if (!t || t.name.toLowerCase() !== "html") return "";
  const safe = /^[\w\s./:+-]*$/;
  if (!safe.test(t.publicId) || !safe.test(t.systemId)) return "<!doctype html>";
  if (t.publicId) return `<!DOCTYPE html PUBLIC "${t.publicId}"${t.systemId ? ` "${t.systemId}"` : ""}>`;
  return "<!doctype html>";
}
