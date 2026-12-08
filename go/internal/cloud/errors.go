package cloud

import (
	"fmt"
	"regexp"
	"strings"
)

// APIError is the rejected request of Hetzner, DigitalOcean or Vultr. The
// provider message stays out of safeMessage(), so an API client reads only the
// status, the error code, and the field names the provider reported.
type APIError struct {
	Provider      string
	Message       string
	Status        int
	ErrorCode     *string
	InvalidFields []string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s API error: %s", e.Provider, e.Message)
}

var (
	errorCodePattern    = regexp.MustCompile(`^[a-z_]{1,64}$`)
	invalidFieldPattern = regexp.MustCompile(`(?i)^[a-z0-9_.\[\]]{1,64}$`)
)

// newAPIError normalizes the error code and the field names, keeping only
// values that look like identifiers, as the PHP exception does.
func newAPIError(provider, message string, status int, code any, fields []any) *APIError {
	err := &APIError{Provider: provider, Message: message, Status: status}

	if text, ok := code.(string); ok {
		lower := strings.ToLower(text)
		if errorCodePattern.MatchString(lower) {
			err.ErrorCode = &lower
		}
	}

	for _, field := range fields {
		name, ok := field.(string)
		if ok && invalidFieldPattern.MatchString(name) {
			err.InvalidFields = append(err.InvalidFields, name)
		}
	}

	return err
}

// SafeMessage is the text an API client may read. It is built from the status,
// the error code and the field names only, never from the provider message.
func (e *APIError) SafeMessage() string {
	provider := e.Provider

	switch {
	case e.ErrorCode != nil && *e.ErrorCode == "resource_limit_exceeded":
		return fmt.Sprintf("Your %s account has reached a resource limit, for example the server limit. Remove unused resources or ask %s for a higher limit.", provider, provider)
	case e.ErrorCode != nil && *e.ErrorCode == "resource_unavailable":
		return "The selected server type, image, or location is not available now. Select a different location or server type."
	case e.ErrorCode != nil && *e.ErrorCode == "uniqueness_error":
		return fmt.Sprintf("A resource with the same name already exists in your %s account, for example a server or an SSH key. Use a different name.", provider)
	case (e.ErrorCode != nil && *e.ErrorCode == "maintenance") || e.Status == 423 || e.Status >= 500:
		return fmt.Sprintf("%s cannot process the request now. Try again later.", provider)
	case e.Status == 401:
		return fmt.Sprintf("The %s API token is invalid or expired. Update the cloud provider token in Coolify.", provider)
	case e.Status == 403:
		return fmt.Sprintf("The %s API token does not have permission for this request. Use a token with read and write access.", provider)
	case e.Status == 404:
		return fmt.Sprintf("%s could not find a requested resource, for example the location, server type, image, or SSH key.", provider)
	case e.Status == 409:
		return fmt.Sprintf("%s rejected the request because of a conflict with an existing resource.", provider)
	case e.Status == 422:
		message := fmt.Sprintf("%s rejected the request as invalid. Check the selected values and your account limits.", provider)
		if len(e.InvalidFields) > 0 {
			message += " Invalid fields: " + strings.Join(e.InvalidFields, ", ") + "."
		}

		return message
	default:
		message := fmt.Sprintf("%s returned HTTP %d", provider, e.Status)
		if e.ErrorCode != nil {
			message += fmt.Sprintf(" (error code: %s)", *e.ErrorCode)
		}

		return message + "."
	}
}

// RateLimitError is the 429 answer of a provider. RetryAfter is nil when the
// provider sent no usable wait.
type RateLimitError struct {
	RetryAfter *int
}

func (e *RateLimitError) Error() string {
	return "Rate limit exceeded. Please try again later."
}

// HostingerError is a rejected Hostinger request. Status is the HTTP status,
// which the server state check reads to tell a deleted VPS from an outage.
type HostingerError struct {
	Status  int
	Message string
}

func (e *HostingerError) Error() string {
	return "Hostinger API error: " + e.Message
}

// HostingerOrderPendingError is a VPS order that Hostinger accepted but that
// waits for payment, so there is no virtual machine to set up yet.
type HostingerOrderPendingError struct {
	OrderID string
}

func (e *HostingerOrderPendingError) Error() string {
	return fmt.Sprintf("Hostinger order %s is waiting for payment. Finish the VPS setup in hPanel.", e.OrderID)
}

// StatusCode returns the HTTP status of a provider error, or false when err is
// not one.
func StatusCode(err error) (int, bool) {
	switch typed := err.(type) {
	case *APIError:
		return typed.Status, true
	case *HostingerError:
		return typed.Status, true
	default:
		return 0, false
	}
}
