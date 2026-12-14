// Writes ../THIRD-PARTY-NOTICES.md: the licence of every package whose code
// build.mjs bundles into the pages of dist. The build leaves the packages'
// own notices out of the pages, so this file carries them.

import { build } from "esbuild";
import { existsSync } from "node:fs";
import { readdir, readFile, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";

const lf = (text) => text.replaceAll("\r\n", "\n");

/** Returns the directory of the package a bundled file belongs to. */
function packageOf(file) {
  let dir = dirname(file);
  while (!existsSync(join(dir, "package.json")) || !dir.includes("node_modules")) {
    const up = dirname(dir);
    if (up === dir) return null;
    dir = up;
  }
  return dir;
}

const dirs = new Set();
for (const entry of ["src/main.ts", "src/mail/main.ts"]) {
  const result = await build({ entryPoints: [entry], bundle: true, write: false, metafile: true, logLevel: "silent" });
  for (const file of Object.keys(result.metafile.inputs)) {
    if (!file.includes("node_modules")) continue;
    const dir = packageOf(file);
    if (dir) dirs.add(dir);
  }
}

// Packages that share one licence text are listed above one copy of it.
const texts = new Map();
for (const dir of [...dirs].sort()) {
  const pkg = JSON.parse(await readFile(join(dir, "package.json"), "utf8"));
  const name = (await readdir(dir)).find((f) => /^licen[cs]e/i.test(f));
  if (!name) throw new Error(`${pkg.name} has no licence file`);
  const text = lf(await readFile(join(dir, name), "utf8")).trim();
  const line = `${pkg.name} ${pkg.version}, ${pkg.license.replace(/^\((.*)\)$/, "$1")}`;
  texts.set(text, [...(texts.get(text) ?? []), line]);
}

let out = `# Third-party notices

The pages in \`web/dist\` hold the code of the packages below. Each list of packages is
followed by the licence those packages are under. \`npm run notices\` in \`web/\` writes
this file.
`;
for (const [text, lines] of texts) {
  out += `\n${lines.map((l) => `- ${l}\n`).join("")}\n\`\`\`\n${text}\n\`\`\`\n`;
}
await writeFile("../THIRD-PARTY-NOTICES.md", out);
console.log(`THIRD-PARTY-NOTICES.md: ${dirs.size} packages, ${texts.size} licence texts`);
