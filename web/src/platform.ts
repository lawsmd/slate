// The page takes the keys of one system on every system.
//
// CodeMirror reads navigator.platform when it loads. In a browser on a Mac it
// binds Cmd where other systems have Ctrl, and gives Ctrl+A, Ctrl+B, Ctrl+E
// and others to cursor movement. The host is a terminal: it has no Cmd key to
// send, and it sends Ctrl+B for bold on a Mac as it does anywhere else.
//
// A page that a server gives to a browser tab is the exception: its keys come
// from the browser, and a Mac there has Cmd. See served.ts.
//
// This module has to be the first import of main.ts, so that it runs before
// CodeMirror's modules do.
if (location.protocol !== "http:" && location.protocol !== "https:") {
  Object.defineProperty(navigator, "platform", { get: () => "Win32", configurable: true });
}

export {};
