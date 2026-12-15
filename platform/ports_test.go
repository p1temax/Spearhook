package platform

import "testing"

func TestValidatePublicPort(t *testing.T) {
	for _, blocked := range []uint{6000, 6665, 6666, 6667, 6668, 6669, 10080} {
		if err := ValidatePublicPort(blocked); err == nil {
			t.Fatalf("%d is browser-blocked and must be rejected", blocked)
		}
	}
	for _, allowed := range []uint{1, 80, 443, 8080, 9000, 65535} {
		if err := ValidatePublicPort(allowed); err != nil {
			t.Fatalf("%d should be allowed: %v", allowed, err)
		}
	}
	for _, invalid := range []uint{0, 65536} {
		if err := ValidatePublicPort(invalid); err == nil {
			t.Fatalf("%d must be rejected", invalid)
		}
	}
}
