//go:build ssrftesthook

package ssrf

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// With the tag, exactly the named host:port gets through; every other
// loopback address is still refused.
func TestAllowEnvExemptsOnlyTheNamedAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	t.Setenv(TestAllowEnv, strings.TrimPrefix(srv.URL, "http://"))

	if err := ValidateURL(srv.URL + "/hook"); err != nil {
		t.Fatalf("ValidateURL(allowed) = %v", err)
	}
	res, err := NewSecureClient().Get(srv.URL + "/hook")
	if err != nil {
		t.Fatalf("secure client to the allowed address: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", res.StatusCode)
	}

	if err := ValidateURL("http://127.0.0.1:1/hook"); !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("ValidateURL(other loopback port) = %v, want ErrPrivateIP", err)
	}
	if _, err := NewSecureClient().Get("http://127.0.0.1:1/hook"); !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("secure client to another loopback port: err = %v, want ErrPrivateIP", err)
	}

	t.Setenv(TestAllowEnv, "")
	if err := ValidateURL(srv.URL + "/hook"); !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("ValidateURL with the variable empty = %v, want ErrPrivateIP", err)
	}
}
