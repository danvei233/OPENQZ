package hyperv

import "testing"

func TestValidateProbeTarget(t *testing.T) {
	tests := []struct {
		target string
		valid  bool
	}{
		{target: "192.0.2.10", valid: true},
		{target: "2001:db8::10", valid: true},
		{target: "gateway.example.net", valid: true},
		{target: "localhost", valid: true},
		{target: "-bad.example", valid: false},
		{target: "bad name", valid: false},
		{target: "host.example/path", valid: false},
		{target: "224.0.0.1", valid: false},
		{target: "0.0.0.0", valid: false},
		{target: "", valid: false},
	}
	for _, test := range tests {
		t.Run(test.target, func(t *testing.T) {
			err := validateProbeTarget(test.target)
			if (err == nil) != test.valid {
				t.Fatalf("validateProbeTarget(%q) error = %v, valid want %t", test.target, err, test.valid)
			}
		})
	}
}
