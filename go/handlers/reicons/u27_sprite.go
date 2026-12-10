// Package reicons serves the icon sprite, as App\Http\Controllers\ReiconSpriteController does.
package reicons

import (
	"go.laravel.com/web"

	"app/internal/reicons"
)

// U27Sprite answers GET /reicons.svg. The URL carries a hash of the icons, so a
// changed icon set gets a new URL and the answer can be cached for a year.
func U27Sprite(*web.Request) *web.Response {
	return web.Text(reicons.Sprite()).
		WithHeader("Content-Type", "image/svg+xml").
		WithHeader("Cache-Control", "public, max-age=31536000, immutable")
}
