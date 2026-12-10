package server

import (
	"sync"

	"github.com/Sandeshjadhav22/golaunch/model"
)

// event is something a browser watching a build should hear about.
type event struct {
	logs    []model.LogLine // new log lines
	changed bool            // the build or its steps changed; reload them
}

// hub delivers live build events to browsers and wakes runners waiting for work.
type hub struct {
	mu   sync.Mutex
	subs map[int64]map[chan event]struct{}
	jobs chan struct{} // closed and replaced whenever a build is queued
}

func newHub() *hub {
	return &hub{subs: map[int64]map[chan event]struct{}{}, jobs: make(chan struct{})}
}

// subscribe returns a channel of events for one build. It is closed if the reader falls too far behind,
// and the browser reconnects and replays from the database.
func (h *hub) subscribe(buildID int64) chan event {
	ch := make(chan event, 256)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[buildID] == nil {
		h.subs[buildID] = map[chan event]struct{}{}
	}
	h.subs[buildID][ch] = struct{}{}
	return ch
}

func (h *hub) unsubscribe(buildID int64, ch chan event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[buildID][ch]; ok {
		delete(h.subs[buildID], ch)
		close(ch)
	}
	if len(h.subs[buildID]) == 0 {
		delete(h.subs, buildID)
	}
}

func (h *hub) publish(buildID int64, ev event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[buildID] {
		select {
		case ch <- ev:
		default: // too slow: drop it, the browser will reconnect
			delete(h.subs[buildID], ch)
			close(ch)
		}
	}
}

// waitJob returns a channel that is closed the next time a build is queued.
func (h *hub) waitJob() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.jobs
}

func (h *hub) notifyJob() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.jobs)
	h.jobs = make(chan struct{})
}
