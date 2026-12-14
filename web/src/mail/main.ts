// The mail viewer's page. It shows one message at a time, read-only, in a
// frame whose sandbox runs no script. The message is cleaned first (see
// clean.ts) and its nodes are moved into the frame as they are, without
// being written out and parsed again. This page can read the frame, hear
// its events and scroll it; the message can do nothing to this page.
//
// The page loads nothing from anywhere. Its policy, which the frame
// inherits, allows only pictures held as `data:` addresses, and the host
// sends those: see pictures below.

import { notifyHost, requestHost, resolveHost } from "../host";
import { clean, type Picture } from "./clean";
import { plain } from "./plain";

/** One message as the host gives it. */
interface Message {
  /** Counts the messages shown. The host drops an answer for an older one. */
  gen: number;
  /** The message's HTML. Empty shows `text`. */
  html?: string;
  text?: string;
  /** The text is format=flowed, and with `delsp` the space that ends a flowed line is not part of the text. */
  flowed?: boolean;
  delsp?: boolean;
  /** Whether pictures from the web are shown from the start. */
  remote?: boolean;
}

interface Settings {
  /** CSS custom properties without the `--sl-` prefix, for example `{ bg: "#000" }`. */
  theme?: Record<string, string>;
  /** How much larger than its own sizes a message is shown. */
  zoom?: number;
  /** The width and height of one cell of the terminal, in the page's pixels. */
  cell?: [number, number];
}

const frame = document.getElementById("frame") as HTMLIFrameElement;
const track = document.createElement("div");
track.className = "sl-scrollbar";
const thumb = document.createElement("div");
thumb.className = "sl-scrollbar-thumb";
track.append(thumb);
frame.after(track);

/** What the page shows now. */
let generation = 0;
let pictures: Picture[] = [];
let isHTML = false;
let hostZoom = 1;
/** The zoom that makes a message's sizes follow the terminal's text size. */
let cellZoom = 1;
/** How far a message wider than the block is shrunk to fit. */
let fitted = 1;
let hovered = "";
/** The size of one cell of the terminal, in the page's pixels. Zero until the host has said it. */
let cellW = 0;
let cellH = 0;
/** Where in a cell a link is looked for, from the middle of the cell outwards: see linkAt. */
let reach: [number, number][] = [];
/** Where the mouse button last went down in the message. */
let pressed = { x: NaN, y: NaN };

const theme: Record<string, string> = {};

/** The text size the page's sizes are drawn for: at this size a message is shown at its own sizes. */
const baseSize = 15;
/** The smallest a message wider than the block is shrunk to. Past that it scrolls sideways. */
const leastFit = 0.6;

/** The style every message gets first, so that any rule of its own wins. */
function baseStyle(): string {
  const common = `* { animation: none !important; transition: none !important; }
:where(a[data-sl-href]) { cursor: pointer; }
:where(img[data-sl-wait="remote"]) { outline: 1px dashed rgb(128 128 128 / 60%); outline-offset: -1px; }`;
  if (isHTML) {
    return `${common}
:where(html) { font-family: "Segoe UI", system-ui, -apple-system, Helvetica, Arial, sans-serif; font-size: 14px; }`;
  }
  const vars = Object.entries(theme)
    .map(([name, value]) => `--sl-${name}: ${value.replace(/[;{}<>]/g, "")};`)
    .join(" ");
  return `${common}
:root { --sl-bg: #1a1b26; --sl-fg: #c0caf5; --sl-accent: #7aa2f7;
  --sl-mono: "Cascadia Code", "Cascadia Mono", Consolas, "SF Mono", Menlo, "DejaVu Sans Mono", "Liberation Mono", monospace;
  ${vars} }
html { color: var(--sl-fg); }
body { margin: 8px 14px; font-family: var(--sl-mono); font-size: ${baseSize}px; line-height: 1.5; }
.sl-text, .sl-sig { white-space: pre-wrap; overflow-wrap: anywhere; }
.sl-sig { color: color-mix(in srgb, var(--sl-fg) 52%, var(--sl-bg)); }
blockquote { margin: 0; padding-left: 10px; border-left: 2px solid; }
.sl-q1 { color: color-mix(in srgb, var(--sl-accent) 75%, var(--sl-fg)); }
.sl-q2 { color: color-mix(in srgb, var(--sl-fg) 70%, var(--sl-bg)); }
.sl-q3 { color: color-mix(in srgb, var(--sl-accent) 50%, var(--sl-bg)); }
.sl-q4 { color: color-mix(in srgb, var(--sl-fg) 45%, var(--sl-bg)); }
a { color: var(--sl-accent); }
::selection { background: color-mix(in srgb, var(--sl-accent) 38%, var(--sl-bg)); }`;
}

