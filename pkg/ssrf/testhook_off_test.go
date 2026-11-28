//go:build !ssrftesthook

package ssrf

import (
	"errors"
	"testing"
)

// The loopback exemption the script tests use must not exist in an ordinary
// build: setting its environment variable changes nothing.
func TestAllowEnvIsInertWithoutTheBuildTag(t *testing.T) {
	t.Setenv("SOFT_SERVE_SSRF_TEST_ALLOW", "127.0.0.1:8080")

	if testAllow != nil {
		t.Fatal("testAllow is set in a build without the ssrftesthook tag")
	}
	if err := ValidateURL("http://127.0.0.1:8080/hook"); !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("ValidateURL(loopback) = %v, want ErrPrivateIP", err)
	}
	if _, err := NewSecureClient().Get("http://127.0.0.1:8080/hook"); !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("secure client reached loopback: err = %v, want ErrPrivateIP", err)
	}
}
