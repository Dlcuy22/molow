//go:build !linux

package backend

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func detectLinuxInstallMethod() string {
	return ""
}

func matchLinuxPackageAsset(string, string, string) bool {
	return false
}

func installLinuxPackageAndRestart(*application.App, string, string) error {
	return fmt.Errorf("Linux package updates are only supported on Linux")
}
