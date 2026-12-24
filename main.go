package main

import (
	"embed"

	"github.com/dlcuy22/molow/backend"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var trayIcon []byte

//go:embed assets/4e4d23602ae1d2eb.png
var stockBackdrop []byte

func main() {
	backend.Run(assets, trayIcon, stockBackdrop)
}
