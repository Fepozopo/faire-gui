//go:build darwin

package application

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// chooseFile uses macOS's native Open dialog to select a file, describing the expected extension in the prompt.
// ctx cancels the AppleScript process on shutdown; the function returns a POSIX path or a selection error.
func chooseFile(ctx context.Context, extension string) (string, error) {
	// osascript requests a native file picker through macOS rather than opening a Terminal window.
	prompt := fmt.Sprintf(`POSIX path of (choose file with prompt "Select a %s file")`, strings.ToUpper(extension))
	command := exec.CommandContext(ctx, "osascript", "-e", prompt)
	output, err := command.Output()
	if err != nil {
		return "", err
	}
	// Remove the script's output terminator without altering spaces in the chosen path.
	path := strings.TrimSuffix(string(output), "\n")
	if path == "" {
		return "", fmt.Errorf("no file selected")
	}
	return path, nil
}
