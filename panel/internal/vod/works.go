package vod

import (
	"context"
	"time"
)

// One film or series in several languages (store/titleworks.go): what runs
// in the background for it.

const (
	// workChunk: titles per step of "One title per film" and of its way back.
	// Small steps keep the locks short on a library of 200,000 titles.
	workChunk = 2000
	// langChunk: files whose track languages are read in one step.
	langChunk = 500
	workPause = 50 * time.Millisecond
	// emptyEvery: rounds of RunWorks (20 s each) between two looks for works
	// that were left without titles.
	emptyEvery = 30
)

// RunWorks finishes the runs of the tool a stopped panel left open, keeps
// the languages of the files' tracks filled (for the files that were there
// before, in small batches, then for every file that is probed) and removes
// works that were left without titles.
func (s *Service) RunWorks(ctx context.Context) {
	if open, err := s.st.OpenWorkBatches(ctx); err == nil {
		for _, b := range open {
			s.runWorkBatch(ctx, b.ID, b.State == "undoing")
		}
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for round := 0; ; round++ {
		if round%emptyEvery == 0 {
			s.dropEmptyWorks(ctx)
		}
		changed := false
		for ctx.Err() == nil {
			n, err := s.st.FillFileLangs(ctx, langChunk)
			if err != nil {
				s.log.Warn("log.title_works_failed", "error", err.Error())
				break
			}
			if n == 0 {
				break
			}
			changed = true
			sleep(ctx, workPause)
		}
		if changed {
			s.Invalidate()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dropEmptyWorks removes the works whose titles were deleted (a title, a
// whole library), in steps.
func (s *Service) dropEmptyWorks(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := s.st.DropEmptyWorks(ctx, workChunk)
		if err != nil {
			s.log.Warn("log.title_works_failed", "error", err.Error())
			return
		}
		if n < workChunk {
			return
		}
		sleep(ctx, workPause)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// StartWorks begins a run of "One title per film" and returns its id; the
// titles are grouped in the background. store.ErrConflict: a run is busy.
func (s *Service) StartWorks(ctx context.Context, by string) (int64, error) {
	id, err := s.st.StartWorkBatch(ctx, by)
	if err != nil {
		return 0, err
	}
	go s.runWorkBatch(context.WithoutCancel(ctx), id, false)
	return id, nil
}

// UndoWorks takes a finished run back, in the background.
func (s *Service) UndoWorks(ctx context.Context, batch int64) error {
	if err := s.st.StartWorkUndo(ctx, batch); err != nil {
		return err
	}
	go s.runWorkBatch(context.WithoutCancel(ctx), batch, true)
	return nil
}

// runWorkBatch applies or undoes a run step by step. A panel that stops in
// between leaves the run open: RunWorks goes on with it at the next start.
func (s *Service) runWorkBatch(ctx context.Context, batch int64, undo bool) {
	state := "done"
	step := s.st.ApplyWorkBatch
	if undo {
		state, step = "undone", s.st.UndoWorkBatch
	}
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := step(ctx, batch, workChunk)
		if err != nil {
			s.log.Warn("log.title_works_failed", "error", err.Error())
			_ = s.st.FinishWorkBatch(ctx, batch, "failed", err.Error())
			break
		}
		if n == 0 {
			if err := s.st.FinishWorkBatch(ctx, batch, state, ""); err != nil {
				s.log.Warn("log.title_works_failed", "error", err.Error())
			}
			break
		}
		sleep(ctx, workPause)
	}
	s.Invalidate()
}
