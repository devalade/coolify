package feature_test

import (
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// TestTheDevKitPageRendersOnlyOnALocalInstance is the U-KIT gate: the component
// review page exists on a local instance and nowhere else.
func TestTheDevKitPageRendersOnlyOnALocalInstance(t *testing.T) {
	tests.New(t, laraveltest.Env(map[string]string{"APP_ENV": "local"})).
		Get("/dev/kit").
		AssertOK().
		AssertInertia("Dev/Kit")

	tests.New(t).Get("/dev/kit").AssertNotFound()
}
