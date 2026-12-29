package ui

import (
	"os"
	"testing"
)

// TestMain gives the tests a home folder of their own: much of what they
// click saves settings, which must never be the real ones.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "dot-ui-test")
	if err != nil {
		panic(err)
	}
	os.Unsetenv("XDG_CONFIG_HOME")
	for _, k := range []string{"HOME", "AppData", "USERPROFILE"} {
		os.Setenv(k, home)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
