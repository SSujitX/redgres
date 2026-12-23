// Package hoststats measures the server that Redgres runs on (ADR-020). It reads
// files that every account may read and starts no program. Of a process it takes
// the name, the account, processor time and memory, never the command line or the
// environment, because programs get passwords that way.
package hoststats

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

const (
	// Every is the distance between two points of the history.
	Every = 10 * time.Second
	// historyLife is how far the history goes back. It is only in memory.
	historyLife = time.Hour
	// freshFor is how long one measurement serves everybody who asks. Shorter
	// distances would also make the numbers jump: processor time is counted in
	// hundredths of a second.
	freshFor = time.Second
	// patience is how long the history waits for a measurement.
	patience = 5 * time.Second

	// busiest is how many processes are listed for the processor and for memory.
	busiest = 20
)

// The programs that Redgres looks after, in the order of the answer. Other is
// everything else, the kernel too.
const (
	PostgreSQL   = "postgresql"
	PgBouncer    = "pgbouncer"
	Redis        = "redis"
	Redgres      = "redgres"
	Tunnel       = "tunnel"
	PgAdmin      = "pgadmin"
	RedisInsight = "redis_insight"
	Other        = "other"
)

var serviceOrder = []string{PostgreSQL, PgBouncer, Redis, Redgres, Tunnel, PgAdmin, RedisInsight}

// Stats is one look at the server. What could not be measured is nil, never 0.
// Rates and percentages are averages since the look before.
type Stats struct {
	At           time.Time     `json:"at"`
	System       System        `json:"system"`
	CPU          *CPU          `json:"cpu"`
	Memory       *Memory       `json:"memory"`
	Disks        []Disk        `json:"disks"`
	DiskActivity *DiskActivity `json:"disk_activity"`
	Network      *Network      `json:"network"`
	Services     []Service     `json:"services"`
	Processes    []Process     `json:"processes"`
}

type System struct {
	Hostname  *string    `json:"hostname"`
	OS        *string    `json:"os"`
	Kernel    *string    `json:"kernel"`
	Arch      string     `json:"arch"`
	CPUModel  *string    `json:"cpu_model"` // most ARM servers do not name it
	StartedAt *time.Time `json:"started_at"`
	Timezone  *string    `json:"timezone"`
}

// CPU is in percent of all cores together. Percent, WaitingPercent and
// StolenPercent do not overlap.
type CPU struct {
	Percent        *float64  `json:"percent"`
	Cores          int       `json:"cores"`
	Load           []float64 `json:"load"`            // the last 1, 5 and 15 minutes
	WaitingPercent *float64  `json:"waiting_percent"` // idle, but something waits for a disk
	StolenPercent  *float64  `json:"stolen_percent"`  // the machine below gave it to another server
}

type Memory struct {
	TotalBytes     int64 `json:"total_bytes"`
	UsedBytes      int64 `json:"used_bytes"` // total minus available
	AvailableBytes int64 `json:"available_bytes"`
	SwapTotalBytes int64 `json:"swap_total_bytes"`
	SwapUsedBytes  int64 `json:"swap_used_bytes"`
}

type Disk struct {
	Mount        string   `json:"mount"`
	Type         string   `json:"type"`
	TotalBytes   int64    `json:"total_bytes"`
	UsedBytes    int64    `json:"used_bytes"`
	FreeBytes    int64    `json:"free_bytes"`    // what ordinary programs may still use
	FilesPercent *float64 `json:"files_percent"` // of the files it can hold; some file systems have no limit
}

type DiskActivity struct {
	ReadPerSecond    int64 `json:"read_bytes_per_second"`
	WrittenPerSecond int64 `json:"written_bytes_per_second"`
}

type Network struct {
	ReceivedPerSecond *int64 `json:"received_bytes_per_second"`
	SentPerSecond     *int64 `json:"sent_bytes_per_second"`
	ReceivedBytes     int64  `json:"received_bytes"` // since the server started
	SentBytes         int64  `json:"sent_bytes"`
}

type Service struct {
	ID          string   `json:"id"`
	Running     bool     `json:"running"`
	CPUPercent  *float64 `json:"cpu_percent"`
	MemoryBytes *int64   `json:"memory_bytes"` // without what the kernel can drop at any time
	Processes   int      `json:"processes"`
}

