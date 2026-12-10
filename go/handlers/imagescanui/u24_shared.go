package imagescanui

import "go.laravel.com/web"

// Download answers with a file.
func Download(name, contentType, content string) *web.Response {
	return download(name, contentType, content)
}

// SlugOf is Str::slug() for a file name.
func SlugOf(value string) string {
	return slugOf(value)
}

// Toast flashes a toast to the next page.
func Toast(r *web.Request, kind, message string) {
	toast(r, kind, message)
}
