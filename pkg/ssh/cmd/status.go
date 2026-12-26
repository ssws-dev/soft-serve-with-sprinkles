package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/db/models"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/store"
)

// statusCommand prints a commit's statuses: what CI and other checks
// reported for it, with the link each one left.
func statusCommand() *cobra.Command {
	var (
		showLog       bool
		follow        bool
		statusContext string
	)
	cmd := &cobra.Command{
		Use:   "status REPOSITORY [REVISION]",
		Short: "Show the commit statuses (CI results) of a revision",
		Long: `Show the commit statuses of a revision, HEAD when none is given.

The first line is the commit and its overall state. Each line after it is
one status, tab-separated: state, context, description, link.

Links to the CI runner's pages for a repository that not everyone can read
are signed for you and stop working after an hour; run the command again
for a fresh one.

With --log the command prints the CI run's log instead, which this server
fetches from the runner for you. --follow waits for a queued run to start, then keeps printing while the run is
in flight and stops when it finishes. --context picks the status when more
than one has a log.`,
		Args:              cobra.RangeArgs(1, 2),
		PersistentPreRunE: requireRepo(access.ReadOnlyAccess),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			rr, _, err := repoFromContext(ctx)
			if err != nil {
				return err
			}

			rev := "HEAD"
			if len(args) > 1 {
				rev = args[1]
			}
			r, err := rr.Open()
			if err != nil {
				return err
			}
			commit, err := r.CommitByRevision(rev)
			if err != nil {
				return fmt.Errorf("unknown revision %q", rev)
			}
			sha := commit.ID.String()

			statuses, err := store.FromContext(ctx).GetCommitStatuses(ctx, db.FromContext(ctx), rr.ID(), sha)
			if err != nil {
				return err
			}

			if showLog || follow {
				return printRunLog(cmd, rr, sha, statusContext, follow)
			}

			overall := models.OverallCommitState(statuses)
			if overall == "" {
				overall = "no statuses"
			}
			cmd.Printf("%s %s\n", sha, overall)

			link := backend.FromContext(ctx).RunLinker(ctx, rr.Name())
			for _, s := range statuses {
				cmd.Printf("%s\t%s\t%s\t%s\n", oneLine(s.State), oneLine(s.Context), oneLine(s.Description), oneLine(link(s.TargetURL)))
			}
			return nil
		},
	}

	cmd.Flags().BoolVarP(&showLog, "log", "l", false, "print the CI run's log")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "print the log and keep following it until the run finishes")
	cmd.Flags().StringVar(&statusContext, "context", "", "which status's log, when several have one")

	return cmd
}

// followEvery is how often a followed log is asked for more; followFor
// bounds how long one command keeps asking.
var (
	followEvery = 2 * time.Second
	followFor   = 2 * time.Hour
	// followStartFor is how long --follow waits for a run to be reported
	// at all: a push queued behind another run has no status until it
	// starts.
	followStartFor = 20 * time.Minute
)

// followPause waits between two looks at a followed run. It is a variable
// so a test can act between looks instead of racing them.
var followPause = func(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(followEvery):
		return nil
	}
}

// printRunLog prints the log of the run behind one of a commit's statuses,
// following it while the status is pending when follow is set.
func printRunLog(cmd *cobra.Command, rr proto.Repository, sha, statusContext string, follow bool) error {
	ctx := cmd.Context()
	be := backend.FromContext(ctx)
	out := &termSafe{w: cmd.OutOrStdout()}
	deadline := time.Now().Add(followFor)
	var offset int64
	var waitUntil time.Time
	for {
		// State first, log second: a run that finishes in between still
		// has its last lines printed by this pass.
		st, err := be.RunStatus(ctx, rr.ID(), sha, statusContext)
		if follow && offset == 0 && errors.Is(err, backend.ErrNoRunLog) {
			// Nothing reported yet. The run may be queued behind another,
			// so wait for it instead of giving up at once.
			if waitUntil.IsZero() {
				waitUntil = time.Now().Add(followStartFor)
				cmd.PrintErrln("no run reported for this commit yet; waiting for one to start")
			}
			if time.Now().After(waitUntil) {
				return fmt.Errorf("no run was reported for this commit within %s", followStartFor)
			}
			if err := followPause(ctx); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		pending := follow && st.State == "pending" && time.Now().Before(deadline)

		body, err := be.RunLog(ctx, rr.Name(), st.TargetURL, offset)
		switch {
		case err == nil:
			n, cerr := io.Copy(out, body)
			body.Close() //nolint:errcheck,gosec
			offset += n
			if cerr != nil {
				return cerr
			}
		case pending && errors.Is(err, backend.ErrRunLogUnavailable):
			// A run that has only just been queued has no log yet.
		default:
			return err
		}
		if !pending {
			return nil
		}
		if err := followPause(ctx); err != nil {
			return err
		}
	}
}

// oneLine makes a status's free text safe to print as one field of one
// line. Whoever may post a status chooses this text and someone else's
// terminal prints it, so control characters (escape sequences included) are
// dropped, not just the tabs and newlines that would break the layout.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
}
