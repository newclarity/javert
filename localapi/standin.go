//go:build javerttest

package localapi

import (
	"os"
	"time"
)

// BackupWaitEnv names the variable with the time from the last edit to an automatic
// backup, such as 300ms. It means something only in a Javert that was built for
// tests, with -tags javerttest.
const BackupWaitEnv = "JAVERT_TEST_BACKUP_WAIT"

func init() {
	wait, err := time.ParseDuration(os.Getenv(BackupWaitEnv))
	if err == nil && wait > 0 {
		backupAfter, backupAtLast = wait, 10*wait
		backupRetries = []time.Duration{wait}
	}
}
