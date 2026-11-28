//go:build ssrftesthook

package ssrf

import "os"

// TestAllowEnv names the one host:port this binary may reach in spite of the
// SSRF checks. It exists so the script tests can deliver webhooks to a
// receiver on loopback instead of to a service on the internet.
//
// This file is compiled only with -tags ssrftesthook, which the script tests
// pass when they build the server. A release build does not contain it, and
// there the environment variable does nothing.
const TestAllowEnv = "SOFT_SERVE_SSRF_TEST_ALLOW"

func init() {
	testAllow = func(hostport string) bool {
		allowed := os.Getenv(TestAllowEnv)
		return allowed != "" && hostport == allowed
	}
}
