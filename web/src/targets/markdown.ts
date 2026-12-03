// Markdown as written: GitHub-flavoured with front matter, exported unchanged.

import { GFM } from "@lezer/markdown";
import { Frontmatter } from "../syntax";
import type { Target } from "./index";

export const markdown: Target = {
  name: "markdown",
  syntax: [GFM, Frontmatter],
  export: (source) => ({ mime: "text/markdown", body: source.text }),
  import: (body) => body,
};
