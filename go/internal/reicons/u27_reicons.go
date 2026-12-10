// Package reicons serves the outline icon sprite of the PHP application
// (App\Support\Reicons). The sprite file is the output of Reicons::sprite(),
// byte for byte; the test compares it with PHP when PHP is installed.
package reicons

import _ "embed"

// SpriteVersion is the version of the sprite URL, the first 12 characters of
// the xxh128 hash of the serialized icon list (Reicons::spriteUrl()). A changed
// icon set gets a new version, so the URL can be cached for a year.
const SpriteVersion = "4c3236f6cfaa"

// SpriteURL is the address that a page loads the sprite from.
func SpriteURL() string {
	return "/reicons.svg?v=" + SpriteVersion
}

//go:embed reicons.svg
var sprite string

// Sprite is the SVG document with one symbol per icon.
func Sprite() string {
	return sprite
}
