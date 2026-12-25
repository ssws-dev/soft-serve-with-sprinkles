package cmd

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/db/models"
	"ssws.dev/soft/pkg/store"
)

// statusCommand prints a commit's statuses: what CI and other checks
// reported for it, with the link each one left.
func statusCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status REPOSITORY [REVISION]",
		Short: "Show the commit statuses (CI results) of a revision",
		Long: `Show the commit statuses of a revision, HEAD when none is given.

The first line is the commit and its overall state. Each line after it is
one status, tab-separated: state, context, description, link.

Links to the CI runner's pages for a repository that not everyone can read
are signed for you and stop working after an hour; run the command again
for a fresh one.`,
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

	return cmd
}

// oneLine makes a status's free text safe to print as one field of one
// line. Whoever may post a status chooses this text and someone else's
// terminal prints it, so control characters (escape sequences included) are
// dropped, not just the tabs and newlines that would break the layout.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
}
