package hoststats

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// counting returns looks whose processor is a quarter busy.
func counting(looks *atomic.Int64, before func()) func(*snapshot) (*snapshot, Stats) {
	return func(last *snapshot) (*snapshot, Stats) {
		n := uint64(looks.Add(1))
		if before != nil {
			before()
		}
		now := &snapshot{at: time.Now(), processor: &processorTimes{busy: 100 * n, idle: 300 * n, cores: 2}, memory: &Memory{TotalBytes: 200, UsedBytes: 50}, network: map[string]flow{"eth0": {1000 * n, 0}}}
		return now, Stats{At: stamp(now.at), CPU: now.cpuSince(last)}
	}
}

func TestManyCallersShareOneMeasurement(t *testing.T) {
	t.Parallel()
	var looks atomic.Int64
	s := &Sampler{look: counting(&looks, func() { time.Sleep(50 * time.Millisecond) })}
	var wait sync.WaitGroup
	for range 50 {
		wait.Go(func() {
			if stats, err := s.Now(context.Background()); err != nil || stats.CPU == nil {
				t.Errorf("%+v, %v", stats, err)
			}
		})
	}
	wait.Wait()
	if _, err := s.Now(context.Background()); err != nil || looks.Load() != 1 {
		t.Fatalf("%d measurements, %v", looks.Load(), err)
	}
	s.last.at = s.last.at.Add(-freshFor) // a second later
	if stats, err := s.Now(context.Background()); err != nil || looks.Load() != 2 || *stats.CPU.Percent != 25 {
		t.Fatalf("%d measurements, %+v, %v", looks.Load(), stats.CPU, err)
	}
}

func TestAKernelThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	var looks atomic.Int64
	answer := make(chan struct{})
	s := &Sampler{look: counting(&looks, func() { <-answer })}
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if _, err := s.Now(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
		cancel()
	}
	if looks.Load() != 1 {
		t.Fatalf("%d measurements hang", looks.Load())
	}
	close(answer)
	if _, err := s.Now(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAMistakeDoesNotEndTheConsole(t *testing.T) {
	t.Parallel()
	var looks atomic.Int64
	good := counting(&looks, nil)
	broken := true
	s := &Sampler{look: func(last *snapshot) (*snapshot, Stats) {
		if broken {
			var none []int
			_ = none[1]
		}
		return good(last)
	}}
	if _, err := s.Now(context.Background()); !errors.Is(err, ErrBroken) {
		t.Fatalf("err = %v", err)
	}
	broken = false
	if _, err := s.Now(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestHistory(t *testing.T) {
	t.Parallel()
	var looks atomic.Int64
	s := &Sampler{look: counting(&looks, nil)}
	later := func(by time.Duration) {
		t.Helper()
		if err := s.refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		s.mark()
		s.mark() // the same measurement is one point
		// Instead of waiting, everything so far moves into the past.
		s.last.at = s.last.at.Add(-by)
		for i := range s.points {
			s.points[i].At = s.points[i].At.Add(-by)
		}
	}
	if points := s.History(); points == nil || len(points) != 0 {
		t.Fatalf("before the first look: %v", points)
	}
	later(Every)
	if len(s.History()) != 0 {
		t.Fatal("a point without anything to compare with")
	}
	later(Every)
	later(5 * Every) // a gap stays one
	later(0)
	points := s.History()
	if len(points) != 3 {
		t.Fatalf("%d points", len(points))
	}
	for i, want := range []int64{100, 100, 20} {
		if p := points[i]; p.CPUPercent != 25 || p.MemoryPercent != 25 || p.Received == nil || *p.Received != want || p.Read != nil {
			t.Errorf("%d: %+v", i, p)
		}
	}
	if gap := points[2].At.Sub(points[1].At); gap < 49*time.Second || gap > 51*time.Second {
		t.Errorf("gap = %v", gap)
	}

	for i := range s.points {
		s.points[i].At = s.points[i].At.Add(-historyLife + 30*time.Second)
	}
	if got := len(s.History()); got != 1 {
		t.Errorf("after an hour: %d points", got)
	}
	// The clock was set back: what lies in the future is dropped, and the order stays.
	s.points[2].At = time.Now().Add(time.Hour)
	s.last.at = s.last.at.Add(-Every)
	later(0)
	if len(s.points) != 1 {
		t.Errorf("points = %+v", s.points)
	}
}

func TestKeepStopsAndTells(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	told := make(chan error, 9)
	s := &Sampler{look: func(*snapshot) (*snapshot, Stats) { panic("x") }}
	done := make(chan struct{})
	go func() { s.Keep(ctx, func(err error) { told <- err }); close(done) }()
	if err := <-told; !errors.Is(err, ErrBroken) {
		t.Errorf("told %v", err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it goes on")
	}
}
