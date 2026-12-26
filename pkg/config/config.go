package config

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/caarlos0/env/v11"
	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/sshutils"
	"ssws.dev/soft/pkg/ssrf"
	"ssws.dev/soft/pkg/utils"
)

var binPath = "soft"

const (
	// StrictHostKeyCheckingAcceptNew records an unknown host key on first
	// contact and refuses a changed one afterwards.
	StrictHostKeyCheckingAcceptNew = "accept-new"
	// StrictHostKeyCheckingYes refuses any host not already in known_hosts.
	StrictHostKeyCheckingYes = "yes"
)

// SSHConfig is the configuration for the SSH server.
type SSHConfig struct {
	// Enabled toggles the SSH server on/off
	Enabled bool `env:"ENABLED" yaml:"enabled"`

	// ListenAddr is the address on which the SSH server will listen.
	ListenAddr string `env:"LISTEN_ADDR" yaml:"listen_addr"`

	// PublicURL is the public URL of the SSH server.
	PublicURL string `env:"PUBLIC_URL" yaml:"public_url"`

	// KeyPath is the path to the SSH server's private key.
	KeyPath string `env:"KEY_PATH" yaml:"key_path"`

	// ClientKeyPath is the path to the server's client private key.
	ClientKeyPath string `env:"CLIENT_KEY_PATH" yaml:"client_key_path"`

	// ClientStrictHostKeyChecking is the StrictHostKeyChecking value the
	// server passes to ssh when cloning or syncing from ssh remotes. Valid
	// values are "accept-new" (record a host key on first contact, refuse a
	// changed one) and "yes" (only hosts already in known_hosts).
	ClientStrictHostKeyChecking string `env:"CLIENT_STRICT_HOST_KEY_CHECKING" yaml:"client_strict_host_key_checking"`

	// ClientAllowedHosts lists the ssh hosts users may import from or mirror.
	// The client key is presented to every one of them. Entries are
	// hostnames, IP addresses, or CIDR ranges with an optional port. When
	// empty, only server admins may use ssh remotes.
	ClientAllowedHosts []string `env:"CLIENT_ALLOWED_HOSTS" yaml:"client_allowed_hosts"`

	// MaxTimeout is the maximum number of seconds a connection can take.
	MaxTimeout int `env:"MAX_TIMEOUT" yaml:"max_timeout"`

	// IdleTimeout is the number of seconds a connection can be idle before it is closed.
	IdleTimeout int `env:"IDLE_TIMEOUT" yaml:"idle_timeout"`

	// allowedHosts is ClientAllowedHosts parsed by Validate.
	allowedHosts ssrf.AllowedHosts
}

// AllowedHosts returns the parsed ssh allowlist. It is empty until Validate
// has run.
func (c *SSHConfig) AllowedHosts() ssrf.AllowedHosts {
	return c.allowedHosts
}

// GitConfig is the Git daemon configuration for the server.
type GitConfig struct {
	// Enabled toggles the Git daemon on/off
	Enabled bool `env:"ENABLED" yaml:"enabled"`

	// ListenAddr is the address on which the Git daemon will listen.
	ListenAddr string `env:"LISTEN_ADDR" yaml:"listen_addr"`

	// PublicURL is the public URL of the Git daemon server.
	PublicURL string `env:"PUBLIC_URL" yaml:"public_url"`

	// MaxTimeout is the maximum number of seconds a connection can take.
	MaxTimeout int `env:"MAX_TIMEOUT" yaml:"max_timeout"`

	// IdleTimeout is the number of seconds a connection can be idle before it is closed.
	IdleTimeout int `env:"IDLE_TIMEOUT" yaml:"idle_timeout"`

	// MaxConnections is the maximum number of concurrent connections.
	MaxConnections int `env:"MAX_CONNECTIONS" yaml:"max_connections"`
}

// CORSConfig is the CORS configuration for the server.
type CORSConfig struct {
	AllowedHeaders []string `env:"ALLOWED_HEADERS" yaml:"allowed_headers"`

	AllowedOrigins []string `env:"ALLOWED_ORIGINS" yaml:"allowed_origins"`

	AllowedMethods []string `env:"ALLOWED_METHODS" yaml:"allowed_methods"`
}

// HTTPConfig is the HTTP configuration for the server.
type HTTPConfig struct {
	// Enabled toggles the HTTP server on/off
	Enabled bool `env:"ENABLED" yaml:"enabled"`

	// ListenAddr is the address on which the HTTP server will listen.
	ListenAddr string `env:"LISTEN_ADDR" yaml:"listen_addr"`

	// TLSKeyPath is the path to the TLS private key.
	TLSKeyPath string `env:"TLS_KEY_PATH" yaml:"tls_key_path"`

	// TLSCertPath is the path to the TLS certificate.
	TLSCertPath string `env:"TLS_CERT_PATH" yaml:"tls_cert_path"`

	// PublicURL is the public URL of the HTTP server.
	PublicURL string `env:"PUBLIC_URL" yaml:"public_url"`

	// CORS is the cross-origin configuration for the HTTP server.
	CORS CORSConfig `envPrefix:"CORS_" yaml:"cors"`
}

// StatsConfig is the configuration for the stats server.
type StatsConfig struct {
	// Enabled toggles the Stats server on/off
	Enabled bool `env:"ENABLED" yaml:"enabled"`

	// ListenAddr is the address on which the stats server will listen.
	ListenAddr string `env:"LISTEN_ADDR" yaml:"listen_addr"`
}

