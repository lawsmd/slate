// A note in an Obsidian vault: Markdown with wiki links, embeds, tags and
// block names, exported as written but for an empty line above a rule
// that sits under text.

import { GFM } from "@lezer/markdown";
import { BlockId, DashRule, Frontmatter, ruleBreaks, Tag, WikiLink } from "../syntax";
import type { Target } from "./index";

export const obsidian: Target = {
  name: "obsidian",
  syntax: [GFM, Frontmatter, WikiLink, Tag, BlockId, DashRule],
  export: (source) => ({ mime: "text/markdown", body: ruleBreaks(source) }),
  import: (body) => body,
};
