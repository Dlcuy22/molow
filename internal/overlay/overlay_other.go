//go:build !windows

package overlay

import "image"

// Supported reports whether the overlay window can run on this platform, which in this case
// is not supported for non windows.
func Supported() bool { return false }

type Controller struct{}

func NewController(onHotkey func()) *Controller { return &Controller{} }

func (c *Controller) Start() error { return nil }

func (c *Controller) Close() {}

func (c *Controller) SetEnabled(enabled bool) {}

func (c *Controller) SetModel(m Model) {}

func (c *Controller) SetBands(bands [Bands]float64) {}

func (c *Controller) SetCover(id string, img image.Image) {}
