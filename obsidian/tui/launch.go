package tui

import opener "github.com/lawsmd/slate/internal/launch"

// start opens a file or a web address in the program the system has for it,
// and does not wait for that program.
func start(target string) error { return opener.Start(target) }