// JJConfig points the server at an optional companion service that serves
// Jujutsu's own protocol for its repositories. Off unless URL is set.
type JJConfig struct {
	// URL is the companion's address. When set, the HTTP server passes
	// Jujutsu's calls (/jj/v1/ and the /jj_server.* gRPC services) on to
	// it, and accepts cleartext HTTP/2 so gRPC can reach it through a
	// reverse proxy. The companion checks every caller itself.
	URL string `env:"URL" yaml:"url"`
}

// LogConfig is the logger configuration.
type LogConfig struct {
	// Format is the format of the logs.
	// Valid values are "json", "logfmt", and "text".
	Format string `env:"FORMAT" yaml:"format"`

	// Time format for the log `ts` field.
	// Format must be described in Golang's time format.
	TimeFormat string `env:"TIME_FORMAT" yaml:"time_format"`

	// Path to a file to write logs to.
	// If not set, logs will be written to stderr.
	Path string `env:"PATH" yaml:"path"`
}

// DBConfig is the database connection configuration.
type DBConfig struct {
	// Driver is the driver for the database.
	Driver string `env:"DRIVER" yaml:"driver"`

	// DataSource is the database data source name.
	DataSource string `env:"DATA_SOURCE" yaml:"data_source"`
}

// LFSConfig is the configuration for Git LFS.
type LFSConfig struct {
	// Enabled is whether or not Git LFS is enabled.
	Enabled bool `env:"ENABLED" yaml:"enabled"`

	// SSHEnabled is whether or not Git LFS over SSH is enabled.
	// This is only used if LFS is enabled.
	SSHEnabled bool `env:"SSH_ENABLED" yaml:"ssh_enabled"`
}

// JobsConfig is the configuration for cron jobs.
type JobsConfig struct {
	MirrorPull string `env:"MIRROR_PULL" yaml:"mirror_pull"`
}

// ReleasesConfig is the configuration for release assets.
type ReleasesConfig struct {
	// MaxAssetSize is the maximum size in bytes of a single uploaded
	// release asset.
	MaxAssetSize int64 `env:"MAX_ASSET_SIZE" yaml:"max_asset_size"`
}

// StatusesConfig is the configuration for commit statuses.
type StatusesConfig struct {
	// MirrorCINotes mirrors final commit statuses into git-appraise's
	// refs/notes/devtools/ci notes inside the repository, so CI results
	// travel with clones.
	MirrorCINotes bool `env:"MIRROR_CI_NOTES" yaml:"mirror_ci_notes"`

	// RunnerURL is the base URL of this instance's CI runner, as it appears
	// in the status links the runner posts. Together with GrantSecret it
	// lets the runner show a private repository's runs to the people who
	// may read the repository: status links under this URL get a
	// short-lived grant attached when they are handed to such a caller.
	//
	// An instance with more than one runner (a fallback, say) lists every
	// runner's URL here, separated by commas or spaces. They all share
	// GrantSecret.
	//
	// The forge also reads run logs from the runner itself, to show them in
	// its own pages and over SSH. When it cannot reach a runner at the
	// address its links use, write the entry as LINK=FETCH: the address in
	// the links, then the one the forge should fetch from, for example
	// "https://ci.example.com=http://10.0.0.5:8977".
	RunnerURL string `env:"RUNNER_URL" yaml:"runner_url"`

	// GrantSecret is the secret shared with the runner (its -grant-secret)
	// that run grants are signed with. Empty switches grants off.
	GrantSecret string `env:"GRANT_SECRET" yaml:"grant_secret"`
}

// RunnerEndpoint is one CI runner: the base URL its status links use, and
// the base URL the forge fetches run logs from (the same unless configured).
type RunnerEndpoint struct {
	Link  string
	Fetch string
}

// Runners returns the runners listed in RunnerURL.
func (c StatusesConfig) Runners() []RunnerEndpoint {
	var out []RunnerEndpoint
	for _, f := range strings.FieldsFunc(c.RunnerURL, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	}) {
		link, fetch, ok := strings.Cut(f, "=")
		if !ok {
			fetch = link
		}
		out = append(out, RunnerEndpoint{Link: link, Fetch: fetch})
	}
	return out
}

// RunnerURLs returns the base URLs that the runners' status links use.
func (c StatusesConfig) RunnerURLs() []string {
	var out []string
	for _, r := range c.Runners() {
		out = append(out, r.Link)
	}
	return out
}

// SkinPalette is one color mode (light or dark) of a skin. Every value is a
// CSS hex color ("#rgb" or "#rrggbb"); an empty value keeps the default.
type SkinPalette struct {
	// Accent is the brand color: links, the active tab, the name chip.
	Accent string `env:"ACCENT" yaml:"accent"`

	// Surface is the page background.
	Surface string `env:"SURFACE" yaml:"surface"`

	// SurfaceAlt is the warm fill used for panels and hover states.
	SurfaceAlt string `env:"SURFACE_ALT" yaml:"surface_alt"`

	// OK is the success color (passing CI, additions in diffs).
	OK string `env:"OK" yaml:"ok"`

	// Info is the secondary accent (branches, informational badges).
	Info string `env:"INFO" yaml:"info"`
}

