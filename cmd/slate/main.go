// Command slate edits a Markdown or text file in the terminal, and is the
// command-line client for the editors open on this machine.
package main

import (
	"fmt"
	"os"
)

const usage = `usage:
  slate FILE                   edit a Markdown (.md) or text (.txt) file, or
                               start one that does not exist yet; ctrl+s
                               saves, ctrl+q quits, f1 lists the keys
                               A note in an Obsidian vault opens with tabs,
                               and its links open the notes they name;
                               SLATE_VAULT=0 opens it alone
  slate FILE --browser         edit the file in a browser tab: slate shows the
                               tab's address here and writes the file a second
                               after each change; o opens the browser again,
                               q quits
  slate FOLDER                 open an Obsidian vault, starting with a
                               search for the note to open
  slate comment [-o out.json]  write a comment; ctrl+s prints it as ADF
  slate shot [flags] file.md   render a file to a PNG, without a terminal;
                               an .eml file is rendered as mail
  slate mail [-remote] FILE.eml
                               show a mail message; r shows its pictures on
                               the web, a click on a link and then enter
                               opens it, ctrl+q quits

for the editors open in any program on this machine:
  slate ls [-json]             list them
  slate read [-json] [ID]      print an editor's Markdown; -json adds the
                               revision and the text each writer last put in
  slate edit -old TEXT -new TEXT [-by NAME] [-if-rev N] [ID]
                               replace TEXT, which must occur exactly once;
                               without -old, add the new text at the end
  slate edit -own -new TEXT -by NAME [-if-rev N] [ID]
                               replace the text NAME's last edit put in, with
                               any changes made inside it since
                               -old-file and -new-file take the text from a
                               file, or from standard input for -; -if-rev
                               refuses the edit if the document has changed
  slate watch [ID]             print a line for each change until the editor closes
  slate guide                  how a program writes in an open editor

ID may be left out while one editor is open. An edit shows in the editor at
once, highlighted, and one undo removes it. No command saves or sends.`

// route names what the arguments ask for and returns the arguments that are
// left for it: one of the commands, "open" for a file to edit, "help",
// "guide", or "" when there is nothing to go on. A file cannot be taken for a
// command: no command's name ends in an extension that open accepts.
func route(args []string) (command string, rest []string) {
	if len(args) == 0 {
		return "", nil
	}
	switch first := args[0]; first {
	case "-h", "-help", "--help", "help":
		return "help", nil
	case "guide":
		return "guide", nil
	case "comment", "shot", "mail", "ls", "read", "edit", "watch":
		return first, args[1:]
	}
	return "open", args
}

func main() {
	command, args := route(os.Args[1:])
	var err error
	switch command {
	case "open":
		err = open(args)
	case "comment":
		err = comment(args)
	case "shot":
		err = shot(args)
	case "mail":
		err = mailCmd(args)
	case "ls":
		err = list(args)
	case "read":
		err = read(args)
	case "edit":
		err = edit(args)
	case "watch":
		err = watch(args)
	case "help":
		fmt.Println(usage)
	case "guide":
		fmt.Println(guide)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "slate:", err)
		os.Exit(1)
	}
}
