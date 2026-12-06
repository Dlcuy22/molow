package main

import (
	"embed"

	"github.com/dlcuy22/molow/backend"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var trayIcon []byte

func main() {
	backend.Run(assets, trayIcon)
}