// SkinConfig is the per-instance look of the web UI: a wordmark, a logo, and
// accent colors for light and dark mode. Every field is optional; the zero
// value is the stock "Soft Serve with Sprinkles" dessert palette.
type SkinConfig struct {
	// Title replaces the "Soft Serve with Sprinkles" wordmark in the header
	// and the browser tab.
	Title string `env:"TITLE" yaml:"title"`

	// Logo is the path to an image file (svg, png, webp, ico, jpg) served as
	// the header logo. Relative paths resolve inside the data directory, and
	// the file must live inside it.
	Logo string `env:"LOGO" yaml:"logo"`

	// Favicon is the path to the browser-tab icon, same rules as Logo. When
	// empty the logo is used.
	Favicon string `env:"FAVICON" yaml:"favicon"`

	// Light is the palette for light mode.
	Light SkinPalette `envPrefix:"LIGHT_" yaml:"light"`

	// Dark is the palette for dark mode.
	Dark SkinPalette `envPrefix:"DARK_" yaml:"dark"`

	// Theme is the color mode a first-time visitor gets ("light" or "dark")
	// instead of following their OS preference. Their own toggle still wins
	// once used. Empty keeps the OS preference.
	Theme string `env:"THEME" yaml:"theme"`

	// Font is a CSS font-family list for the whole UI, e.g.
	// "'JetBrains Mono', ui-monospace, monospace". Family names, commas,
	// quotes and hyphens only. Empty keeps the stock sans-serif stack.
	Font string `env:"FONT" yaml:"font"`

	// FontURL is an http(s) stylesheet the page loads before first paint,
	// typically a Google Fonts CSS URL that provides the family named in
	// Font. Empty loads nothing.
	FontURL string `env:"FONT_URL" yaml:"font_url"`

	// Scripts are extra <script> tags for this skin's pages, meant for a
	// self-chosen analytics script (Plausible, Umami, GoatCounter). Nothing
	// is loaded unless listed here. YAML only; no environment form.
	Scripts []SkinScript `env:"-" yaml:"scripts"`
}

// SkinScript is one external script a skin adds to its pages. It is written
// as <script defer src="Src" data-…="…">; only data-* attributes are
// accepted, so the config can name a script and hand it settings but cannot
// put markup or inline code in the page.
type SkinScript struct {
	// Src is the absolute http(s) URL of the script.
	Src string `env:"-" yaml:"src"`

	// Attrs are data-* attributes for the tag, e.g. data-domain.
	Attrs map[string]string `env:"-" yaml:"attrs"`
}

// TenantConfig is one white-labeled view of the instance ("white-label
// lite"): requests arriving on any of Hosts wear Skin and see only the
// repositories whose names start with Prefix. It is a presentation boundary,
// not a security one: users, keys, admins and the SSH TUI are instance-wide.
//
// Tenants are YAML-only; there is no environment form for a list of them.
type TenantConfig struct {
	// Hosts are the request Host names (no scheme, no port) that select this
	// tenant. Matching is case-insensitive.
	Hosts []string `env:"-" yaml:"hosts"`

	// Prefix is the repository name prefix this tenant owns, e.g. "example/".
	// Validate normalizes it to have no leading slash and one trailing slash.
	Prefix string `env:"-" yaml:"prefix"`

	// Skin is the look served on this tenant's hosts; same rules as the
	// top-level skin.
	Skin SkinConfig `env:"-" yaml:"skin"`

	// Landing, when set, is a Markdown file in one of the tenant's own
	// repositories that the web home page renders at the tenant root: a
	// pitch plus links to the repos, living in git next to the code.
	Landing *LandingConfig `env:"-" yaml:"landing"`
}

// LandingConfig points at the Markdown file a tenant shows on its home page.
type LandingConfig struct {
	// Repo is the repository holding the landing file. It must be inside the
	// tenant's prefix; it need not exist yet (a missing repo or file is just
	// "no landing page" at request time). Visitors who cannot read the repo
	// see no landing page either, so it is normally a public one.
	Repo string `env:"-" yaml:"repo"`

	// Path is the file to render, relative to the repository root. Empty
	// means the repository's README, found the same way the repo page does.
	Path string `env:"-" yaml:"path"`

	// Ref is the branch, tag or commit to read from; empty is HEAD.
	Ref string `env:"-" yaml:"ref"`

	// HideRepos drops the repository list from the tenant's home page, for a
	// landing page that links to its repos itself.
	HideRepos bool `env:"-" yaml:"hide_repos"`
}

// Allows reports whether a repository name belongs to this tenant. A nil
// tenant (the bare instance) allows everything.
//
// The name is judged in its canonical form, the one every lookup resolves
// it to. Judging the spelling the caller sent would let "team/.git" or
// "team/x/..git" pass a "team/" prefix check and then resolve to the
// repository "team", which the tenant does not own.
func (t *TenantConfig) Allows(repo string) bool {
	return t == nil || strings.HasPrefix(utils.SanitizeRepo(repo), t.Prefix)
}

