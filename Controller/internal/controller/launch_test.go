package controller

import "testing"

func TestLocalTarget(t *testing.T) {
	for _, valid := range []string{"http://127.0.0.1:1122/#ticket=abc_DEF-123", "http://[::1]:1122/"} {
		if _, err := localTarget(valid); err != nil {
			t.Errorf("%s: %v", valid, err)
		}
	}
	for _, invalid := range []string{"http://example.com:8123/", "https://127.0.0.1:8123/", "http://127.0.0.1:90000/", "http://user@127.0.0.1:8123/", "http://127.0.0.1:8123/redirect", "http://127.0.0.1:8123//evil.com", "http://127.0.0.1:8123/?next=elsewhere", "http://127.0.0.1:8123/#ticket=x%22y"} {
		if _, err := localTarget(invalid); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}
