// MoLow Simple UI launches the platform native lightweight player window over
// an authenticated loopback bridge to the main MoLow backend.
package main

import (
	"fmt"
	"os"
	"runtime/debug"

	"github.com/dlcuy22/molow-simple/simple"
)

func main() {
	debug.SetGCPercent(50)

	baseURL := os.Getenv("MOLOW_SIMPLE_URL")
	token := os.Getenv("MOLOW_SIMPLE_TOKEN")
	if baseURL == "" || token == "" {
		fmt.Fprintln(os.Stderr, "molow-simple must be launched by MoLow (missing MOLOW_SIMPLE_URL/MOLOW_SIMPLE_TOKEN)")
		os.Exit(2)
	}

	a, err := simple.New(simple.Config{
		BaseURL:   baseURL,
		Token:     token,
		Title:     "MoLow",
		Width:     320,
		Height:    580,
		MinWidth:  300,
		MinHeight: 440,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "molow-simple: %v\n", err)
		os.Exit(1)
	}
	if err := a.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "molow-simple: %v\n", err)
		os.Exit(1)
	}
}
