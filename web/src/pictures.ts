// Pictures in the text. When the host has them, an embed such as
// `![[map.png]]` and an image with a relative path such as `![map](map.png)`
// show the picture. The page asks the host for each one, which may send it
// scaled down to the width the page can show, and keeps it as a data URL.
// live.ts places the pictures. A remote image is never fetched.

import { ensureSyntaxTree, syntaxTree } from "@codemirror/language";
import { type EditorState, StateEffect } from "@codemirror/state";
import { type EditorView, ViewPlugin, type ViewUpdate, WidgetType } from "@codemirror/view";
import type { SyntaxNode } from "@lezer/common";
import { requestHost } from "./host";

/** A picture the text names. */
export interface Picture {
  /** The embed's target or the image's path. */
  name: string;
  /** The size the text asks for, as in `![[map.png|300]]` or `|300x200`. */
  width?: number;
  height?: number;
}

const pictureFile = /\.(png|jpe?g|gif|webp|bmp|avif)$/i;
const size = /^\s*(\d+)(?:x(\d+))?\s*$/;

/** The picture a `WikiEmbed` or `Image` node names, or null for any other node. */
export function pictureOf(state: EditorState, node: SyntaxNode): Picture | null {
  const text = (n: SyntaxNode) => state.sliceDoc(n.from, n.to);
  if (node.name === "WikiEmbed") {
    const target = node.getChild("WikiTarget");
    const name = target ? text(target).replace(/\\$/, "").trim() : "";
    if (!pictureFile.test(name)) return null;
    const alias = node.getChild("WikiAlias");
    const asked = alias ? size.exec(text(alias)) : null;
    return { name, width: asked ? Number(asked[1]) : undefined, height: asked?.[2] ? Number(asked[2]) : undefined };
  }
  if (node.name === "Image") {
    const url = node.getChild("URL");
    const href = url ? text(url).replace(/^<|>$/g, "") : "";
    // Only a file beside the document: a URL with a scheme is not asked for.
    if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith("//") || !pictureFile.test(href)) return null;
    try {
      return { name: decodeURIComponent(href) };
    } catch {
      return { name: href };
    }
  }
  return null;
}

let showing = false;

/** A picture the host sent and the width it was asked for. Null: the host has none. */
const loaded = new Map<string, { url: string; asked: number } | null>();

/** The data URL of a picture the host sent, or null. */
export function pictureURL(name: string): string | null {
  return loaded.get(name)?.url ?? null;
}

const pictureLoaded = StateEffect.define<null>();

/** Whether a transaction says a picture arrived. */
export function picturesChanged(tr: { effects: readonly StateEffect<unknown>[] }): boolean {
  return tr.effects.some((effect) => effect.is(pictureLoaded));
}

/** The widest a picture can show, in device pixels. */
function room(view: EditorView): number {
  const style = getComputedStyle(view.contentDOM);
  const line = view.contentDOM.querySelector(".cm-line");
  const inner = line ? getComputedStyle(line) : null;
  const px = (value: string | undefined) => parseFloat(value ?? "") || 0;
  const width =
    view.contentDOM.clientWidth -
    px(style.paddingLeft) -
    px(style.paddingRight) -
    px(inner?.paddingLeft) -
    px(inner?.paddingRight);
  return Math.max(64, Math.floor(width * (window.devicePixelRatio || 1)));
}

const loader = ViewPlugin.fromClass(
  class {
    timer = 0;
    busy = false;

    constructor(readonly view: EditorView) {
      this.soon(0);
    }

    update(update: ViewUpdate): void {
      if (update.docChanged || update.geometryChanged) this.soon(200);
    }

    soon(ms: number): void {
      clearTimeout(this.timer);
      this.timer = window.setTimeout(() => void this.load(), ms);
    }

    /** The next picture to ask the host for, with the width to ask at. */
    next(): { name: string; width: number } | null {
      const { state } = this.view;
      const most = room(this.view);
      let found: { name: string; width: number } | null = null;
      const tree = ensureSyntaxTree(state, state.doc.length, 100) ?? syntaxTree(state);
      tree.iterate({
        enter: (ref) => {
          if (found) return false;
          if (ref.name !== "WikiEmbed" && ref.name !== "Image") return;
          const picture = pictureOf(state, ref.node);
          if (!picture) return;
          const width = Math.min(picture.width ?? most, most);
          const have = loaded.get(picture.name);
          // A wider page wants a picture that was scaled down again.
          if (have === undefined || (have !== null && have.asked < width)) found = { name: picture.name, width };
        },
      });
      return found;
    }

    /** Asks the host for the pictures the page lacks, one at a time. */
    async load(): Promise<void> {
      if (!showing || this.busy) return;
      this.busy = true;
      try {
        for (let want = this.next(); want; want = this.next()) {
          const got = await requestHost<{ mime: string; data: string }>("asset", want, 30000);
          loaded.set(want.name, got ? { url: `data:${got.mime};base64,${got.data}`, asked: want.width } : null);
          if (got) this.view.dispatch({ effects: pictureLoaded.of(null) });
        }
      } finally {
        this.busy = false;
      }
    }

    destroy(): void {
      clearTimeout(this.timer);
    }
  },
);

/** Turns pictures on or off. */
export function setPictures(view: EditorView, on: boolean): void {
  showing = on;
  view.plugin(loader)?.soon(0);
}

/** Asks again for the pictures the host did not have, as after a file is added. */
export function retryPictures(view: EditorView): void {
  for (const [name, picture] of loaded) if (picture === null) loaded.delete(name);
  view.plugin(loader)?.soon(0);
}

/** A picture in the text. */
export class PictureWidget extends WidgetType {
  constructor(readonly url: string, readonly width?: number, readonly height?: number) {
    super();
  }
  eq(other: PictureWidget): boolean {
    return other.url === this.url && other.width === this.width && other.height === this.height;
  }
  toDOM(view: EditorView): HTMLElement {
    const img = document.createElement("img");
    img.className = "sl-picture";
    img.draggable = false;
    if (this.width) img.style.width = this.width + "px";
    if (this.height) img.style.height = this.height + "px";
    // The line's height is known only once the picture is decoded.
    img.onload = () => view.requestMeasure();
    img.src = this.url;
    return img;
  }
  ignoreEvent(): boolean {
    return false;
  }
}

/** The extension that asks the host for the document's pictures. */
export const pictures = loader;
