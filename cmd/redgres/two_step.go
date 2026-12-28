package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
)

const (
	twoStepUsage = "usage: redgres two-step off | redgres two-step status"

	// twoStepDoCommand is `redgres two-step do PATH off|status`. The command starts it as
	// the account of the service, which owns the control state; nobody types it.
	twoStepDoCommand = "do"

	turnTwoStepOff = "sudo " + installedBinary + " two-step off"
)

// runTwoStep is how root ends the second step at sign-in (ADR-032). The phone can be lost
// together with the recovery codes, and whoever is root owns the server anyway.
func runTwoStep(args []string) error {
	if len(args) == 3 && args[0] == twoStepDoCommand {
		return doTwoStep(args[1], args[2], os.Stdout)
	}
	if len(args) != 1 || args[0] != "off" && args[0] != "status" {
		return errors.New(twoStepUsage)
	}
	path, err := ownerState()
	if err != nil {
		return err
	}
	said, err := twoStepOf(context.Background(), path, args[0])
	if err != nil {
		return err
	}
	fmt.Println(said)
	return nil
}

// twoStepOf does it as the service where that can write to the folder of the database, for
// the same reason as storeOwner.
func twoStepOf(ctx context.Context, path, what string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(path); err != nil {
		return "", fmt.Errorf("there is no account in %s: %w", path, err)
	}
	controlled, err := serviceControls(path)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	if !controlled {
		err = doTwoStep(path, what, &out)
	} else {
		var printed []byte
		if printed, err = runAsService(ctx, nil, "two-step", twoStepDoCommand, path, what); err != nil {
			err = serviceStateError("the second step could not be read or changed", path, err)
		}
		out.Write(printed)
	}
	if err != nil {
		return "", err
	}
	// The service wrote it, and it goes to the terminal of root: only the known lines do.
	for _, line := range []string{twoStepOnText, twoStepOffText, twoStepWasOffText, twoStepEndedText} {
		if strings.TrimSpace(out.String()) == line {
			return line, nil
		}
	}
	return "", errors.New("the second step did not answer as expected")
}

const (
	twoStepOnText     = "The second step is on: a sign-in needs the password and a code."
	twoStepOffText    = "The second step is off: a sign-in needs the password alone."
	twoStepWasOffText = "The second step was off already."
	twoStepEndedText  = "The second step is off now. The password alone signs in. Turn it on again in Settings, with the new phone."
)

func doTwoStep(path, what string, out io.Writer) error {
	if what != "status" && what != "off" {
		return errors.New(twoStepUsage)
	}
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := auth.EnsureSignIn(db); err != nil {
		return err
	}
	step := auth.TwoStep{DB: db, KeyFile: auth.TwoStepKeyFile(path)}
	said := ""
	switch what {
	case "status":
		status, err := step.Status()
		if err != nil {
			return err
		}
		if said = twoStepOffText; status.On {
			said = twoStepOnText
		}
	case "off":
		owner, err := auth.GetOwner(db)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoOwner
		} else if err != nil {
			return err
		}
		was, err := step.TurnOff(auth.ByOwner{Actor: owner.Username, How: "command"})
		if err != nil {
			return err
		}
		if said = twoStepWasOffText; was {
			said = twoStepEndedText
		}
	}
	_, err = fmt.Fprintln(out, said)
	return err
}

// twoStepStays says after a new password that the sign-in still asks for a code. A lost
// password is no lost phone, and a new one must not take the second step away silently.
func twoStepStays(path string, out io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if said, err := twoStepOf(ctx, path, "status"); err == nil && said == twoStepOnText {
		fmt.Fprintf(out, "The sign-in still asks for a code of your app after the password. If the phone is gone too: %s\n", turnTwoStepOff)
	}
}
