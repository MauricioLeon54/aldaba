package printer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MauricioLeon54/aldaba/internal/atomicfile"
)

// maxFinishedJobs is how many results are remembered, so a job sent again long after is still known.
const maxFinishedJobs = 1000

// store is the jobs on disk and in memory. The service's lock protects it.
type store struct {
	directory    string
	jobs         map[string]*job
	lastSequence int64
}

func (store *store) path(jobID string) string { return filepath.Join(store.directory, jobID+".json") }
func (store *store) dataPath(jobID string) string {
	return filepath.Join(store.directory, jobID+".bin")
}

func (store *store) save(job job) error {
	encoded, err := json.Marshal(job)
	if err != nil {
		return err
	}
	return atomicfile.Write(store.path(job.JobID), encoded, 0o600)
}

// inOrder returns the jobs that match, oldest first.
func (store *store) inOrder(matches func(job *job) bool) []*job {
	var found []*job
	for _, job := range store.jobs {
		if matches(job) {
			found = append(found, job)
		}
	}
	slices.SortFunc(found, func(a *job, b *job) int { return int(a.Sequence - b.Sequence) })
	return found
}

func openStore(directory string) (*store, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	opened := &store{directory: directory, jobs: map[string]*job{}}
	for _, entry := range entries {
		jobID, isJob := strings.CutSuffix(entry.Name(), ".json")
		if !isJob {
			continue
		}
		contents, err := os.ReadFile(opened.path(jobID))
		if err != nil {
			return nil, err
		}
		var stored job
		if json.Unmarshal(contents, &stored) != nil || stored.JobID != jobID {
			// Writes are atomic, so this is not ours or the disk is failing. It must not stop the others.
			_ = os.Remove(opened.path(jobID))
			continue
		}
		opened.jobs[jobID] = &stored
		opened.lastSequence = max(opened.lastSequence, stored.Sequence)
	}
	// Bytes without a waiting job: a crash between writing them and accepting the job, or after it ended.
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if known := opened.jobs[strings.TrimSuffix(entry.Name(), ".bin")]; known == nil || !known.isWaiting() {
			_ = os.Remove(filepath.Join(directory, entry.Name()))
		}
	}
	return opened, nil
}
