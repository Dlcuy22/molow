//go:build darwin

package backend

import (
	"bytes"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
)

func promptDoubleInstance() instanceAction {
	script := fmt.Sprintf(
		`display dialog %q with title %q buttons {%q, %q, %q} default button %q cancel button %q`,
		instancePromptMessage,
		instancePromptTitle,
		instanceBtnCancel,
		instanceBtnStartNew,
		instanceBtnOpenExist,
		instanceBtnOpenExist,
		instanceBtnCancel,
	)
	cmd := exec.Command("osascript", "-e", script)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if err != nil {
		if _, ok := err.(*exec.ExitError); ok {
			return instanceActionCancel
		}
		slog.Warn("instance: osascript failed; opening existing instance", "error", err)
		return instanceActionOpenExisting
	}
	txt := strings.TrimSpace(out.String())
	switch {
	case strings.Contains(txt, instanceBtnOpenExist):
		return instanceActionOpenExisting
	case strings.Contains(txt, instanceBtnStartNew):
		return instanceActionStartNew
	default:
		return instanceActionCancel
	}
}
