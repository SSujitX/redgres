// Package hostterm is the terminal of ADR-016. The helper side runs as root,
// checks the password and owns the shell. The client side runs in the
// web process and only carries bytes. The two talk over a Unix socket: one line
// of JSON each way, and after an attach a stream of frames.
package hostterm

import (
	"encoding/binary"
	"errors"
	"io"
	"time"
)

const (
	opStatus = "status"
	opOpen   = "open"
	opAttach = "attach"
	opEnd    = "end"
	opLock   = "lock"
	opChange = "password"
)

// request is every call of the web process. Fields a call does not use stay empty.
type request struct {
	Op       string `json:"op"`
	Password string `json:"password,omitempty"`
	// NewPassword replaces Password.
	NewPassword string `json:"new_password,omitempty"`
	Key         string `json:"key,omitempty"`
	// Owner is the hash of the console session. A key works for that session only.
	Owner string `json:"owner,omitempty"`
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	After int64  `json:"after,omitempty"`
	// Actor and Client are for the journal. The helper cannot check them.
	Actor  string `json:"actor,omitempty"`
	Client string `json:"client,omitempty"`
}

// answer is what the helper says to every call. Refused is empty on success.
type answer struct {
	Refused     string      `json:"refused,omitempty"`
	State       string      `json:"state,omitempty"`
	User        string      `json:"user,omitempty"`
	Host        string      `json:"host,omitempty"`
	WaitSeconds int         `json:"wait_seconds,omitempty"`
	Session     *RunningNow `json:"session,omitempty"`
	Key         string      `json:"key,omitempty"`
	Resumed     bool        `json:"resumed,omitempty"`
	StartedAt   time.Time   `json:"started_at,omitzero"`
	EndsAt      time.Time   `json:"ends_at,omitzero"`
	Offset      int64       `json:"offset,omitempty"`
	Replay      int64       `json:"replay,omitempty"`
	Reset       bool        `json:"reset,omitempty"`
	Ended       bool        `json:"ended,omitempty"`
}

const (
	refusedPassword = "password"
	refusedLocked   = "locked"
	refusedOff      = "off"
	refusedKey      = "key"
	refusedRequest  = "request"
	refusedFailed   = "failed"
)

const (
	StateReady = "ready"
	StateOff   = "off"
)

// RunningNow describes the shell that is open.
type RunningNow struct {
	StartedAt time.Time `json:"started_at"`
	Attached  bool      `json:"attached"`
	Busy      bool      `json:"busy"`
}

// Reasons why a stream or a shell ended, as API.md names them.
const (
	ReasonExit     = "exit"
	ReasonEnded    = "ended"
	ReasonLimit    = "limit"
	ReasonLocked   = "locked"
	ReasonReplaced = "replaced"
	reasonIdle     = "idle"
	reasonStopped  = "stopped"
)

// Closed is the last frame of a stream.
type Closed struct {
	Reason string `json:"reason"`
	Code   int    `json:"code"`
}

// Kinds of frames. A frame is its kind, the length of its content and the content.
const (
	FrameOutput byte = 'o' // to the page: bytes of the shell
	FrameSkip   byte = 's' // to the page: output was dropped, the position moves
	FrameClosed byte = 'x' // to the page: Closed, then the end
	frameInput  byte = 'i' // to the shell
	frameResize byte = 'r' // to the shell: columns, rows
	frameAck    byte = 'a' // to the helper: how far the page has drawn
	frameLock   byte = 'l' // to the helper: the console session is over
)

const (
	maxFrame   = 64 << 10
	frameHead  = 5
	minCols    = 2
	maxCols    = 500
	minRows    = 1
	maxRows    = 300
	keyBytes   = 32
	maxKeyText = 64
)

var errFrame = errors.New("frame is not valid")

func writeFrame(w io.Writer, kind byte, content []byte) error {
	if len(content) > maxFrame {
		return errFrame
	}
	frame := make([]byte, frameHead, frameHead+len(content))
	frame[0] = kind
	binary.BigEndian.PutUint32(frame[1:], uint32(len(content)))
	_, err := w.Write(append(frame, content...))
	return err
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var head [frameHead]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > maxFrame {
		return 0, nil, errFrame
	}
	content := make([]byte, size)
	if _, err := io.ReadFull(r, content); err != nil {
		return 0, nil, err
	}
	return head[0], content, nil
}

// SizeOK reports whether a terminal can have this size.
func SizeOK(cols, rows int) bool {
	return cols >= minCols && cols <= maxCols && rows >= minRows && rows <= maxRows
}

func sizeContent(cols, rows int) []byte {
	content := binary.BigEndian.AppendUint16(nil, uint16(cols))
	return binary.BigEndian.AppendUint16(content, uint16(rows))
}

func parseSize(content []byte) (cols, rows int, err error) {
	if len(content) != 4 {
		return 0, 0, errFrame
	}
	cols, rows = int(binary.BigEndian.Uint16(content)), int(binary.BigEndian.Uint16(content[2:]))
	if !SizeOK(cols, rows) {
		return 0, 0, errFrame
	}
	return cols, rows, nil
}

func parseOffset(content []byte) (int64, error) {
	if len(content) != 8 {
		return 0, errFrame
	}
	offset := int64(binary.BigEndian.Uint64(content))
	if offset < 0 {
		return 0, errFrame
	}
	return offset, nil
}
