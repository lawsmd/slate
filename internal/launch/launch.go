// Package launch opens a file or an address in the program the system has
// for it.
package launch

import (
	"os/exec"
	"runtime"
)

// Start opens a file or a web address in the program the system has for it,
// and does not wait for that program.
func Start(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