function inner(): Document | null {
  return frame.contentDocument;
}

/** Puts the base style first in the frame's document, in place of the one it had. */
function dress(): void {
  const doc = inner();
  if (!doc?.documentElement) return;
  let head = doc.head;
  if (!head) {
    head = doc.createElement("head");
    doc.documentElement.prepend(head);
  }
  let style = doc.getElementById("sl-base");
  if (!style || style.nodeName !== "STYLE") {
    style = doc.createElement("style");
    style.id = "sl-base";
    head.prepend(style);
  }
  style.textContent = baseStyle();
  doc.documentElement.style.setProperty("zoom", String(hostZoom * cellZoom * fitted));
}

/** Shrinks a message wider than the block until it fits, or as far as it may be shrunk. */
function fit(): void {
  const doc = inner();
  const win = frame.contentWindow;
  if (!doc?.documentElement || !win) return;
  const zoom = hostZoom * cellZoom;
  if (!isHTML) {
    if (fitted !== 1) {
      fitted = 1;
      dress();
    }
    return;
  }
  // The width the message wants is measured at the size it has unshrunk.
  doc.documentElement.style.setProperty("zoom", String(zoom));
  const wants = doc.documentElement.scrollWidth;
  const has = frame.clientWidth;
  fitted = wants > has + 1 ? Math.max(leastFit, has / wants) : 1;
  doc.documentElement.style.setProperty("zoom", String(zoom * fitted));
  place();
}

/** Draws the scrollbar and tells the host where the view is. */
let told = "";
function place(): void {
  const doc = inner();
  const el = doc?.scrollingElement ?? doc?.documentElement;
  if (!el) return;
  const view = frame.clientHeight;
  const height = el.scrollHeight;
  const top = el.scrollTop;
  if (height <= view + 1) {
    track.style.display = "none";
  } else {
    track.style.display = "block";
    const room = track.clientHeight || view;
    const size = Math.max(16, Math.round((room * view) / height));
    thumb.style.height = `${size}px`;
    thumb.style.transform = `translateY(${Math.round(((room - size) * top) / (height - view))}px)`;
  }
  const now = `${Math.round(top)},${height},${view}`;
  if (now !== told) {
    told = now;
    notifyHost("scroll", { gen: generation, top: Math.round(top), height, view });
  }
}

/** A colour as `#rrggbb`, or "" for one that lets what is behind it show. */
function hex(colour: string): string {
  const m = /^rgba?\(\s*(\d+)[,\s]+(\d+)[,\s]+(\d+)(?:[,/\s]+([\d.]+%?))?\s*\)$/.exec(colour);
  if (!m) return "";
  const alpha = m[4] === undefined ? 1 : m[4].endsWith("%") ? parseFloat(m[4]) / 100 : parseFloat(m[4]);
  if (alpha < 0.5) return "";
  return "#" + [m[1], m[2], m[3]].map((n) => Number(n).toString(16).padStart(2, "0")).join("");
}

/** The colour behind the message: its own, or the frame's. */
function canvas(): string {
  const doc = inner();
  const win = frame.contentWindow;
  if (doc && win) {
    for (const el of [doc.documentElement, doc.body]) {
      const colour = el ? hex(win.getComputedStyle(el).backgroundColor) : "";
      if (colour) return colour;
    }
  }
  return hex(getComputedStyle(frame).backgroundColor);
}

/** The link an element is in. An element of the frame is of the frame's own kinds, so it is told by what it has. */
function linkOf(target: EventTarget | null): Element | null {
  const el = target as Element | null;
  return typeof el?.closest === "function" ? el.closest("a, area") : null;
}

/** Lists the points of a cell a link is looked for at, as distances from its middle, the nearest first. */
function spread(): void {
  reach = [];
  if (!(cellW > 0 && cellH > 0)) return;
  // The points stay inside the cell: the next cell is another place to the user.
  const across = [0, -Math.floor(cellW * 0.4), Math.floor(cellW * 0.4)];
  for (let dy = 0; dy < cellH / 2; dy += 2) {
    for (const dx of across) {
      for (const y of dy === 0 ? [0] : [-dy, dy]) {
        if (dx !== 0 || y !== 0) reach.push([dx, y]);
      }
    }
  }
  reach.sort((a, b) => a[0] * a[0] + a[1] * a[1] - (b[0] * b[0] + b[1] * b[1]));
}

