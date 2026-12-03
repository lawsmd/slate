// A note in an Obsidian vault: Markdown with wiki links, embeds, tags and
// block names, exported unchanged.

import { GFM } from "@lezer/markdown";
import { BlockId, Frontmatter, Tag, WikiLink } from "../syntax";
import type { Target } from "./index";

export const obsidian: Target = {
  name: "obsidian",
  syntax: [GFM, Frontmatter, WikiLink, Tag, BlockId],
  export: (source) => ({ mime: "text/markdown", body: source.text }),
  import: (body) => body,
};
