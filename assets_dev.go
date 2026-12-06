//go:build !production

package routehelm

import (
	"embed"
	"io/fs"
)

//go:embed all:frontend/dist
var devFrontendAssets embed.FS

var FrontendAssets fs.FS = devFrontendAssets
