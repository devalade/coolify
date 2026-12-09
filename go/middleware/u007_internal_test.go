package middleware

import "testing"

func TestU007ParsesThePHPMaintenancePayload(t *testing.T) {
	data, err := u007ParsePHPArray(`a:4:{s:6:"secret";s:9:"let-me-in";s:5:"retry";i:60;s:6:"status";i:503;s:6:"except";a:1:{i:0;s:10:"webhooks/*";}}`)
	if err != nil {
		t.Fatalf("parse the payload: %v", err)
	}

	if data["secret"] != "let-me-in" {
		t.Errorf("secret = %v", data["secret"])
	}
	if data["retry"] != int64(60) {
		t.Errorf("retry = %v", data["retry"])
	}
	if data["status"] != int64(503) {
		t.Errorf("status = %v", data["status"])
	}

	except := u007StringList(data["except"])
	if len(except) != 1 || except[0] != "webhooks/*" {
		t.Errorf("except = %#v", data["except"])
	}
}

func TestU007ParsesBooleansAndNestedArrays(t *testing.T) {
	data, err := u007ParsePHPArray(`a:2:{s:5:"fresh";b:1;s:6:"nested";a:1:{s:3:"key";s:5:"value";}}`)
	if err != nil {
		t.Fatalf("parse the payload: %v", err)
	}

	if data["fresh"] != true {
		t.Errorf("fresh = %v", data["fresh"])
	}

	nested, ok := data["nested"].(map[string]any)
	if !ok || nested["key"] != "value" {
		t.Errorf("nested = %#v", data["nested"])
	}
}

func TestU007RejectsATruncatedPayload(t *testing.T) {
	for _, payload := range []string{
		`a:2:{s:5:"retry";i:60;}`,
		`s:5:"retry";`,
		`a:1:{s:5:"retry";O:8:"stdClass":0:{}}`,
	} {
		if _, err := u007ParsePHPArray(payload); err == nil {
			t.Errorf("%q parsed instead of failing", payload)
		}
	}
}
