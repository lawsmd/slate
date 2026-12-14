package main

// guide is what `slate guide` prints: how a program, usually a language
// model in another pane, writes in a document a person has open. A machine's
// instructions for its models point here, so this text is the one place the
// steps are written down.
const guide = `Writing in a document a person has open in slate

A slate editor holds a Markdown or text file, an Obsidian note, or a comment
box in another program. These commands change the text in the editor, and the
person sees each change as it is made.

While a file is open, write through slate. The editor does not reread the
file: a change made on disk is not shown, and the person's next save replaces
it. A file that "slate ls" does not list is edited on disk as usual.

  slate ls -json
      The open editors. Pick one by title and meta: meta.file is the open
      file's path, meta.vault its Obsidian vault. If more than one fits what
      the person asked for, ask. An ID lasts until its editor closes.
  slate read -json ID
      markdown, rev, selected (the text the person has selected) and written
      (the text each writer last put in).
  slate edit -new-file FILE -by NAME ID
      Add FILE's text at the end.
  slate edit -old-file OLD -new-file FILE -by NAME -if-rev REV ID
      Replace OLD's text, which must occur once. To add text in the middle,
      replace a heading or sentence with itself and the new text after it.
  slate edit -own -new-file FILE -by NAME ID
      Replace your last edit, with anything the person typed inside it.

Flags go before ID. Write the text to a temporary file and pass the file:
quotes, backticks and backslashes do not survive a command line. Text goes in
exactly as given, so begin added text with a blank line. Keep one -by name,
such as claude, for the whole session. When an edit is refused because the
document changed, read again and retry.

The person saves, with ctrl+s. No command saves or sends. Do not run
"slate FILE": it opens a full-screen editor.

A file open in a browser tab ("slate FILE --browser") is listed with
meta.browser. slate writes that file a second after each change, yours
included, and shows a change made on disk when the person has none unsaved.
An edit there needs the tab open: when it is refused for want of a tab, give
the person the address in the message.`