// Config is the configuration for Soft Serve.
type Config struct {
	// Name is the name of the server.
	Name string `env:"NAME" yaml:"name"`

	// SSH is the configuration for the SSH server.
	SSH SSHConfig `envPrefix:"SSH_" yaml:"ssh"`

	// Git is the configuration for the Git daemon.
	Git GitConfig `envPrefix:"GIT_" yaml:"git"`

	// HTTP is the configuration for the HTTP server.
	HTTP HTTPConfig `envPrefix:"HTTP_" yaml:"http"`

	// Stats is the configuration for the stats server.
	Stats StatsConfig `envPrefix:"STATS_" yaml:"stats"`

	// JJ is the configuration for the optional Jujutsu companion service.
	JJ JJConfig `envPrefix:"JJ_" yaml:"jj"`

	// Log is the logger configuration.
	Log LogConfig `envPrefix:"LOG_" yaml:"log"`

	// DB is the database configuration.
	DB DBConfig `envPrefix:"DB_" yaml:"db"`

	// LFS is the configuration for Git LFS.
	LFS LFSConfig `envPrefix:"LFS_" yaml:"lfs"`

	// Jobs is the configuration for cron jobs
	Jobs JobsConfig `envPrefix:"JOBS_" yaml:"jobs"`

	// Releases is the configuration for release assets.
	Releases ReleasesConfig `envPrefix:"RELEASES_" yaml:"releases"`

	// Statuses is the configuration for commit statuses.
	Statuses StatusesConfig `envPrefix:"STATUSES_" yaml:"statuses"`

	// Skin is the per-instance look of the web UI.
	Skin SkinConfig `envPrefix:"SKIN_" yaml:"skin"`

	// Tenants are the white-labeled hostnames served by this instance.
	Tenants []TenantConfig `env:"-" yaml:"tenants"`

	// InitialAdminKeys is a list of public keys that will be added to the list of admins.
	InitialAdminKeys []string `env:"INITIAL_ADMIN_KEYS" envSeparator:"\n" yaml:"initial_admin_keys"`

	// AnonAccess overrides the access level for anonymous users.
	//
	// If set (non-nil), this takes precedence over the "anon-access" value
	// stored in the database (see the `settings` command) on every read, for
	// as long as it remains set. It is not a one-time default: it behaves
	// like InitialAdminKeys, not like a seed value. Invalid values are
	// rejected at parse time by AccessLevel's TextUnmarshaler.
	//
	// This is intended for scripted, non-production bootstrapping only.
	AnonAccess *access.AccessLevel `env:"ANON_ACCESS" yaml:"anon_access"`

	// AllowKeyless overrides whether keyless (no public key) connections
	// are allowed.
	//
	// If set (non-nil), this takes precedence over the "allow-keyless"
	// value stored in the database on every read, same as AnonAccess above.
	// A nil value means "no override": fall back to the database.
	AllowKeyless *bool `env:"ALLOW_KEYLESS" yaml:"allow_keyless"`

	// DefaultRepo is a repository name to create on boot if it does not
	// already exist. Leave empty to disable.
	DefaultRepo string `env:"DEFAULT_REPO" yaml:"default_repo"`

	// DataPath is the path to the directory where Soft Serve will store its data.
	DataPath string `env:"DATA_PATH" yaml:"-"`
}

// Environ returns the config as a list of environment variables.
func (c *Config) Environ() []string {
	envs := []string{
		fmt.Sprintf("SOFT_SERVE_BIN_PATH=%s", binPath),
	}
	if c == nil {
		return envs
	}

	// TODO: do this dynamically
	envs = append(envs, []string{
		fmt.Sprintf("SOFT_SERVE_CONFIG_LOCATION=%s", c.ConfigPath()),
		fmt.Sprintf("SOFT_SERVE_DATA_PATH=%s", c.DataPath),
		fmt.Sprintf("SOFT_SERVE_NAME=%s", c.Name),
		fmt.Sprintf("SOFT_SERVE_INITIAL_ADMIN_KEYS=%s", strings.Join(c.InitialAdminKeys, "\n")),
		fmt.Sprintf("SOFT_SERVE_DEFAULT_REPO=%s", c.DefaultRepo),
		fmt.Sprintf("SOFT_SERVE_SSH_ENABLED=%t", c.SSH.Enabled),
		fmt.Sprintf("SOFT_SERVE_SSH_LISTEN_ADDR=%s", c.SSH.ListenAddr),
		fmt.Sprintf("SOFT_SERVE_SSH_PUBLIC_URL=%s", c.SSH.PublicURL),
		fmt.Sprintf("SOFT_SERVE_SSH_KEY_PATH=%s", c.SSH.KeyPath),
		fmt.Sprintf("SOFT_SERVE_SSH_CLIENT_KEY_PATH=%s", c.SSH.ClientKeyPath),
		fmt.Sprintf("SOFT_SERVE_SSH_CLIENT_STRICT_HOST_KEY_CHECKING=%s", c.SSH.ClientStrictHostKeyChecking),
		fmt.Sprintf("SOFT_SERVE_SSH_CLIENT_ALLOWED_HOSTS=%s", strings.Join(c.SSH.ClientAllowedHosts, ",")),
		fmt.Sprintf("SOFT_SERVE_SSH_MAX_TIMEOUT=%d", c.SSH.MaxTimeout),
		fmt.Sprintf("SOFT_SERVE_SSH_IDLE_TIMEOUT=%d", c.SSH.IdleTimeout),
		fmt.Sprintf("SOFT_SERVE_GIT_ENABLED=%t", c.Git.Enabled),
		fmt.Sprintf("SOFT_SERVE_GIT_LISTEN_ADDR=%s", c.Git.ListenAddr),
		fmt.Sprintf("SOFT_SERVE_GIT_PUBLIC_URL=%s", c.Git.PublicURL),
		fmt.Sprintf("SOFT_SERVE_GIT_MAX_TIMEOUT=%d", c.Git.MaxTimeout),
		fmt.Sprintf("SOFT_SERVE_GIT_IDLE_TIMEOUT=%d", c.Git.IdleTimeout),
		fmt.Sprintf("SOFT_SERVE_GIT_MAX_CONNECTIONS=%d", c.Git.MaxConnections),
		fmt.Sprintf("SOFT_SERVE_HTTP_ENABLED=%t", c.HTTP.Enabled),
		fmt.Sprintf("SOFT_SERVE_HTTP_LISTEN_ADDR=%s", c.HTTP.ListenAddr),
		fmt.Sprintf("SOFT_SERVE_HTTP_TLS_KEY_PATH=%s", c.HTTP.TLSKeyPath),
		fmt.Sprintf("SOFT_SERVE_HTTP_TLS_CERT_PATH=%s", c.HTTP.TLSCertPath),
		fmt.Sprintf("SOFT_SERVE_HTTP_PUBLIC_URL=%s", c.HTTP.PublicURL),
		fmt.Sprintf("SOFT_SERVE_HTTP_CORS_ALLOWED_HEADERS=%s", strings.Join(c.HTTP.CORS.AllowedHeaders, ",")),
		fmt.Sprintf("SOFT_SERVE_HTTP_CORS_ALLOWED_ORIGINS=%s", strings.Join(c.HTTP.CORS.AllowedOrigins, ",")),
		fmt.Sprintf("SOFT_SERVE_HTTP_CORS_ALLOWED_METHODS=%s", strings.Join(c.HTTP.CORS.AllowedMethods, ",")),
		fmt.Sprintf("SOFT_SERVE_STATS_ENABLED=%t", c.Stats.Enabled),
		fmt.Sprintf("SOFT_SERVE_STATS_LISTEN_ADDR=%s", c.Stats.ListenAddr),
		fmt.Sprintf("SOFT_SERVE_LOG_FORMAT=%s", c.Log.Format),
		fmt.Sprintf("SOFT_SERVE_LOG_TIME_FORMAT=%s", c.Log.TimeFormat),
		fmt.Sprintf("SOFT_SERVE_DB_DRIVER=%s", c.DB.Driver),
		fmt.Sprintf("SOFT_SERVE_DB_DATA_SOURCE=%s", c.DB.DataSource),
		fmt.Sprintf("SOFT_SERVE_LFS_ENABLED=%t", c.LFS.Enabled),
		fmt.Sprintf("SOFT_SERVE_LFS_SSH_ENABLED=%t", c.LFS.SSHEnabled),
		fmt.Sprintf("SOFT_SERVE_JOBS_MIRROR_PULL=%s", c.Jobs.MirrorPull),
	}...)

	// AnonAccess and AllowKeyless are tri-state overrides: only emit them
	// when explicitly set, so a subprocess parsing these envs sees the same
	// "unset" state (rather than an empty string coercing to a zero value).
	if c.AnonAccess != nil {
		envs = append(envs, fmt.Sprintf("SOFT_SERVE_ANON_ACCESS=%s", c.AnonAccess.String()))
	}

	if c.AllowKeyless != nil {
		envs = append(envs, fmt.Sprintf("SOFT_SERVE_ALLOW_KEYLESS=%t", *c.AllowKeyless))
	}

	return envs
}