/**
 * The link an event of the mouse is for. A terminal says which cell the
 * mouse is in and no more, and the host places the mouse at the middle of
 * that cell. A link in small type is lower than a cell, so the middle of
 * its cell is often between two lines and on no link at all. When the point
 * itself is on no link, the rest of the cell is searched, and the link
 * nearest the middle is the one.
 */
function linkAt(e: Event): Element | null {
  const direct = linkOf(e.target);
  const doc = inner();
  const { clientX: x, clientY: y } = e as MouseEvent;
  if (direct || !doc || typeof x !== "number" || typeof y !== "number") return direct;
  for (const [dx, dy] of reach) {
    const a = linkOf(doc.elementFromPoint(x + dx, y + dy));
    if (a) return a;
  }
  return null;
}

/** Scrolls to the place in the message that a link inside it names. */
function jump(name: string): void {
  const doc = inner();
  if (!doc) return;
  let to: Element | null = null;
  try {
    to = doc.getElementById(name) ?? doc.querySelector(`a[name="${CSS.escape(name)}"]`);
  } catch {
    to = null;
  }
  if (to) to.scrollIntoView({ block: "start" });
  else if (!name || name === "top") doc.scrollingElement?.scrollTo(0, 0);
}

/** Hears what the user does in the frame's document. A link is never followed here: the host is told. */
function listen(doc: Document, win: Window): void {
  const hold = (e: Event) => {
    if (linkAt(e)) e.preventDefault();
  };
  doc.addEventListener("mousedown", (e) => (pressed = { x: e.clientX, y: e.clientY }), true);
  doc.addEventListener(
    "click",
    (e) => {
      // The button let go somewhere else than it went down ends a selection.
      // Only a link under that very point is meant then.
      const dragged = Math.abs(e.clientX - pressed.x) > 2 || Math.abs(e.clientY - pressed.y) > 2;
      const a = dragged ? linkOf(e.target) : linkAt(e);
      if (!a) return;
      e.preventDefault();
      const href = a.getAttribute("data-sl-href") ?? "";
      if (href.startsWith("#")) jump(decodeURIComponent(href.slice(1)));
      else if (href) notifyHost("follow", { gen: generation, href, text: (a.textContent ?? "").trim().slice(0, 400) });
    },
    true,
  );
  doc.addEventListener("auxclick", hold, true);
  doc.addEventListener("dragstart", (e) => e.preventDefault(), true);
  doc.addEventListener("submit", (e) => e.preventDefault(), true);
  const over = (e: Event) => {
    const href = linkAt(e)?.getAttribute("data-sl-href") ?? "";
    if (href === hovered) return;
    hovered = href;
    notifyHost("hover", { gen: generation, href });
  };
  doc.addEventListener("mousemove", over, { passive: true });
  doc.addEventListener("mouseleave", () => over(new Event("none")), { passive: true });
  win.addEventListener("scroll", place, { passive: true });
  doc.addEventListener("scroll", place, { passive: true, capture: true });
}

/** How many pictures are asked for at a time. */
const atOnce = 4;

/**
 * Asks the host for pictures and shows each as it comes. The host decodes
 * every picture and sends it as a still one of a kind the browser shows, so
 * nothing a message's sender wrote reaches the browser's own decoders.
 */
async function load(wanted: Picture[], gen: number): Promise<number> {
  const doc = inner();
  const width = Math.max(64, Math.round(frame.clientWidth / (hostZoom * cellZoom * fitted || 1)));
  let failed = 0;
  let next = 0;
  // Addresses that are the same are asked for once.
  const sent = new Map<string, Promise<string | null>>();
  const fetchOne = (url: string) => {
    let p = sent.get(url);
    if (!p) {
      p = requestHost<{ mime: string; data: string }>("asset", { gen, url, width }, 45000).then((got) =>
        got && /^image\/(png|jpeg|gif|webp)$/.test(got.mime) ? `data:${got.mime};base64,${got.data}` : null,
      );
      sent.set(url, p);
    }
    return p;
  };
  const worker = async () => {
    while (next < wanted.length) {
      const picture = wanted[next++];
      const src = await fetchOne(picture.url);
      if (gen !== generation || inner() !== doc) return;
      if (src) picture.set(src);
      else failed++;
    }
  };
  await Promise.all(Array.from({ length: atOnce }, worker));
  return failed;
}

/** Tells the host the message is shown as far as it can be for now. */
function loaded(gen: number, failed: number): void {
  if (gen !== generation) return;
  fit();
  const blocked = pictures.filter((p) => p.remote).length;
  notifyHost("loaded", { gen, blocked, failed, background: canvas() });
}

