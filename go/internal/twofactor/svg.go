package twofactor

import (
	"fmt"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// SVG returns the QR code of content as an SVG document, the shape Fortify's
// twoFactorQrCodeSvg returns for the setup screen. size is the width and height
// in pixels.
func SVG(content string, size int) (string, error) {
	code, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("twofactor: encode the QR code: %w", err)
	}

	modules := code.Bitmap()
	total := len(modules)

	var squares strings.Builder
	for y, row := range modules {
		for x, dark := range row {
			if dark {
				fmt.Fprintf(&squares, "M%d %dh1v1h-1z", x, y)
			}
		}
	}

	var svg strings.Builder
	fmt.Fprintf(&svg,
		`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" shape-rendering="crispEdges">`,
		size, size, total, total)
	fmt.Fprintf(&svg, `<rect width="%d" height="%d" fill="#ffffff"/>`, total, total)
	fmt.Fprintf(&svg, `<path fill="#2d3748" d="%s"/></svg>`, squares.String())

	return svg.String(), nil
}