type Process struct {
	PID         int      `json:"pid"`
	Name        string   `json:"name"`
	Account     string   `json:"account"`
	CPUPercent  *float64 `json:"cpu_percent"`
	MemoryBytes int64    `json:"memory_bytes"` // its own, without what it shares with others
	Service     string   `json:"service"`
}

// Point is one moment of the history.
type Point struct {
	At            time.Time `json:"at"`
	CPUPercent    float64   `json:"cpu_percent"`
	MemoryPercent float64   `json:"memory_percent"`
	Received      *int64    `json:"received"`
	Sent          *int64    `json:"sent"`
	Read          *int64    `json:"read"`
	Written       *int64    `json:"written"`
}

// ErrBroken means that the files of the kernel could not be read as expected.
var ErrBroken = errors.New("the server could not be measured")

// Sampler measures the server, one measurement at a time.
type Sampler struct {
	look func(before *snapshot) (*snapshot, Stats)

	mu      sync.Mutex
	last    *snapshot
	stats   Stats
	running *measurement
	marked  *snapshot // of the newest point
	points  []Point
}

type measurement struct {
	done chan struct{}
	err  error
}

func New() *Sampler { return &Sampler{look: newReader("/").look} }

// Now returns a measurement that is at most a second old.
func (s *Sampler) Now(ctx context.Context) (Stats, error) {
	if err := s.refresh(ctx); err != nil {
		return Stats{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats, nil
}

// refresh measures unless somebody did so a moment ago. All who ask meanwhile
// wait for the same measurement. It has its own goroutine: a read that hangs
// keeps that one, and not every request that comes after it.
func (s *Sampler) refresh(ctx context.Context) error {
	s.mu.Lock()
	if s.last != nil && time.Since(s.last.at) < freshFor {
		s.mu.Unlock()
		return nil
	}
	m := s.running
	if m == nil {
		m = &measurement{done: make(chan struct{})}
		s.running = m
		go s.run(m, s.last)
	}
	s.mu.Unlock()
	select {
	case <-m.done:
		return m.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Sampler) run(m *measurement, before *snapshot) {
	defer close(m.done)
	defer func() {
		// Nothing that stands in /proc may end the console.
		if reason := recover(); reason != nil {
			s.mu.Lock()
			m.err, s.running = fmt.Errorf("%w: %v", ErrBroken, reason), nil
			s.mu.Unlock()
		}
	}()
	now, stats := s.look(before)
	s.mu.Lock()
	s.last, s.stats, s.running = now, stats, nil
	s.mu.Unlock()
}

// Keep fills the history until ctx ends. failed is told when a point is missing.
func (s *Sampler) Keep(ctx context.Context, failed func(error)) {
	// The second look comes soon, because the first has nothing to compare with.
	next := time.NewTimer(freshFor + 100*time.Millisecond)
	defer next.Stop()
	for {
		wait, cancel := context.WithTimeout(ctx, patience)
		err := s.refresh(wait)
		cancel()
		if err == nil {
			s.mark()
		} else if ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-next.C:
			next.Reset(Every)
		}
	}
}

// mark adds the newest measurement to the history, compared with the one of the
// point before and not with that of the last visitor.
func (s *Sampler) mark() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, before := s.last, s.marked
	if now == before {
		return
	}
	s.marked = now
	cpu, memory := now.cpuSince(before), now.memory
	if cpu == nil || cpu.Percent == nil || memory == nil {
		return
	}
	point := Point{At: stamp(now.at), CPUPercent: *cpu.Percent, MemoryPercent: percent(float64(memory.UsedBytes), float64(memory.TotalBytes))}
	if n := now.networkSince(before); n != nil {
		point.Received, point.Sent = n.ReceivedPerSecond, n.SentPerSecond
	}
	if d := now.disksSince(before); d != nil {
		point.Read, point.Written = &d.ReadPerSecond, &d.WrittenPerSecond
	}
	s.points = append(slices.DeleteFunc(s.points, func(p Point) bool {
		return point.At.Sub(p.At) >= historyLife || !p.At.Before(point.At) // the clock was set back
	}), point)
}

// History returns the points of the last hour, the oldest first.
func (s *Sampler) History() []Point {
	s.mu.Lock()
	defer s.mu.Unlock()
	since := time.Now().Add(-historyLife)
	points := make([]Point, 0, len(s.points))
	for _, p := range s.points {
		if p.At.After(since) {
			points = append(points, p)
		}
	}
	return points
}
