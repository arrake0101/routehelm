package routehelm

import "embed"

//go:embed all:frontend/dist
var FrontendAssets embed.FS

//go:embed build/appicon.png
var TrayIcon []byte
