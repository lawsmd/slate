// Markdown as written: GitHub-flavoured with front matter, exported as
// written but for an empty line above a rule that sits under text.

import { GFM } from "@lezer/markdown";
import { DashRule, Frontmatter, ruleBreaks } from "../syntax";
import type { Target } from "./index";

export const markdown: Target = {
  name: "markdown",
  syntax: [GFM, Frontmatter, DashRule],
  export: (source) => ({ mime: "text/markdown", body: ruleBreaks(source) }),
  import: (body) => body,
};
