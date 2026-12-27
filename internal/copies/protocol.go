package copies

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
)

const (
	opKey      = "key"
	opTest     = "test"
	opSave     = "save"
	opOff      = "off"
	opSend     = "send"
	opWake     = "wake"
	opPassword = "password"

	// tryTime is how long the test of a place may take, and callTime a bit more.
	tryTime  = 60 * time.Second
	callTime = 80 * time.Second
)

// request is every call. Fields a call does not use stay empty.
type request struct {
	Op string `json:"op"`
	// Password is that of the owner, and NewPassword replaces it.
	Password    string `json:"password,omitempty"`
	NewPassword string `json:"new_password,omitempty"`
	// Backup is the one to send. Without it that is the newest, because the owner asked.
	Backup string  `json:"backup,omitempty"`
	Choice *Choice `json:"choice,omitempty"`
	// Actor and Client are for the journal. The helper cannot check them.
	Actor  string `json:"actor,omitempty"`
	Client string `json:"client,omitempty"`
}

// Choice is what the owner typed. A secret that is empty stays what it was, as long as
// the place is the same.
type Choice struct {
	Place        copystore.Place `json:"place"`
	FilePassword string          `json:"file_password,omitempty"`
	KeepDays     int             `json:"keep_days"`
	AfterOwn     bool            `json:"after_own"`
}

// answer is what the helper says to every call. Refused is empty on success.
type answer struct {
	Refused     string `json:"refused,omitempty"`
	WaitSeconds int    `json:"wait_seconds,omitempty"`
	Field       string `json:"field,omitempty"`  // of a choice that cannot be right
	Code        string `json:"code,omitempty"`   // of package copystore
	Detail      string `json:"detail,omitempty"` // to the code
	Key         string `json:"key,omitempty"`    // the public half
}

const (
	refusedPassword = "password"
	refusedLocked   = "locked"
	refusedOff      = "off"
	refusedChoice   = "choice"
	refusedPlace    = "place"
	refusedThere    = "there"
	refusedRunning  = "running"
	refusedNothing  = "nothing"
	refusedRequest  = "request"
	refusedFailed   = "failed"
)

var (
	// ErrThere means that the newest backup is at the place already.
	ErrThere = errors.New("the newest backup is there already")
	// ErrRunning means that the newest backup is on its way.
	ErrRunning = errors.New("the newest backup is on its way")
	// ErrNothing means that this server has no backup.
	ErrNothing = errors.New("there is no backup to send")
	errFailed  = errors.New("the helper for the copies reported a failure")
)

// ChoiceError names the field of a choice that cannot be right.
type ChoiceError struct{ Field string }

func (e ChoiceError) Error() string { return "this cannot be the " + e.Field }

// Client talks to the helper. It never gets a secret back.
type Client struct{ Path string }

// Caller is written to the journal by the helper.
type Caller struct{ Actor, Client string }

// Key returns the public half of the key for SFTP. The helper makes one when it has none.
func (c Client) Key(ctx context.Context) (string, error) {
	reply, err := c.call(ctx, request{Op: opKey})
	return reply.Key, err
}

// Test writes, reads and deletes a small file at the place. What is wrong with the place
// is a *copystore.Error.
func (c Client) Test(ctx context.Context, choice Choice) error {
	_, err := c.call(ctx, request{Op: opTest, Choice: &choice})
	return err
}

// Save tests the place, keeps the choice and begins with the newest backup.
func (c Client) Save(ctx context.Context, caller Caller, password string, choice Choice) error {
	_, err := c.call(ctx, request{Op: opSave, Password: password, Choice: &choice, Actor: caller.Actor, Client: caller.Client})
	return err
}

// Off ends the copies and forgets the place and its secrets.
func (c Client) Off(ctx context.Context, caller Caller, password string) error {
	_, err := c.call(ctx, request{Op: opOff, Password: password, Actor: caller.Actor, Client: caller.Client})
	return err
}

// Send asks for a copy of one backup, or of the newest one when backup is empty.
func (c Client) Send(ctx context.Context, caller Caller, backup string) error {
	_, err := c.call(ctx, request{Op: opSend, Backup: backup, Actor: caller.Actor, Client: caller.Client})
	return err
}

// Wake lets the helper go on with what a restart of the server has ended.
func (c Client) Wake(ctx context.Context) error {
	_, err := c.call(ctx, request{Op: opWake})
	return err
}

// ChangePassword follows a change of the owner password. The helper checks the current
// one itself. ErrOff means that there was nothing to change.
func (c Client) ChangePassword(ctx context.Context, caller Caller, current, next string) error {
	_, err := c.call(ctx, request{Op: opPassword, Password: current, NewPassword: next, Actor: caller.Actor, Client: caller.Client})
	return err
}

func (c Client) call(ctx context.Context, req request) (answer, error) {
	conn, err := roothelper.Dial(ctx, c.Path)
	if err != nil {
		return answer{}, err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })()
	_ = conn.SetDeadline(time.Now().Add(callTime))
	if err := roothelper.WriteLine(conn, req); err != nil {
		return answer{}, errors.Join(roothelper.ErrUnavailable, err)
	}
	line, err := bufio.NewReaderSize(conn, 32<<10).ReadSlice('\n')
	if err != nil {
		return answer{}, errors.Join(roothelper.ErrUnavailable, err)
	}
	var reply answer
	if err := json.Unmarshal(line, &reply); err != nil {
		return answer{}, errors.Join(roothelper.ErrUnavailable, err)
	}
	return reply, reply.err()
}

func (a answer) err() error {
	wait := time.Duration(a.WaitSeconds) * time.Second
	switch a.Refused {
	case "":
		return nil
	case refusedPassword:
		return hostterm.PasswordError{Wait: wait}
	case refusedLocked:
		return hostterm.LockedError{Wait: wait}
	case refusedOff:
		return ErrOff
	case refusedChoice:
		return ChoiceError{a.Field}
	case refusedPlace:
		return &copystore.Error{Code: a.Code, Detail: a.Detail}
	case refusedThere:
		return ErrThere
	case refusedRunning:
		return ErrRunning
	case refusedNothing:
		return ErrNothing
	}
	return errFailed
}

func refusal(err error) (answer, bool) {
	var wrong hostterm.PasswordError
	var locked hostterm.LockedError
	var choice ChoiceError
	var place *copystore.Error
	switch {
	case errors.As(err, &wrong):
		return answer{Refused: refusedPassword, WaitSeconds: seconds(wrong.Wait)}, true
	case errors.As(err, &locked):
		return answer{Refused: refusedLocked, WaitSeconds: seconds(locked.Wait)}, true
	case errors.Is(err, ErrOff), errors.Is(err, hostterm.ErrOff):
		return answer{Refused: refusedOff}, true
	case errors.As(err, &choice):
		return answer{Refused: refusedChoice, Field: choice.Field}, true
	case errors.As(err, &place):
		return answer{Refused: refusedPlace, Code: place.Code, Detail: place.Detail}, true
	case errors.Is(err, ErrThere):
		return answer{Refused: refusedThere}, true
	case errors.Is(err, ErrRunning):
		return answer{Refused: refusedRunning}, true
	case errors.Is(err, ErrNothing):
		return answer{Refused: refusedNothing}, true
	}
	return answer{Refused: refusedFailed}, false
}

func seconds(wait time.Duration) int { return int((wait + time.Second - 1) / time.Second) }
