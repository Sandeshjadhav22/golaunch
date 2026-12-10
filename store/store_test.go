package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "golaunch.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func addRepo(t *testing.T, s *Store) *Repo {
	t.Helper()
	r := &Repo{Forge: ForgeGit, FullName: "team/app", CloneURL: "https://example.com/team/app.git"}
	if err := s.CreateRepo(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestQueueHandsEachBuildToOneRunner(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	repo := addRepo(t, s)
	const n = 20
	for range n {
		if err := s.CreateBuild(ctx, &Build{RepoID: repo.ID, Event: "push", Branch: "main"}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	seen := map[int64]bool{}
	var wg sync.WaitGroup
	for r := range 5 {
		wg.Go(func() {
			for {
				b, err := s.ClaimBuild(ctx, "runner-"+string(rune('a'+r)))
				if errors.Is(err, ErrNotFound) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if seen[b.ID] {
					t.Errorf("build %d claimed twice", b.ID)
				}
				seen[b.ID] = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("claimed %d builds, want %d", len(seen), n)
	}
}

func TestBuildNumbersAndLifecycle(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	repo := addRepo(t, s)
	b1 := &Build{RepoID: repo.ID, Event: "push"}
	b2 := &Build{RepoID: repo.ID, Event: "push"}
	_ = s.CreateBuild(ctx, b1)
	_ = s.CreateBuild(ctx, b2)
	if b1.Number != 1 || b2.Number != 2 {
		t.Fatalf("numbers = %d, %d", b1.Number, b2.Number)
	}

	// Cancelling a pending build ends it at once.
	got, _ := s.RequestCancel(ctx, b2.ID)
	if got.Status != model.StatusCancelled {
		t.Fatalf("pending cancel: status %s", got.Status)
	}

	claimed, err := s.ClaimBuild(ctx, "r1")
	if err != nil || claimed.ID != b1.ID {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	_ = s.PlanSteps(ctx, b1.ID, []model.PlannedStep{{Name: "clone"}, {Name: "test"}, {Name: "deploy"}})
	_ = s.PlanSteps(ctx, b1.ID, []model.PlannedStep{{Name: "clone"}, {Name: "test"}, {Name: "deploy"}, {Name: "extra"}})
	_ = s.StartStep(ctx, b1.ID, 0)
	_ = s.FinishStep(ctx, b1.ID, 0, model.StepUpdate{Status: model.StatusSuccess})
	_ = s.StartStep(ctx, b1.ID, 1)

	// Cancelling a running build only flags it; the heartbeat tells the runner.
	got, _ = s.RequestCancel(ctx, b1.ID)
	if got.Status != model.StatusRunning || !got.CancelRequested {
		t.Fatalf("running cancel: %+v", got)
	}
	cancel, err := s.Heartbeat(ctx, b1.ID, "r1")
	if err != nil || !cancel {
		t.Fatalf("heartbeat: cancel=%v err=%v", cancel, err)
	}
	if _, err := s.Heartbeat(ctx, b1.ID, "someone-else"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("heartbeat from wrong runner should fail, got %v", err)
	}

	_ = s.FinishBuild(ctx, b1.ID, model.StatusCancelled, "cancelled", "abc123")
	steps, _ := s.Steps(ctx, b1.ID)
	want := []model.Status{model.StatusSuccess, model.StatusCancelled, model.StatusSkipped, model.StatusSkipped}
	if len(steps) != len(want) {
		t.Fatalf("got %d steps", len(steps))
	}
	for i, st := range steps {
		if st.Status != want[i] {
			t.Errorf("step %d status %s, want %s", i, st.Status, want[i])
		}
	}
	final, _ := s.Build(ctx, b1.ID)
	if final.Commit != "abc123" || final.FinishedAt == 0 {
		t.Errorf("final build: %+v", final)
	}
}

func TestLogsAndStaleBuilds(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	repo := addRepo(t, s)
	b := &Build{RepoID: repo.ID, Event: "push"}
	_ = s.CreateBuild(ctx, b)
	_, _ = s.ClaimBuild(ctx, "r1")

	lines := []model.LogLine{{Step: 0, Line: 1, Text: "a"}, {Step: 0, Line: 2, Text: "b"}, {Step: 1, Line: 1, Text: "c"}}
	kept, err := s.AppendLogs(ctx, b.ID, lines)
	if err != nil || len(kept) != 3 {
		t.Fatalf("append: %v %d", err, len(kept))
	}
	kept, _ = s.AppendLogs(ctx, b.ID, lines[:1]) // a retry sends the same line again
	if len(kept) != 0 {
		t.Fatalf("duplicate line stored again")
	}
	step0, _ := s.Logs(ctx, b.ID, 0)
	all, _ := s.Logs(ctx, b.ID, -1)
	if len(step0) != 2 || len(all) != 3 {
		t.Fatalf("logs: step0=%d all=%d", len(step0), len(all))
	}

	stale, _ := s.StaleBuilds(ctx, time.Now().Add(time.Minute))
	if len(stale) != 1 {
		t.Fatalf("stale = %d", len(stale))
	}
}