// IsDebug returns true if the server is running in debug mode.
func IsDebug() bool {
	debug, _ := strconv.ParseBool(os.Getenv("SOFT_SERVE_DEBUG"))
	return debug
}

// IsVerbose returns true if the server is running in verbose mode.
// Verbose mode is only enabled if debug mode is enabled.
func IsVerbose() bool {
	verbose, _ := strconv.ParseBool(os.Getenv("SOFT_SERVE_VERBOSE"))
	return IsDebug() && verbose
}

// parseFile parses the given file as a configuration file.
// The file must be in YAML format.
func parseFile(cfg *Config, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}

	defer f.Close() //nolint: errcheck
	if err := yaml.NewDecoder(f).Decode(cfg); err != nil {
		return fmt.Errorf("decode config: %w", err)
	}

	return cfg.Validate()
}

// ParseFile parses the config from the default file path.
// This also calls Validate() on the config.
func (c *Config) ParseFile() error {
	return parseFile(c, c.ConfigPath())
}

// parseEnv parses the environment variables as a configuration file.
func parseEnv(cfg *Config) error {
	// Merge initial admin keys from both config file and environment variables.
	initialAdminKeys := append([]string{}, cfg.InitialAdminKeys...)

	// Override with environment variables
	if err := env.ParseWithOptions(cfg, env.Options{
		Prefix: "SOFT_SERVE_",
	}); err != nil {
		return fmt.Errorf("parse environment variables: %w", err)
	}

	// Merge initial admin keys from environment variables.
	if initialAdminKeysEnv := os.Getenv("SOFT_SERVE_INITIAL_ADMIN_KEYS"); initialAdminKeysEnv != "" {
		cfg.InitialAdminKeys = append(cfg.InitialAdminKeys, initialAdminKeys...)
	}

	return cfg.Validate()
}

// ParseEnv parses the config from the environment variables.
// This also calls Validate() on the config.
func (c *Config) ParseEnv() error {
	return parseEnv(c)
}

// Parse parses the config from the default file path and environment variables.
// This also calls Validate() on the config.
func (c *Config) Parse() error {
	if err := c.ParseFile(); err != nil {
		return err
	}

	return c.ParseEnv()
}

// writeConfig writes the configuration to the given file.
func writeConfig(cfg *Config, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), os.ModePerm); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(newConfigFile(cfg)), 0o644) //nolint: errcheck, gosec
}

// WriteConfig writes the configuration to the default file.
func (c *Config) WriteConfig() error {
	return writeConfig(c, c.ConfigPath())
}

// DefaultDataPath returns the path to the data directory.
// It uses the SOFT_SERVE_DATA_PATH environment variable if set, otherwise it
// uses "data".
func DefaultDataPath() string {
	dp := os.Getenv("SOFT_SERVE_DATA_PATH")
	if dp == "" {
		dp = "data"
	}

	return dp
}

// ConfigPath returns the path to the config file.
func (c *Config) ConfigPath() string { //nolint:revive
	// If we have a custom config location set, then use that.
	if path := os.Getenv("SOFT_SERVE_CONFIG_LOCATION"); exist(path) {
		return path
	}

	// Otherwise, look in the data path.
	return filepath.Join(c.DataPath, "config.yaml")
}

