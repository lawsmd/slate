// The page takes the keys of one system on every system.
//
// CodeMirror reads navigator.platform when it loads. In a browser on a Mac it
// binds Cmd where other systems have Ctrl, and gives Ctrl+A, Ctrl+B, Ctrl+E
// and others to cursor movement. The host is a terminal: it has no Cmd key to
// send, and it sends Ctrl+B for bold on a Mac as it does anywhere else.
//
// This module has to be the first import of main.ts, so that it runs before
// CodeMirror's modules do.
Object.defineProperty(navigator, "platform", { get: () => "Win32", configurable: true });

export {};
