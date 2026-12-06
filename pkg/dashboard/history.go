// Package dashboard serves the built-in web dashboard and the JSON endpoints it uses.
package dashboard

import (
	"strings"
	"sync"
	"time"

	"github.com/dallergy/watchtower/pkg/types"
)

// Trigger names what started a run
type Trigger string

// The things that can start a run
const (
	TriggerSchedule  Trigger = "schedule"
	TriggerAPI       Trigger = "api"
	TriggerDashboard Trigger = "dashboard"
	TriggerRunOnce   Trigger = "run-once"
)

// Mode says whether a run applies updates or only checks for them
type Mode string

// Run modes
const (
	// ModeUpdate pulls new images and recreates the containers using them
	ModeUpdate Mode = "update"
	// ModeCheck pulls new images, but leaves all containers as they are (like --monitor-only)
	ModeCheck Mode = "check"
)

// maxRuns is how many past runs are kept in memory
const maxRuns = 25

// ContainerResult is the outcome of a run for a single container
type ContainerResult struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Image        string `json:"image"`
	State        string `json:"state"`
	CurrentImage string `json:"currentImage,omitempty"`
	LatestImage  string `json:"latestImage,omitempty"`
	Error        string `json:"error,omitempty"`
}

// Run is a single update or check session
type Run struct {
	ID         int               `json:"id"`
	Trigger    Trigger           `json:"trigger"`
	Mode       Mode              `json:"mode"`
	Images     []string          `json:"images,omitempty"`
	Names      []string          `json:"containerNames,omitempty"`
	StartedAt  time.Time         `json:"startedAt"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
	Running    bool              `json:"running"`
	Scanned    int               `json:"scanned"`
	Updated    int               `json:"updated"`
	Failed     int               `json:"failed"`
	Skipped    int               `json:"skipped"`
	Stale      int               `json:"stale"`
	Fresh      int               `json:"fresh"`
	Error      string            `json:"error,omitempty"`
	Containers []ContainerResult `json:"containers"`
}

// History keeps track of the most recent runs, and of when the next scheduled run is due
type History struct {
	mutex   sync.RWMutex
	runs    []*Run
	nextID  int
	nextRun func() time.Time
}

// NewHistory creates an empty history
func NewHistory() *History {
	return &History{nextID: 1}
}

// Target limits a run to some containers. An empty target means all watched containers.
type Target struct {
	Images     []string
	Containers []string
}

// Start records that a run has started, and returns its ID
func (h *History) Start(trigger Trigger, mode Mode, target Target) int {
	h.mutex.Lock()
	defer h.mutex.Unlock()

	run := &Run{
		ID:         h.nextID,
		Trigger:    trigger,
		Mode:       mode,
		Images:     target.Images,
		Names:      target.Containers,
		StartedAt:  time.Now(),
		Running:    true,
		Containers: []ContainerResult{},
	}
	h.nextID++
	h.runs = append(h.runs, run)
	if len(h.runs) > maxRuns {
		h.runs = h.runs[len(h.runs)-maxRuns:]
	}
	return run.ID
}

// Finish records the outcome of a run
func (h *History) Finish(id int, report types.Report, err error) {
	h.mutex.Lock()
	defer h.mutex.Unlock()

	var run *Run
	for _, r := range h.runs {
		if r.ID == id {
			run = r
			break
		}
	}
	if run == nil {
		return
	}

	finished := time.Now()
	run.FinishedAt = &finished
	run.Running = false
	if err != nil {
		run.Error = err.Error()
	}
	if report == nil {
		return
	}

	run.Scanned = len(report.Scanned())
	run.Updated = len(report.Updated())
	run.Failed = len(report.Failed())
	run.Skipped = len(report.Skipped())
	run.Stale = len(report.Stale())
	run.Fresh = len(report.Fresh())
	for _, cr := range report.All() {
		result := ContainerResult{
			ID:    string(cr.ID()),
			Name:  strings.TrimPrefix(cr.Name(), "/"),
			Image: cr.ImageName(),
			State: cr.State(),
			Error: cr.Error(),
		}
		if cr.CurrentImageID() != "" {
			result.CurrentImage = cr.CurrentImageID().ShortID()
		}
		if cr.LatestImageID() != "" {
			result.LatestImage = cr.LatestImageID().ShortID()
		}
		run.Containers = append(run.Containers, result)
	}
}

// Runs returns copies of the recorded runs, the most recent first
func (h *History) Runs() []Run {
	h.mutex.RLock()
	defer h.mutex.RUnlock()

	runs := make([]Run, 0, len(h.runs))
	for i := len(h.runs) - 1; i >= 0; i-- {
		run := *h.runs[i]
		run.Containers = append([]ContainerResult(nil), run.Containers...)
		runs = append(runs, run)
	}
	return runs
}

// Current returns the run in progress, if any
func (h *History) Current() *Run {
	h.mutex.RLock()
	defer h.mutex.RUnlock()

	for i := len(h.runs) - 1; i >= 0; i-- {
		if h.runs[i].Running {
			run := *h.runs[i]
			run.Containers = nil
			return &run
		}
	}
	return nil
}

// LastResults returns the most recent result for each container, by container name,
// along with the time of the run it came from
func (h *History) LastResults() map[string]LastResult {
	h.mutex.RLock()
	defer h.mutex.RUnlock()

	results := map[string]LastResult{}
	for i := len(h.runs) - 1; i >= 0; i-- {
		run := h.runs[i]
		if run.Running {
			continue
		}
		for _, cr := range run.Containers {
			if _, found := results[cr.Name]; !found {
				results[cr.Name] = LastResult{ContainerResult: cr, CheckedAt: *run.FinishedAt, Mode: run.Mode}
			}
		}
	}
	return results
}

// LastResult is the most recent result for a container
type LastResult struct {
	ContainerResult
	CheckedAt time.Time `json:"checkedAt"`
	Mode      Mode      `json:"mode"`
}

// SetNextRun sets the function used to find when the next scheduled run is due
func (h *History) SetNextRun(fn func() time.Time) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.nextRun = fn
}

// NextRun returns when the next scheduled run is due, or nil when there are no scheduled runs
func (h *History) NextRun() *time.Time {
	h.mutex.RLock()
	fn := h.nextRun
	h.mutex.RUnlock()

	if fn == nil {
		return nil
	}
	next := fn()
	if next.IsZero() {
		return nil
	}
	return &next
}
