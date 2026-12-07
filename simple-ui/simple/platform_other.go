//go:build !windows

package simple

import (
	"errors"

	"github.com/dlcuy22/molow-simple/core"
)

type unsupportedRunner struct{}

func (unsupportedRunner) Run() error {
	return errors.New("simple-ui is only supported on Windows")
}

func newPlatformRunner(_ Config, _ *core.BackendClient) Runner {
	return unsupportedRunner{}
}
