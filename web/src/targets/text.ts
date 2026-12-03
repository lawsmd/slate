// Plain text: nothing is read as Markdown, and the export is the text as typed.

import type { Target } from "./index";

export const text: Target = {
  name: "text",
  plain: true,
  syntax: [],
  export: (source) => ({ mime: "text/plain", body: source.text }),
  import: (body) => body,
};
