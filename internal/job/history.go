package job

import (
	"sync"
)

// History executes jobs one at a time and remembers the last few it finished, because
// notify-next and start-next can both hand it the same execution.
type History struct {
	Mu           sync.Mutex
	recentlyDone []string
}

func (runner *History) WasHandled(jobID string) bool {
	for _, done := range runner.recentlyDone {
		if done == jobID {
			return true
		}
	}
	return false
}

func (runner *History) MarkHandled(jobID string) {
	runner.recentlyDone = append(runner.recentlyDone, jobID)
	if len(runner.recentlyDone) > recentlyHandledJobsToKeep {
		runner.recentlyDone = runner.recentlyDone[1:]
	}
}
