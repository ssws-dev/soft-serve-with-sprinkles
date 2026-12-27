// Package companion is the service that puts Jujutsu's own server
// (jj-vcs/jj-server) beside the forge. In one process it is:
//
//   - a front door: a gRPC reverse proxy before jj-server that lets a call
//     through only if the caller's forge token may write to the forge
//     repository behind the project or repository the call names, and, for
//     a repository, only if it is the caller's own;
//   - provisioning: POST /jj/v1/repos/<forge repo> gives the caller their own
//     jj repository for that forge repository, created on first use;
//   - sync: bookmarks a user moves become branch pushes to the forge, made
//     with that user's own token, and pushes to the forge are imported into
//     every user's jj repository;
//   - work in progress: GET /jj/v1/repos/<forge repo>/wip lists what each
//     user has in jj that is on no forge branch, and .../wip/<commit> gives
//     one such change's diff, both to callers who may push there.
//
// It asks the forge about tokens over HTTP and talks Git to it as a client;
// it needs nothing from the forge's own code or disk.
package companion

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

// Config is what the service needs to know.
type Config struct {
	// Forge is the forge's HTTP address, e.g. http://127.0.0.1:23232.
	Forge string
	// ForgeToken is a forge token the service fetches with. It never pushes
	// with it: pushes use each user's own token.
	ForgeToken string
	// Upstream is jj-server's address, and UpstreamToken its static token.
	Upstream, UpstreamToken string
	// StateDir holds the state file and the Git mirrors.
	StateDir string
	// JJ is the jj build that has `jj server`; it runs the Git import.
	JJ string
	// PublicURL is the address clients reach the service at.
	PublicURL string
	// Runner is the address of a sprinkle-runner that may be asked to run a
	// change in progress, and RunnerSecret its trigger secret. Empty leaves
	// CI for work in progress off.
	Runner, RunnerSecret string
	// GrantSecret is the runner's -grant-secret. The runner shows the run of
	// a change in progress only to a visitor with a grant for the
	// repository's work-in-progress scope; with this set, the links the
	// work-in-progress list hands out carry one. Empty leaves the links
	// bare, and the run pages closed unless the runner shows everything.
	GrantSecret string
}

// New returns a service for cfg, with its state loaded from cfg.StateDir. It
// opens no listener and starts no loop: serve Handler, and call Tick on a
// timer.
func New(cfg Config) (*Service, error) {
	if cfg.Forge == "" || cfg.StateDir == "" || cfg.Upstream == "" {
		return nil, errors.New("the forge address, jj-server address and state directory are required")
	}
	u, err := url.Parse(cfg.Upstream)
	if err != nil || u.Host == "" {
		return nil, errors.New("the jj-server address is not a URL")
	}
	s := &Service{forge: strings.TrimSuffix(cfg.Forge, "/"), forgeToken: cfg.ForgeToken,
		upstream: cfg.Upstream, upToken: cfg.UpstreamToken, stateDir: cfg.StateDir, jj: cfg.JJ, public: cfg.PublicURL,
		client: &http.Client{Timeout: 10 * time.Second}, cache: map[string]cached{},
		tokens: map[string]string{}, waiting: map[string]bool{}}
	home := filepath.Join(cfg.StateDir, "home")
	if err := os.MkdirAll(filepath.Join(cfg.StateDir, "mirrors"), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	// The identity jj wants before it runs the Git import.
	if jjCfg := filepath.Join(home, "config.toml"); !exists(jjCfg) {
		_ = os.WriteFile(jjCfg, []byte("[user]\nname = \"sprinkle-jj\"\nemail = \"sprinkle-jj@localhost\"\n"), 0o600)
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	s.runner, s.runnerSecret = strings.TrimSuffix(cfg.Runner, "/"), cfg.RunnerSecret
	s.ci = newCIStore(cfg.StateDir)
	s.grantSecret = cfg.GrantSecret
	s.auto, s.tried = newAutoStore(cfg.StateDir), map[string]time.Time{}
	s.now, s.autoQuiet = time.Now, autoQuietDefault
	conn, err := grpc.NewClient(u.Host, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<20)))
	if err != nil {
		return nil, err
	}
	s.be, s.ops = pb.NewBackendServiceClient(conn), pb.NewOpStoreServiceClient(conn)
	s.ctx = metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+s.upToken)

	// jj-server speaks HTTP/2 without TLS on loopback.
	s.proxy = httputil.NewSingleHostReverseProxy(u)
	s.proxy.Transport = &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
	s.proxy.FlushInterval = -1
	return s, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Handler serves gRPC for jj clients and the service's own HTTP API, over
// HTTP/1 and over HTTP/2 without TLS.
func (s *Service) Handler() http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc"):
			s.grpc(w, r)
		case wipAutoPathRe.MatchString(r.URL.Path):
			s.wipAuto(w, r, wipAutoPathRe.FindStringSubmatch(r.URL.Path)[1])
		case wipCIPathRe.MatchString(r.URL.Path):
			m := wipCIPathRe.FindStringSubmatch(r.URL.Path)
			s.wipCI(w, r, m[1], m[2], m[3])
		case r.Method == http.MethodGet && wipDiffPathRe.MatchString(r.URL.Path):
			m := wipDiffPathRe.FindStringSubmatch(r.URL.Path)
			s.wipDiff(w, r, m[1], m[2])
		case strings.HasPrefix(r.URL.Path, "/jj/v1/repos/") && strings.HasSuffix(r.URL.Path, "/wip") && r.Method == http.MethodGet:
			s.wip(w, r)
		case strings.HasPrefix(r.URL.Path, "/jj/v1/repos/"):
			s.provision(w, r)
		case r.URL.Path == "/jj/v1/health":
			_, _ = io.WriteString(w, "ok\n")
		default:
			http.NotFound(w, r)
		}
	})
	return h2c.NewHandler(h, &http2.Server{})
}