func exist(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Exist returns true if the config file exists.
func (c *Config) Exist() bool {
	return exist(c.ConfigPath())
}

// DefaultConfig returns the default Config. All the path values are relative
// to the data directory.
// Use Validate() to validate the config and ensure absolute paths.
func DefaultConfig() *Config {
	return &Config{
		Name: "Soft Serve",
		// DefaultRepo: "",
		DataPath: DefaultDataPath(),
		SSH: SSHConfig{
			Enabled:                     true,
			ListenAddr:                  ":23231",
			PublicURL:                   "ssh://localhost:23231",
			KeyPath:                     filepath.Join("ssh", "soft_serve_host_ed25519"),
			ClientKeyPath:               filepath.Join("ssh", "soft_serve_client_ed25519"),
			ClientStrictHostKeyChecking: StrictHostKeyCheckingAcceptNew,
			MaxTimeout:                  0,
			IdleTimeout:                 10 * 60, // 10 minutes
		},
		Git: GitConfig{
			Enabled:        true,
			ListenAddr:     ":9418",
			PublicURL:      "git://localhost",
			MaxTimeout:     0,
			IdleTimeout:    3,
			MaxConnections: 32,
		},
		HTTP: HTTPConfig{
			Enabled:    true,
			ListenAddr: ":23232",
			PublicURL:  "http://localhost:23232",
			CORS: CORSConfig{
				AllowedHeaders: []string{"Accept", "Accept-Language", "Content-Language", "Content-Type", "Origin", "X-Requested-With", "User-Agent", "Authorization", "Access-Control-Request-Method", "Access-Control-Allow-Origin"},
				AllowedMethods: []string{"GET", "HEAD", "POST", "PUT", "OPTIONS"},
				AllowedOrigins: []string{"http://localhost:23232"},
			},
		},
		Stats: StatsConfig{
			Enabled:    true,
			ListenAddr: "localhost:23233",
		},
		Log: LogConfig{
			Format:     "text",
			TimeFormat: time.DateTime,
		},
		DB: DBConfig{
			Driver: "sqlite",
			DataSource: "soft-serve.db" +
				"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)",
		},
		LFS: LFSConfig{
			Enabled:    true,
			SSHEnabled: false,
		},
		Jobs: JobsConfig{
			MirrorPull: "@every 10m",
		},
		Releases: ReleasesConfig{
			MaxAssetSize: 512 * 1024 * 1024, // 512 MiB
		},
		Statuses: StatusesConfig{
			MirrorCINotes: true,
		},
	}
}

// Validate validates the configuration.
// It updates the configuration with absolute paths.
func (c *Config) Validate() error {
	// The data path is handed to ssh inside a double-quoted option value,
	// where nothing escapes a quote or a newline.
	if strings.ContainsAny(c.DataPath, "\"\n\r") {
		return fmt.Errorf("data path must not contain quotes or newlines: %q", c.DataPath)
	}

	// Use absolute paths
	if !filepath.IsAbs(c.DataPath) {
		dp, err := filepath.Abs(c.DataPath)
		if err != nil {
			return err
		}
		c.DataPath = dp
	}

	if raw := c.JJ.URL; raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return fmt.Errorf("jj.url must be an http(s) address with no path: %q", raw)
		}
	}

	runners := c.Statuses.Runners()
	entries := make([]string, 0, len(runners))
	for _, r := range runners {
		for _, raw := range []string{r.Link, r.Fetch} {
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
				u.RawQuery != "" || u.Fragment != "" || u.User != nil {
				return fmt.Errorf("statuses.runner_url must be an http(s) URL: %q", raw)
			}
		}
		link, fetch := strings.TrimSuffix(r.Link, "/"), strings.TrimSuffix(r.Fetch, "/")
		if link == fetch {
			entries = append(entries, link)
		} else {
			entries = append(entries, link+"="+fetch)
		}
	}
	c.Statuses.RunnerURL = strings.Join(entries, ", ")
	if (c.Statuses.RunnerURL == "") != (c.Statuses.GrantSecret == "") {
		return fmt.Errorf("statuses.runner_url and statuses.grant_secret must be set together")
	}

	c.SSH.PublicURL = strings.TrimSuffix(c.SSH.PublicURL, "/")
	c.HTTP.PublicURL = strings.TrimSuffix(c.HTTP.PublicURL, "/")

	if c.SSH.KeyPath != "" && !filepath.IsAbs(c.SSH.KeyPath) {
		c.SSH.KeyPath = filepath.Join(c.DataPath, c.SSH.KeyPath)
	}

	if c.SSH.ClientKeyPath != "" && !filepath.IsAbs(c.SSH.ClientKeyPath) {
		c.SSH.ClientKeyPath = filepath.Join(c.DataPath, c.SSH.ClientKeyPath)
	}

	switch c.SSH.ClientStrictHostKeyChecking {
	case "":
		c.SSH.ClientStrictHostKeyChecking = StrictHostKeyCheckingAcceptNew
	case StrictHostKeyCheckingAcceptNew, StrictHostKeyCheckingYes:
	default:
		// "no" and "off" are not offered: they accept any host key, which
		// hands the client key's authentication to whoever answers.
		return fmt.Errorf("ssh.client_strict_host_key_checking: %q is not one of %q, %q",
			c.SSH.ClientStrictHostKeyChecking, StrictHostKeyCheckingAcceptNew, StrictHostKeyCheckingYes)
	}

	// Drop blanks so an unset env var does not read as one empty entry, then
	// parse once, rejecting anything unreadable now rather than at the first
	// import.
	c.SSH.ClientAllowedHosts = slices.DeleteFunc(slices.Clone(c.SSH.ClientAllowedHosts), func(s string) bool {
		return strings.TrimSpace(s) == ""
	})
	allowed, err := ssrf.ParseAllowedHosts(c.SSH.ClientAllowedHosts)
	if err != nil {
		return fmt.Errorf("ssh.client_allowed_hosts: %w", err)
	}
	c.SSH.allowedHosts = allowed

	if c.HTTP.TLSKeyPath != "" && !filepath.IsAbs(c.HTTP.TLSKeyPath) {
		c.HTTP.TLSKeyPath = filepath.Join(c.DataPath, c.HTTP.TLSKeyPath)
	}

	if c.HTTP.TLSCertPath != "" && !filepath.IsAbs(c.HTTP.TLSCertPath) {
		c.HTTP.TLSCertPath = filepath.Join(c.DataPath, c.HTTP.TLSCertPath)
	}

	if strings.HasPrefix(c.DB.Driver, "sqlite") && !filepath.IsAbs(c.DB.DataSource) {
		c.DB.DataSource = filepath.Join(c.DataPath, c.DB.DataSource)
	}

	if err := c.Skin.validate(c, "skin"); err != nil {
		return err
	}
	if err := c.validateTenants(); err != nil {
		return err
	}

	// Validate keys
	pks := make([]string, 0)
	for _, key := range parseAuthKeys(c.InitialAdminKeys) {
		ak := sshutils.MarshalAuthorizedKey(key)
		pks = append(pks, ak)
	}

	c.InitialAdminKeys = pks

	c.HTTP.CORS.AllowedOrigins = append([]string{c.HTTP.PublicURL}, c.HTTP.CORS.AllowedOrigins...)

	return nil
}