/** Waits for the frame to hold a new, empty document. */
function fresh(doctype: string, gen: number): Promise<Document | null> {
  return new Promise((resolve) => {
    const done = () => {
      frame.removeEventListener("load", done);
      resolve(frame.contentDocument);
    };
    frame.addEventListener("load", done);
    // The number makes each document a new one for the browser.
    frame.srcdoc = `${doctype}<html><head><meta charset="utf-8"><!-- ${gen} --></head><body></body></html>`;
  });
}

const api = {
  configure(settings: Settings): void {
    for (const [name, value] of Object.entries(settings.theme ?? {})) {
      theme[name] = value;
      document.documentElement.style.setProperty("--sl-" + name, value);
      if (name === "size") cellZoom = (parseFloat(value) || baseSize) / baseSize;
    }
    if (settings.zoom && settings.zoom > 0) hostZoom = settings.zoom;
    if (settings.cell) {
      [cellW, cellH] = settings.cell;
      spread();
    }
    dress();
    fit();
  },

  /** Shows a message in place of the one shown. Resolves when its document is in the frame. */
  async show(message: Message): Promise<void> {
    const gen = message.gen;
    generation = gen;
    hovered = "";
    told = "";
    fitted = 1;
    let root: HTMLElement;
    let doctype = "<!doctype html>";
    if (message.html) {
      const cleaned = clean(message.html);
      [root, doctype, pictures, isHTML] = [cleaned.root, cleaned.doctype, cleaned.pictures, true];
    } else {
      [root, pictures, isHTML] = [plain(message.text ?? "", !!message.flowed, !!message.delsp), [], false];
    }
    frame.classList.toggle("sl-html", isHTML);
    const doc = await fresh(doctype, gen);
    const win = frame.contentWindow;
    if (gen !== generation || !doc || !win) return;
    doc.replaceChild(doc.adoptNode(root), doc.documentElement);
    dress();
    listen(doc, win);
    new ResizeObserver(() => {
      if (inner() === doc) place();
    }).observe(doc.documentElement);
    fit();

    // The host hears that the message stands once the browser has laid it
    // out and drawn it: a message that brings the page down never says so.
    const drawn = new Promise<void>((resolve) =>
      requestAnimationFrame(() =>
        setTimeout(() => {
          if (gen === generation) notifyHost("shown", { gen });
          resolve();
        }, 0),
      ),
    );

    const local = pictures.filter((p) => !p.remote);
    pictures = pictures.filter((p) => p.remote);
    void load(local, gen).then(async (failed) => {
      await drawn;
      if (gen !== generation) return;
      if (message.remote) return api.loadRemote();
      loaded(gen, failed);
    });
  },

  /** Shows the pictures the message has on the web. The host fetches them. */
  async loadRemote(): Promise<void> {
    const gen = generation;
    const remote = pictures;
    pictures = [];
    const failed = await load(remote, gen);
    loaded(gen, failed);
  },

  /** Scrolls by lines or pages, or to an end: "line", "page", "home", "end". */
  scroll(how: string, n = 1): void {
    const el = inner()?.scrollingElement;
    if (!el) return;
    const view = frame.clientHeight;
    if (how === "home") el.scrollTo(0, 0);
    else if (how === "end") el.scrollTo(0, el.scrollHeight);
    else if (how === "page") el.scrollBy(0, n * Math.max(40, view - 40));
    else el.scrollBy(0, n * 40);
    place();
  },

  /** The selected text. */
  selection: (): string => frame.contentWindow?.getSelection()?.toString() ?? "",

  selectAll(): void {
    const doc = inner();
    if (doc?.body) frame.contentWindow?.getSelection()?.selectAllChildren(doc.body);
  },

  /** The message as text, as it reads on screen. */
  text: (): string => inner()?.body?.innerText ?? "",

  /**
   * The links of the message in its order: where each leads, and the text
   * it shows. A link around a picture gives the picture's description. A
   * link to a place inside the message is left out.
   */
  links(): { href: string; text: string }[] {
    const out: { href: string; text: string }[] = [];
    for (const a of inner()?.querySelectorAll("a[data-sl-href], area[data-sl-href]") ?? []) {
      const href = a.getAttribute("data-sl-href") ?? "";
      if (!href || href.startsWith("#")) continue;
      const text = (a.textContent ?? "").trim() || a.getAttribute("alt") || a.querySelector("img[alt]")?.getAttribute("alt") || "";
      out.push({ href, text: text.replace(/\s+/g, " ").trim().slice(0, 400) });
    }
    return out;
  },

  focus(_on: boolean): void {},

  resolve: resolveHost,
};

(window as unknown as { slate: typeof api }).slate = api;

new ResizeObserver(() => fit()).observe(frame);

document.fonts.ready.then(() => notifyHost("ready"));
