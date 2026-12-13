package cli

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
)

// openBrowser asks the desktop to open url. It only starts the opener and
// does not wait for the browser.
func openBrowser(url string) error {
	var cmd *exec.Cmd

	// The URL is an argument, never parsed by a shell.
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(context.Background(), "open", url) //nolint:gosec // see above
	case "windows":
		cmd = exec.CommandContext( //nolint:gosec // see above
			context.Background(), "rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.CommandContext(context.Background(), "xdg-open", url) //nolint:gosec // see above
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}

	go func() { _ = cmd.Wait() }()

	return nil
}
