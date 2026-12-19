package proxy

import "testing"

func TestFormsUpstreamFromOrigin(t *testing.T) {
	cases := map[string]string{
		"http://zerostack-origin:8081": "http://zerostack-control:8082",
		"http://origin:8081":           "http://control:8082",
		"http://127.0.0.1:8081":        "http://127.0.0.1:8082",
		"https://origin":               "https://control:8082",
		"http://backend:9000":          "http://backend:8082",
		"":                             "",
		"not a url":                    "",
	}
	for in, want := range cases {
		if got := FormsUpstreamFromOrigin(in); got != want {
			t.Errorf("FormsUpstreamFromOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}
