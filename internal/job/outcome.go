package job

import (
	"github.com/MauricioLeon54/aldaba/internal/textlimit"
)

// Outcome is what one execution ends with; exitCode >= 0 asks for a process exit after the
// status is on the broker (so procd restarts the agent). isReported: the operation already reported
// IN_PROGRESS and reports its own end later (openBreakGlass), so runJob publishes nothing.
type Outcome struct {
	Update     Update
	ExitCode   int
	IsReported bool
}

func Finished(status string, details map[string]string) Outcome {
	return Outcome{Update: Update{Status: status, StatusDetails: details}, ExitCode: -1}
}

func FailedBecause(err error) Outcome {
	return Finished(Failed, map[string]string{"reason": textlimit.Truncate(err.Error(), MaxDetailBytes)})
}

// Refused ends a job that was not attempted. AWS has a REJECTED status, but takes it only for a job
// that has not started, and asking for a job starts it.
func Refused(reason string) Outcome {
	return Finished(Failed, map[string]string{"reason": reason, "attempted": "false"})
}
