// Bundles each page into one HTML file, which the Go package embeds: the
// editor as dist/index.html and the mail viewer as dist/mail.html.

import { build } from "esbuild";
import { createHash } from "node:crypto";
import { mkdir, readFile, writeFile } from "node:fs/promises";

// A checkout on Windows may hold the sources with CRLF. The page is written
// with LF alone, so that every machine builds the same bytes.
const lf = (text) => text.replaceAll("\r\n", "\n");

/** Bundles one entry point and returns its script, ready to stand inside a script element. */
async function bundle(entry) {
  const result = await build({
    entryPoints: [entry],
    bundle: true,
    minify: true,
    format: "iife",
    target: "chrome120",
    legalComments: "none",
    write: false,
  });
  // The script is inlined, so a closing tag inside it would end it early.
  return result.outputFiles[0].text.replaceAll("</script", "<\\/script");
}

async function write(name, html) {
  await mkdir("dist", { recursive: true });
  await writeFile(`dist/${name}`, lf(html));
  console.log(`dist/${name} ${(html.length / 1024).toFixed(0)} KB`);
}

{
  const js = await bundle("src/main.ts");
  const css = lf(await readFile("src/style.css", "utf8"));
  await write(
    "index.html",
    `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>slate</title>
<style>
${css}</style>
</head>
<body>
<div id="root"></div>
<script>${js}</script>
</body>
</html>
`,
  );
}

{
  // The viewer shows messages nobody trusts. Its policy lets the page load
  // nothing but pictures it already holds, and run no script but this one,
  // which the policy names by its hash. The frame that holds the message
  // inherits the policy. See src/mail/main.ts.
  const js = lf(await bundle("src/mail/main.ts"));
  const css = lf(await readFile("src/mail/mail.css", "utf8"));
  const hash = createHash("sha256").update(js, "utf8").digest("base64");
  const policy = `default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'; script-src 'sha256-${hash}'`;
  await write(
    "mail.html",
    `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${policy}">
<title>slate mail</title>
<style>
${css}</style>
</head>
<body>
<div id="root"><iframe id="frame" sandbox="allow-same-origin" tabindex="-1"></iframe></div>
<script>${js}</script>
</body>
</html>
`,
  );
}
