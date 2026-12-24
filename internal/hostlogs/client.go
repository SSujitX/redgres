package hostlogs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/roothelper"
)

const (
	// answerTime is a little more than the helper takes at most.
	answerTime = maxTime + 4*time.Second
	// maxAnswerLine is what the web process reads of an answer. The helper keeps
	// to 1 MiB; this holds if it does not.
	maxAnswerLine = 1<<20 + 64<<10
)

// Client asks the helper. It holds no connection between requests.
type Client struct{ Socket string }

// Sources returns all sources in their fixed order.
func (c Client) Sources(ctx context.Context) ([]Source, error) {
	a, err := c.ask(ctx, request{Op: opSources})
	if err != nil {
		return nil, err
	}
	if len(a.Sources) != len(sources) {
		return nil, errors.New("logs helper: unexpected list of sources")
	}
	return a.Sources, nil
}

// Read returns one page. The query must have passed Check.
func (c Client) Read(ctx context.Context, q Query) (Page, error) {
	a, err := c.ask(ctx, request{Op: opRead, Query: q})
	if err != nil {
		return Page{}, err
	}
	if a.Page == nil || a.Page.Entries == nil {
		return Page{}, errors.New("logs helper: answer without a page")
	}
	return *a.Page, nil
}

// Usage says how much space the logs take.
type Usage struct {
	// SystemBytes is the journal of the system, that of redgres.service and the
	// files rsyslog keeps beside them.
	SystemBytes int64 `json:"system_bytes"`
	// DatabaseBytes is what PostgreSQL and PgBouncer wrote.
	DatabaseBytes int64 `json:"database_bytes"`
}

func (c Client) Usage(ctx context.Context) (Usage, error) {
	a, err := c.ask(ctx, request{Op: opUsage})
	if err != nil {
		return Usage{}, err
	}
	if a.Usage == nil {
		return Usage{}, errors.New("logs helper: answer without the usage")
	}
	return *a.Usage, nil
}

func (c Client) ask(ctx context.Context, q request) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	conn, err := roothelper.Dial(ctx, c.Socket)
	if err != nil {
		return answer{}, err
	}
	defer conn.Close()
	// Closing ends the helper as well.
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })()
	if err := roothelper.WriteLine(conn, q); err != nil {
		return answer{}, fmt.Errorf("%w: %w", roothelper.ErrUnavailable, err)
	}
	line, size, err := readLine(bufio.NewReader(io.LimitReader(conn, maxAnswerLine+1)), maxAnswerLine)
	if err != nil {
		return answer{}, fmt.Errorf("%w: %w", roothelper.ErrUnavailable, err)
	}
	var a answer
	if size > maxAnswerLine || json.Unmarshal(line, &a) != nil {
		return answer{}, errors.New("logs helper: answer is not valid")
	}
	switch a.Error {
	case "":
		return a, nil
	case failUnknownSource:
		return answer{}, ErrUnknownSource
	case failBadPosition:
		return answer{}, ErrBadPosition
	case failBadRequest:
		return answer{}, ErrBadRequest
	}
	return answer{}, fmt.Errorf("logs helper: %s", a.Detail)
}

func isGone(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}
