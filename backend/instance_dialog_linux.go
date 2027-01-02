//go:build linux

package backend

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"strings"
)

func preferredLinuxDialogs() []string {
	de := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP") + " " + os.Getenv("DESKTOP_SESSION"))
	switch {
	case strings.Contains(de, "kde") || strings.Contains(de, "plasma"):
		return []string{"kdialog", "zenity", "hyprland-dialog"}
	case strings.Contains(de, "hyprland"):
		return []string{"hyprland-dialog", "zenity", "kdialog"}
	default:
		return []string{"zenity", "kdialog", "hyprland-dialog"}
	}
}

func promptDoubleInstance() instanceAction {
	for _, tool := range preferredLinuxDialogs() {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		switch tool {
		case "kdialog":
			return runKDialog(path)
		case "zenity":
			return runZenity(path)
		case "hyprland-dialog":
			return runHyprlandDialog(path)
		}
	}
	slog.Warn("instance: no supported dialog tool found (kdialog, zenity, hyprland-dialog); opening existing instance")
	return instanceActionOpenExisting
}

func runKDialog(bin string) instanceAction {
	cmd := exec.Command(
		bin,
		"--title", instancePromptTitle,
		"--yesnocancel", instancePromptMessage,
		"--yes-label", instanceBtnOpenExist,
		"--no-label", instanceBtnStartNew,
		"--cancel-label", instanceBtnCancel,
	)
	err := cmd.Run()
	if err == nil {
		return instanceActionOpenExisting
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		switch exitErr.ExitCode() {
		case 1:
			return instanceActionStartNew
		default:
			return instanceActionCancel
		}
	}
	slog.Warn("instance: kdialog failed; opening existing instance", "error", err)
	return instanceActionOpenExisting
}

func runZenity(bin string) instanceAction {
	cmd := exec.Command(
		bin,
		"--question",
		"--title="+instancePromptTitle,
		"--text="+instancePromptMessage,
		"--ok-label="+instanceBtnOpenExist,
		"--cancel-label="+instanceBtnCancel,
		"--extra-button="+instanceBtnStartNew,
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	choice := strings.TrimSpace(out.String())
	if choice == instanceBtnStartNew {
		return instanceActionStartNew
	}
	if err == nil {
		return instanceActionOpenExisting
	}
	if _, ok := err.(*exec.ExitError); ok {
		return instanceActionCancel
	}
	slog.Warn("instance: zenity failed; opening existing instance", "error", err)
	return instanceActionOpenExisting
}

func runHyprlandDialog(bin string) instanceAction {
	cmd := exec.Command(
		bin,
		"--title", instancePromptTitle,
		"--text", instancePromptMessage,
		"--buttons", instanceBtnCancel+";"+instanceBtnStartNew+";"+instanceBtnOpenExist,
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	choice := strings.TrimSpace(out.String())
	switch choice {
	case instanceBtnOpenExist:
		return instanceActionOpenExisting
	case instanceBtnStartNew:
		return instanceActionStartNew
	case instanceBtnCancel:
		return instanceActionCancel
	}
	if err != nil {
		if _, ok := err.(*exec.ExitError); ok {
			return instanceActionCancel
		}
		slog.Warn("instance: hyprland-dialog failed; opening existing instance", "error", err)
		return instanceActionOpenExisting
	}
	return instanceActionCancel
}
