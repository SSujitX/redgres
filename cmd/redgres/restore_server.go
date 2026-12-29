package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/release"
)

const (
	restoreService = "redgres-restore.service"
	unitFolder     = "/etc/systemd/system/"
	systemctl      = "/usr/bin/systemctl"
)

// restoreServer is what `redgres restore` asks of the server. Tests have their own.
type restoreServer struct {
	title    string
	ready    func() error
	folder   string // backupwork.EverythingDir
	record   string // backupwork.RestoreRunFile
	incoming func() (*backupops.LockedFile, error)
	plan     func(ctx context.Context, single bool) (*backupwork.Plan, error)
	oldOwner func(context.Context) (*backupwork.Owner, error)

	start     func(context.Context) error
	works     func(context.Context) bool // the job is there, also while it starts or ends
	otherWork func() bool                // that the job waits for
	full      func() bool                // the job has no room for its record
	misset    func() bool                // the job waits for settings that it can use
	end       func(process int) error    // another window of this command
	room      func(*backupops.EverythingFolder) (int64, error)

	// install is the one command for the packages of all these extensions of this major
	// version of PostgreSQL, or empty. unknown are those for which nobody knows a package,
	// and unanswered those for which the package lists of the server did not answer.
	install func(ctx context.Context, extensions []string, major string) (command string, unknown, unanswered []string)
	update  string // of the packages
	place   func() (sqlitePath string, way setupWay, err error)
	owned   func(context.Context) (bool, error) // whether the console has an account
	link    func(context.Context) (string, error)
}

// installExtensions is the command that installs the packages of extensions, each package
// once. unknown are the extensions for which nobody knows one. The lists of the server are
// asked only for what the fixed list does not say, and unanswered are those for which they
// did not answer.
func installExtensions(ctx context.Context, family hostsystem.Family, system string, extensions []string, major string) (command string, unknown, unanswered []string) {
	var packages, others []string
	for _, extension := range extensions {
		names := offeredPackages(family, extension, major)
		if len(names) == 0 {
			others = append(others, extension)
		}
		for _, name := range names {
			if !slices.Contains(packages, name) {
				packages = append(packages, name)
			}
		}
	}
	if len(others) > 0 {
		packages, unknown, unanswered = family.ExtensionPackages(ctx, others, major, packages)
	}
	return family.InstallPackages(system, packages...), unknown, unanswered
}

// offeredPackages are the packages of an extension that the console offers, for a version
// of PostgreSQL that Redgres installs. The fixed list names them (ADR-028), so nothing is
// guessed from the names in the lists of the server. It is empty for every other
// extension, and for one that comes with PostgreSQL itself: AlmaLinux keeps those in a
// package of its own, which its lists name.
func offeredPackages(family hostsystem.Family, extension, major string) []string {
	entry, listed := pgextensions.Find(extension)
	version, err := strconv.Atoi(major)
	if !listed || err != nil || !release.SupportedPostgreSQLMajor(version) {
		return nil
	}
	return entry.Packages(family, version)
}

func thisServer() restoreServer {
	family, system := hostsystem.Read(""), hostsystem.Release("")
	read := anew(func() (config.Config, error) {
		// Only a server with PostgreSQL and Redis has backups, so its path rules always apply.
		if err := os.Setenv("REDGRES_ENVIRONMENT", config.EnvironmentProduction); err != nil {
			return config.Config{}, err
		}
		return installedConfig()
	})
	settings := sync.OnceValues(read)
	s := restoreServer{
		title: hostsystem.Title(""),
		ready: func() error {
			if _, err := os.Stat(unitFolder + restoreService); errors.Is(err, fs.ErrNotExist) {
				return &refused{text: "Nothing can be restored here: this installation has no PostgreSQL and no Redis of its own."}
			} else {
				return err
			}
		},
		folder:   backupwork.EverythingDir,
		record:   backupwork.RestoreRunFile,
		incoming: func() (*backupops.LockedFile, error) { return backupops.OpenSentFile(backupwork.IncomingDir) },
		plan: func(ctx context.Context, single bool) (*backupwork.Plan, error) {
			cfg, err := settings()
			if err != nil {
				return nil, err
			}
			return backupops.PlanEverything(ctx, cfg, single)
		},
		oldOwner: func(ctx context.Context) (*backupwork.Owner, error) {
			cfg, err := settings()
			if err != nil {
				return nil, err
			}
			return backupops.OldOwner(ctx, cfg)
		},
		start: func(ctx context.Context) error {
			// Not until its end: that can be hours away.
			said, err := exec.CommandContext(ctx, systemctl, "start", "--no-block", restoreService).CombinedOutput()
			if text := strings.TrimSpace(string(said)); err != nil && text != "" {
				err = fmt.Errorf("%s: %w", text, err)
			}
			return err
		},
		works: func(ctx context.Context) bool {
			said, err := exec.CommandContext(ctx, systemctl, "show", "--property=ActiveState", "--value", restoreService).Output()
			switch strings.TrimSpace(string(said)) {
			case "active", "activating", "reloading", "deactivating":
				return err == nil
			}
			return false
		},
		otherWork: backupops.OtherWork,
		full:      func() bool { return backupops.DiskFull(backupwork.EverythingDir) },
		misset:    func() bool { return backupops.WaitsForSettings(read) },
		end: func(process int) error {
			other, err := os.FindProcess(process)
			if err != nil {
				return err
			}
			return other.Signal(syscall.SIGTERM)
		},
		room: (*backupops.EverythingFolder).Room,
		install: func(ctx context.Context, extensions []string, major string) (string, []string, []string) {
			return installExtensions(ctx, family, system, extensions, major)
		},
		update: "sudo apt-get update && sudo apt-get upgrade",
		place:  func() (string, setupWay, error) { return setupPlace("", "") },
		owned: func(ctx context.Context) (bool, error) {
			path, _, err := setupPlace("", "")
			if err != nil {
				return false, err
			}
			_, err = installedOwnerHash(ctx, path)
			if errors.Is(err, errNoOwner) {
				return false, nil
			}
			return err == nil, err
		},
		link: func(ctx context.Context) (string, error) {
			path, way, err := setupPlace("", "")
			if err != nil {
				return "", err
			}
			return newSetupLink(ctx, path, way)
		},
	}
	if family == hostsystem.RHEL {
		s.update = "sudo dnf upgrade"
	}
	return s
}
