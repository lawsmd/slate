// Package browsertest holds what the tests that start a browser share.
package browsertest

import (
	"os"
	"testing"

	"github.com/lawsmd/slate/browser"
)

// RequireEnv names the environment variable that makes a missing browser
// fail a test. Set it to 1 where a browser is installed, as on a machine
// slate is being ported to: a search that finds nothing then shows as a
// failure and not as a row of skipped tests.
const RequireEnv = "SLATE_REQUIRE_BROWSER"

// Need skips a test that starts a browser, under -short and on a machine
// that has none. With RequireEnv set a machine with no browser fails the
// test.
func Need(t testing.TB) {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a browser")
	}
	if _, err := browser.Find(); err != nil {
		if os.Getenv(RequireEnv) != "" {
			t.Fatalf("%s is set: %v", RequireEnv, err)
		}
		t.Skip(err)
	}
}
