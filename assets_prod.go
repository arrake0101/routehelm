//go:build production

package routehelm

import (
	"embed"
	"io/fs"
)

//go:embed all:frontend/dist-embed
var prodFrontendPack embed.FS

var FrontendAssets fs.FS = newLazyPackedFS(
	prodFrontendPack,
	"frontend/dist-embed/assets.rhpack.bin",
	"frontend/dist-embed/assets.rhpack.gz",
)
