package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// handleStream sends a build's logs and status to the browser live, with Server-Sent Events.
//
// Events: "reset" (start over), "logs" (an array of new lines), "build" (the build and its steps).
// On every (re)connect the full log is replayed from the database, then live lines follow.
func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // tell nginx not to buffer
	ctx := r.Context()

	send := func(name string, v any) bool {
		data, err := json.Marshal(v)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	sendState := func() bool {
		nb, err := s.store.Build(ctx, b.ID)
		if err != nil {
			return false
		}
		steps, err := s.store.Steps(ctx, b.ID)
		if err != nil {
			return false
		}
		return send("build", map[string]any{"build": nb, "steps": steps})
	}

	// Subscribe before reading the database so no line falls in the gap; duplicates are filtered below.
	sub := s.hub.subscribe(b.ID)
	defer s.hub.unsubscribe(b.ID, sub)

	if !send("reset", true) || !sendState() {
		return
	}
	lines, err := s.store.Logs(ctx, b.ID, -1)
	if err != nil {
		return
	}
	last := map[int]int{} // highest line sent per step
	for i := 0; i < len(lines); i += 500 {
		chunk := lines[i:min(i+500, len(lines))]
		for _, l := range chunk {
			last[l.Step] = max(last[l.Step], l.Line)
		}
		if !send("logs", chunk) {
			return
		}
	}

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case ev, ok := <-sub:
			if !ok {
				return // we fell behind; the browser reconnects and replays
			}
			if ev.changed && !sendState() {
				return
			}
			if len(ev.logs) > 0 {
				fresh := make([]model.LogLine, 0, len(ev.logs))
				for _, l := range ev.logs {
					if l.Line > last[l.Step] {
						last[l.Step] = l.Line
						fresh = append(fresh, l)
					}
				}
				if len(fresh) > 0 && !send("logs", fresh) {
					return
				}
			}
		}
	}
}
