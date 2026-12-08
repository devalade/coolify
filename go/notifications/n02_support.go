package notifications

import (
	"go.laravel.com/crypt"

	transport "app/internal/mail"
)

// n02Transport builds the transport of the email settings. Tests replace it to
// record what the channel would send.
var n02Transport = transport.NewTransport

func n02CryptString(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}

func n02String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func n02Int32(value *int32) int {
	if value == nil {
		return 0
	}

	return int(*value)
}
