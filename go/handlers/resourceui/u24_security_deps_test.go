package resourceui

import (
	"reflect"
	"testing"
)

// The image update runs nothing without its engines, so the production wiring
// must fill every one of them.
func TestU24UpdateDepsFillsEveryEngine(t *testing.T) {
	deps := u24UpdateDeps(nil, &u12Page{})
	values := reflect.ValueOf(deps)
	for index := 0; index < values.NumField(); index++ {
		name := values.Type().Field(index).Name
		if name == "Now" {
			continue
		}
		if values.Field(index).IsNil() {
			t.Errorf("ImageUpdateDeps.%s is not wired", name)
		}
	}
}