// skinColorRe matches the CSS hex colors a skin palette accepts.
var skinColorRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// skinFontRe is the whole of what a skin font-family list may contain: family
// names (letters, digits, spaces, hyphens, underscores), commas, and single or
// double quotes. No braces, semicolons, parentheses or angle brackets, so the
// value can go straight into a CSS custom property and into the inlined
// window.__SKIN__ script.
var skinFontRe = regexp.MustCompile(`^[A-Za-z0-9 ,'"_-]+$`)

// maxSkinScripts caps how many script tags one skin may add.
const maxSkinScripts = 4

// skinScriptAttrRe is the only kind of attribute a skin script may carry.
var skinScriptAttrRe = regexp.MustCompile(`^data-[a-z0-9]+(?:-[a-z0-9]+)*$`)

// SkinImageTypes maps the file extensions a skin logo/favicon may have to the
// Content-Type they are served with. Anything else is refused at config time
// so the HTTP handler never has to sniff.
var SkinImageTypes = map[string]string{
	".svg":  "image/svg+xml",
	".png":  "image/png",
	".webp": "image/webp",
	".ico":  "image/x-icon",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
}

// validate checks the skin colors and resolves the logo/favicon paths to
// absolute paths inside the data directory. key names the block in error
// messages ("skin", "tenants[0].skin"). Safe to run more than once: paths
// that are already absolute stay put.
func (s *SkinConfig) validate(c *Config, key string) error {
	for _, mode := range []struct {
		name string
		pal  *SkinPalette
	}{{"light", &s.Light}, {"dark", &s.Dark}} {
		for _, f := range []struct {
			key string
			val string
		}{
			{"accent", mode.pal.Accent},
			{"surface", mode.pal.Surface},
			{"surface_alt", mode.pal.SurfaceAlt},
			{"ok", mode.pal.OK},
			{"info", mode.pal.Info},
		} {
			if f.val != "" && !skinColorRe.MatchString(f.val) {
				return fmt.Errorf("%s.%s.%s: invalid color %q (want #rgb or #rrggbb)", key, mode.name, f.key, f.val)
			}
		}
	}

	s.Theme = strings.ToLower(strings.TrimSpace(s.Theme))
	if s.Theme != "" && s.Theme != "light" && s.Theme != "dark" {
		return fmt.Errorf("%s.theme: %q is not \"light\" or \"dark\"", key, s.Theme)
	}
	s.Font = strings.TrimSpace(s.Font)
	if s.Font != "" && (len(s.Font) > 200 || !skinFontRe.MatchString(s.Font)) {
		return fmt.Errorf("%s.font: %q must be a CSS font-family list (family names, commas and quotes only, at most 200 characters)", key, s.Font)
	}

	s.FontURL = strings.TrimSpace(s.FontURL)
	if s.FontURL != "" {
		u, err := url.Parse(s.FontURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(s.FontURL) > 2048 {
			return fmt.Errorf("%s.font_url: %q must be an absolute http(s) URL of a stylesheet", key, s.FontURL)
		}
	}

	if len(s.Scripts) > maxSkinScripts {
		return fmt.Errorf("%s.scripts: at most %d scripts", key, maxSkinScripts)
	}
	for i := range s.Scripts {
		sc := &s.Scripts[i]
		sk := fmt.Sprintf("%s.scripts[%d]", key, i)
		sc.Src = strings.TrimSpace(sc.Src)
		u, err := url.Parse(sc.Src)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(sc.Src) > 2048 {
			return fmt.Errorf("%s.src: %q must be an absolute http(s) URL of a script", sk, sc.Src)
		}
		for name, val := range sc.Attrs {
			if !skinScriptAttrRe.MatchString(name) {
				return fmt.Errorf("%s.attrs: %q is not a data-* attribute (lowercase letters, digits and hyphens)", sk, name)
			}
			if len(val) > 200 || strings.ContainsFunc(val, unicode.IsControl) {
				return fmt.Errorf("%s.attrs.%s: value must be at most 200 characters with no control characters", sk, name)
			}
		}
	}

	var err error
	if s.Logo, err = c.resolveSkinFile(key+".logo", s.Logo); err != nil {
		return err
	}
	if s.Favicon, err = c.resolveSkinFile(key+".favicon", s.Favicon); err != nil {
		return err
	}
	return nil
}

// validateTenants normalizes and checks the tenants: every tenant needs at
// least one host and a prefix, hosts and prefixes are unique across tenants,
// and each skin passes the skin rules. Idempotent, like the rest of Validate.
func (c *Config) validateTenants() error {
	hosts := map[string]int{}
	prefixes := map[string]int{}
	for i := range c.Tenants {
		t := &c.Tenants[i]
		key := fmt.Sprintf("tenants[%d]", i)

		if len(t.Hosts) == 0 {
			return fmt.Errorf("%s.hosts: at least one host is required", key)
		}
		for j, h := range t.Hosts {
			if strings.ContainsAny(h, "/ \t") {
				return fmt.Errorf("%s.hosts[%d]: %q is not a hostname (no scheme, no path)", key, j, h)
			}
			h = NormalizeHost(h)
			if h == "" {
				return fmt.Errorf("%s.hosts[%d]: %q is not a hostname", key, j, t.Hosts[j])
			}
			if prev, dup := hosts[h]; dup && prev != i {
				return fmt.Errorf("%s.hosts[%d]: %q is already used by tenants[%d]", key, j, h, prev)
			}
			hosts[h] = i
			t.Hosts[j] = h
		}

		p := strings.Trim(strings.TrimSpace(t.Prefix), "/")
		if p == "" {
			return fmt.Errorf("%s.prefix: a repository name prefix such as %q is required", key, "example/")
		}
		p += "/"
		if prev, dup := prefixes[p]; dup {
			return fmt.Errorf("%s.prefix: %q is already used by tenants[%d]", key, p, prev)
		}
		prefixes[p] = i
		t.Prefix = p

		if err := t.Skin.validate(c, key+".skin"); err != nil {
			return err
		}
		if err := t.Landing.validate(t, key+".landing"); err != nil {
			return err
		}
	}
	return nil
}

// validate normalizes a tenant's landing block: the repo is a sanitized name
// inside the tenant's prefix and the path, if any, is a clean relative path.
// A nil landing is fine. Idempotent.
func (l *LandingConfig) validate(t *TenantConfig, key string) error {
	if l == nil {
		return nil
	}
	repo := utils.SanitizeRepo(strings.TrimSpace(l.Repo))
	if repo == "" {
		return fmt.Errorf("%s.repo: a repository inside %q is required", key, t.Prefix)
	}
	if err := utils.ValidateRepo(repo); err != nil {
		return fmt.Errorf("%s.repo: %w", key, err)
	}
	if !t.Allows(repo) {
		return fmt.Errorf("%s.repo: %q is outside this tenant's prefix %q", key, repo, t.Prefix)
	}
	l.Repo = repo

	p := strings.TrimSpace(l.Path)
	if p != "" {
		clean := path.Clean(p)
		if strings.HasPrefix(p, "/") || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("%s.path: %q must be a path relative to the repository root", key, l.Path)
		}
		p = clean
	}
	l.Path = p
	l.Ref = strings.TrimSpace(l.Ref)
	return nil
}

