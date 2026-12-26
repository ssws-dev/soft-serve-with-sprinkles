package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/log/v2"
	"github.com/gorilla/mux"
	"ssws.dev/soft/pkg/config"
)

// jjCompanion stands in for the companion: cleartext HTTP/2, echoing what it
// was sent and finishing with a trailer, as a gRPC server does.
func jjCompanion(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Trailer", "Grpc-Status")
		w.Header().Set("X-Seen-Proto", r.Proto)
		w.Header().Set("X-Seen-Auth", r.Header.Get("Authorization"))
		w.Header().Set("X-Seen-Path", r.URL.Path)
		_, _ = w.Write(body)
		w.Header().Set("Grpc-Status", "0")
	}))
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	srv.Config.Protocols = p
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// jjFront is the forge's side: the router with the same logging wrapper the
// real server puts around it, served over cleartext HTTP/2.
func jjFront(t *testing.T, cfg *config.Config) *httptest.Server {
	t.Helper()
	ctx := config.WithContext(context.Background(), cfg)
	r := mux.NewRouter()
	JJController(ctx, r)
	r.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not jj", http.StatusNotFound)
	})
	srv := httptest.NewUnstartedServer(NewLoggingMiddleware(withTestContext(cfg, r), log.New(io.Discard)))
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	srv.Config.Protocols = p
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func h2cClient() *http.Client {
	p := new(http.Protocols)
	p.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: p}}
}

func TestJJ_PassesGRPCThroughWithTrailers(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.JJ.URL = jjCompanion(t).URL
	front := jjFront(t, cfg)

	req, _ := http.NewRequest(http.MethodPost, front.URL+"/jj_server.backend.BackendService/ReadCommit", strings.NewReader("frame"))
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Authorization", "Bearer user-token")
	res, err := h2cClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck
	body, _ := io.ReadAll(res.Body)
	if string(body) != "frame" {
		t.Errorf("body %q", body)
	}
	if got := res.Header.Get("X-Seen-Proto"); got != "HTTP/2.0" {
		t.Errorf("the companion was reached over %s; gRPC needs HTTP/2", got)
	}
	if got := res.Header.Get("X-Seen-Auth"); got != "Bearer user-token" {
		t.Errorf("the caller's token did not go through: %q", got)
	}
	if got := res.Header.Get("X-Seen-Path"); got != "/jj_server.backend.BackendService/ReadCommit" {
		t.Errorf("path %q", got)
	}
	if got := res.Trailer.Get("Grpc-Status"); got != "0" {
		t.Errorf("trailer Grpc-Status = %q; a gRPC client reads its result there", got)
	}
}

func TestJJ_PassesTheProvisioningAPIOverHTTP1(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.JJ.URL = jjCompanion(t).URL
	front := jjFront(t, cfg)

	req, _ := http.NewRequest(http.MethodPost, front.URL+"/jj/v1/repos/owner/repo", nil)
	req.Header.Set("Authorization", "token user-token")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck
	if res.StatusCode != http.StatusOK || res.Header.Get("X-Seen-Path") != "/jj/v1/repos/owner/repo" ||
		res.Header.Get("X-Seen-Auth") != "token user-token" {
		t.Errorf("status %d, path %q, auth %q", res.StatusCode, res.Header.Get("X-Seen-Path"), res.Header.Get("X-Seen-Auth"))
	}
}

func TestJJ_OffByDefault(t *testing.T) {
	cfg := config.DefaultConfig()
	front := jjFront(t, cfg)
	for _, path := range []string{"/jj/v1/repos/owner/repo", "/jj_server.backend.BackendService/ReadCommit"} {
		res, err := http.Post(front.URL+path, "application/grpc", nil)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close() //nolint:errcheck
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d with jj.url unset", path, res.StatusCode)
		}
	}
}

func TestJJ_OtherPathsAreNotProxied(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.JJ.URL = jjCompanion(t).URL
	front := jjFront(t, cfg)
	for _, path := range []string{"/jj/v2/x", "/jj", "/jjx/v1/a", "/api/v1/meta", "/jj_serverx"} {
		res, err := http.Get(front.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close() //nolint:errcheck
		if res.Header.Get("X-Seen-Path") != "" {
			t.Errorf("%s reached the companion", path)
		}
	}
}

func TestJJ_ConfigRejectsABadAddress(t *testing.T) {
	for _, raw := range []string{"127.0.0.1:28081", "ftp://x", "http://user:pw@host", "http://host/path", "http://host?x=1"} {
		cfg := config.DefaultConfig()
		cfg.JJ.URL = raw
		if err := cfg.Validate(); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
	cfg := config.DefaultConfig()
	cfg.JJ.URL = "http://127.0.0.1:28081"
	if err := cfg.Validate(); err != nil {
		t.Errorf("good address refused: %v", err)
	}
}
