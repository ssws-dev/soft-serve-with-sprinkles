package web

import (
	"context"
	"net/http"
	"net/http/httputil"
	"net/url"

	"charm.land/log/v2"
	"github.com/gorilla/mux"
	"ssws.dev/soft/pkg/config"
)

// JJController passes Jujutsu's own protocol on to the companion service
// named by jj.url: its provisioning API under /jj/v1/ and the gRPC services
// of jj-server, whose paths all begin /jj_server. Without jj.url it
// registers nothing.
//
// The server does not decide who may call what. The companion asks this
// server about the caller's token on every call, so the request goes on
// unchanged, Authorization header included.
func JJController(ctx context.Context, r *mux.Router) {
	cfg := config.FromContext(ctx)
	if cfg.JJ.URL == "" {
		return
	}
	target, err := url.Parse(cfg.JJ.URL)
	if err != nil {
		log.FromContext(ctx).Error("jj: bad jj.url; jj is off", "err", err)
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
		},
		// gRPC streams in both directions; nothing may wait in a buffer.
		FlushInterval: -1,
	}
	if target.Scheme == "http" {
		// gRPC is HTTP/2 only, so speak it to the companion without TLS.
		p := new(http.Protocols)
		p.SetUnencryptedHTTP2(true)
		proxy.Transport = &http.Transport{Protocols: p}
	}
	r.PathPrefix("/jj/v1/").Handler(proxy)
	r.PathPrefix("/jj_server.").Handler(proxy)
}