// NormalizeHost lowercases a Host header value and strips any port and
// trailing dot, so "Code.Example.COM:8443" matches a tenant host
// "code.example.com".
func NormalizeHost(h string) string {
	h = strings.TrimSpace(h)
	// A bracketed IPv6 literal keeps its brackets; anything else loses the
	// port after the last colon when there is exactly one colon.
	if !strings.HasPrefix(h, "[") {
		if i := strings.LastIndex(h, ":"); i >= 0 && strings.Count(h, ":") == 1 {
			h = h[:i]
		}
	} else if i := strings.LastIndex(h, "]:"); i >= 0 {
		h = h[:i+1]
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// TenantForHost returns the tenant whose hosts include the given Host header
// value, or nil for the bare instance.
func (c *Config) TenantForHost(host string) *TenantConfig {
	h := NormalizeHost(host)
	for i := range c.Tenants {
		for _, th := range c.Tenants[i].Hosts {
			if th == h {
				return &c.Tenants[i]
			}
		}
	}
	return nil
}

// resolveSkinFile turns a skin image path into an absolute path and refuses
// anything that escapes the data directory or has an unsupported extension.
func (c *Config) resolveSkinFile(key, p string) (string, error) {
	if p == "" {
		return "", nil
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(c.DataPath, abs)
	}
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(c.DataPath, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s: %q is outside the data directory %s", key, p, c.DataPath)
	}
	if _, ok := SkinImageTypes[strings.ToLower(filepath.Ext(abs))]; !ok {
		return "", fmt.Errorf("%s: %q must be an svg, png, webp, ico, or jpg file", key, p)
	}
	return abs, nil
}

// parseAuthKeys parses authorized keys from either file paths or string authorized_keys.
func parseAuthKeys(aks []string) []ssh.PublicKey {
	exist := make(map[string]struct{}, 0)
	pks := make([]ssh.PublicKey, 0)
	for _, key := range aks {
		if bts, err := os.ReadFile(key); err == nil {
			// key is a file
			key = strings.TrimSpace(string(bts))
		}

		if pk, _, err := sshutils.ParseAuthorizedKey(key); err == nil {
			if _, ok := exist[key]; !ok {
				pks = append(pks, pk)
				exist[key] = struct{}{}
			}
		}
	}
	return pks
}

// AdminKeys returns the server admin keys.
func (c *Config) AdminKeys() []ssh.PublicKey {
	return parseAuthKeys(c.InitialAdminKeys)
}

func init() {
	if ex, err := os.Executable(); err == nil {
		binPath = filepath.ToSlash(ex)
	}
}
