//go:build !unix

package runner

import (
	"errors"
	"os"
)

// tryLockFile is not implemented off Unix. The runner drives act and Docker
// on a Linux host; this exists so the rest of the module builds elsewhere,
// and fails a run loudly rather than letting two runs share a workflow name.
func tryLockFile(*os.File) (bool, error) {
	return false, errors.New("workflow name locks need flock, which this platform lacks")
}
