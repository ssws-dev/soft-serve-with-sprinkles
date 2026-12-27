// sprinkle-jj is the forge's optional Jujutsu companion: it stands before
// jj-vcs/jj-server, lets each forge user in to their own jj repository for
// a forge repository, and keeps jj bookmarks and the forge's Git branches in
// step. See docs/jj.md.
package main

import (
	"bufio"
	"flag"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/companion"
)

func readToken(path string) string {
	f, err := os.Open(path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close() //nolint:errcheck
	sc := bufio.NewScanner(f)
	sc.Scan()
	return strings.TrimSpace(sc.Text())
}

func main() {
	listen := flag.String("listen", "127.0.0.1:28081", "address to serve on (cleartext HTTP/2 and HTTP/1)")
	upstream := flag.String("upstream", "http://127.0.0.1:28080", "jj-server address")
	upTokenFile := flag.String("upstream-token-file", "", "file holding jj-server's static token")
	forge := flag.String("forge", "", "forge HTTP address, e.g. http://127.0.0.1:23232")
	forgeTokenFile := flag.String("forge-token-file", "", "file holding a forge token the service fetches with; pushes use each user's own")
	stateDir := flag.String("state", "", "directory for state and Git mirrors")
	jj := flag.String("jj", "jj", "the jj build that has `jj server`")
	public := flag.String("public-url", "", "address clients reach this service at")
	runner := flag.String("runner", "", "sprinkle-runner address for CI on changes in progress, e.g. http://127.0.0.1:8977 (empty: off)")
	runnerSecretFile := flag.String("runner-secret-file", "", "file holding that runner's trigger secret")
	grantSecretFile := flag.String("grant-secret-file", "", "file holding that runner's -grant-secret, so links to runs of changes in progress open for people who may see them")
	interval := flag.Duration("interval", 5*time.Second, "how often to sync")
	flag.Parse()
	if *forge == "" || *stateDir == "" || *upTokenFile == "" || *forgeTokenFile == "" {
		flag.Usage()
		os.Exit(2)
	}
	if *public == "" {
		*public = "http://" + *listen
	}
	var runnerSecret string
	if *runner != "" {
		if *runnerSecretFile == "" {
			log.Fatal("-runner needs -runner-secret-file")
		}
		runnerSecret = readToken(*runnerSecretFile)
	}
	var grantSecret string
	if *grantSecretFile != "" {
		grantSecret = readToken(*grantSecretFile)
	}
	s, err := companion.New(companion.Config{
		Runner: *runner, RunnerSecret: runnerSecret, GrantSecret: grantSecret,
		Forge: *forge, ForgeToken: readToken(*forgeTokenFile),
		Upstream: *upstream, UpstreamToken: readToken(*upTokenFile),
		StateDir: *stateDir, JJ: *jj, PublicURL: *public,
	})
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		for {
			time.Sleep(*interval)
			s.Tick()
		}
	}()
	log.Printf("sprinkle-jj on %s, jj-server %s, forge %s", *listen, *upstream, *forge)
	log.Fatal((&http.Server{Addr: *listen, Handler: s.Handler(), ReadHeaderTimeout: 30 * time.Second}).ListenAndServe())
}
