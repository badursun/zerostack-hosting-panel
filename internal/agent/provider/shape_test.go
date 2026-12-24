package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestShapeKeepsVendorErrorCodesButNoText(t *testing.T) {
	got, _ := json.Marshal(jsonShape([]byte(`{"error":{"code":"model_not_found","message":"The model gpt-x does not exist","param":null,
		"type":"invalid_request_error"},"note":"secret text"}`)))
	s := string(got)
	for _, want := range []string{`"code":"string: model_not_found"`, `"type":"string: invalid_request_error"`, `"message":"string"`, `"note":"string"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	for _, value := range []string{"gpt-x", "secret text"} {
		if strings.Contains(s, value) {
			t.Errorf("value %q in %s", value, s)
		}
	}
	free, _ := json.Marshal(jsonShape([]byte(`{"error":{"code":"a sentence with spaces","type":123}}`)))
	if strings.Contains(string(free), "sentence") {
		t.Fatalf("free text kept: %s", free)
	}
}
