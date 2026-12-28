// Package roothelper is what the two root helpers of ADR-016 share: the Unix
// socket systemd hands them, the check of who is calling, and the first line of
// a call. A request is one line of JSON and so is its answer.
package roothelper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
	"unicode/utf8"
)

const (
	// maxLine bounds a request before anything of it is parsed. The longest one
	// carries two passwords of 1024 bytes, each byte written as six.
	maxLine = 16 << 10

	dialTimeout = 3 * time.Second
)

var (
	// ErrUnavailable means that the helper is not installed or does not answer.
	ErrUnavailable = errors.New("root helper is not available")
	ErrCaller      = errors.New("caller is not allowed")
	ErrRequest     = errors.New("request is not valid")
)

// ReadRequest reads one line of JSON into dest. Unknown fields are refused.
func ReadRequest(r *bufio.Reader, dest any) error {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			return ErrRequest
		}
		line = append(line, part...)
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return ErrRequest
		}
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil || dec.More() {
		return ErrRequest
	}
	return nil
}

// WriteLine writes one JSON value and ends the line.
func WriteLine(w io.Writer, value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = w.Write(append(line, '\n'))
	return err
}

// Short cuts what a caller says about itself, before it goes into the journal of the system.
func Short(text string) string {
	const most = 128
	if len(text) <= most {
		return text
	}
	cut := most
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// Dial connects to the socket of a helper. The error never carries the reason
// to the browser; callers log it.
func Dial(ctx context.Context, path string) (*net.UnixConn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return conn.(*net.UnixConn), nil
}
