//go:build !darwin && !windows

package application

import (
	"context"
	"fmt"
	"runtime"
)

// chooseFile returns an unavailable error regardless of context or extension on platforms without a native picker.
// Users on these platforms can still enter the path manually.
func chooseFile(_ context.Context, _ string) (string, error) {
	return "", fmt.Errorf("no native file picker for %s", runtime.GOOS)
}
