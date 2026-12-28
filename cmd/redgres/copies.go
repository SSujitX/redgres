package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
	"github.com/SSujitX/redgres/internal/securefile"
	"golang.org/x/term"
)

const (
	exportUsage = "usage: redgres backup export [--backup ID] [--password-file FILE] FILE | -"
	copiesUsage = "usage: redgres backup copies | redgres backup copies password | redgres backup copies off"
	fetchUsage  = "usage: redgres backup fetch [NAME] [--to FILE]"

	copiesService     = "redgres-copies.service"
	newCopiesPassword = "sudo " + installedBinary + " backup copies password"

	// fetchTries is how often a download goes on that stopped without a byte in between.
	fetchTries = 6
	halfFile   = ".part"
)

// copiesCommand is `redgres backup export`, `copies` and `fetch` (ADR-030): the locked
// file of a backup on the command line, and the copies at the other place.
type copiesCommand struct {
	dir, record string
	boot        string // the ID of the present start of this server
	client      copies.Client
	passwords   hostterm.Passwords
	database    string
	ownerHash   func(context.Context) (string, error)
	stop        func(context.Context) (bool, error)
	catalog     func() (string, error)
	vaultKey    func() ([]byte, error)
	allowed     func(fs.FileInfo) error
	handedOver  func(fs.FileInfo) error
	open        func(ctx context.Context, dir string, place copystore.Place, options copystore.Options) (copystore.Store, error)
	// line and secret ask the person at the keyboard. Nothing typed for secret is seen.
	line, secret func(question string) (string, error)
	pause        func(context.Context, int) error
	out, say     io.Writer
}

func newCopiesCommand() copiesCommand {
	database, _ := config.InstalledSQLitePath(config.DefaultEnvFile) // only for the password, which then says why
	typed := bufio.NewReader(os.Stdin)
	boot, _ := hoststats.Boot()
	return copiesCommand{
		dir: copies.DefaultDir, record: backupwork.CopiesFile, boot: boot, client: copies.Client{Path: copies.DefaultSocket},
		passwords: hostterm.Passwords{Dir: copies.DefaultDir}, database: database,
		ownerHash: func(ctx context.Context) (string, error) { return installedOwnerHash(ctx, database) },
		stop:      func(ctx context.Context) (bool, error) { return stopService(ctx, copiesService) },
		catalog:   copies.InstalledCatalog, vaultKey: copies.InstalledVaultKey, allowed: copies.OfTheConsole, handedOver: copies.HandedOver, open: copies.OpenPlace,
		line: func(question string) (string, error) {
			fmt.Fprint(os.Stderr, question)
			line, err := typed.ReadString('\n')
			if err != nil {
				return "", errors.New("there is no answer")
			}
			return strings.TrimSpace(line), nil
		},
		secret: func(question string) (string, error) {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return "", errors.New("a password must be typed in a terminal, or come from --password-file")
			}
			fmt.Fprint(os.Stderr, question)
			typed, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			return string(typed), err
		},
		pause: waitBetween, out: os.Stdout, say: os.Stderr,
	}
}

func waitBetween(ctx context.Context, try int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second << min(try, 5)):
		return nil
	}
}

// runCopies is the part of `redgres backup` for files that leave this server.
func runCopies(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("redgres backup " + args[0] + " needs root: put sudo in front")
	}
	if args[0] == "copies" && len(args) > 1 && args[1] == "serve" {
		return serveCopies(args[2:])
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	c := newCopiesCommand()
	switch args[0] {
	case "export":
		return c.export(ctx, args[1:])
	case "fetch":
		return c.fetch(ctx, args[1:])
	}
	switch {
	case len(args) == 1:
		return c.list(ctx)
	case len(args) == 2 && args[1] == "password":
		return c.newPassword(ctx)
	case len(args) == 2 && args[1] == "off":
		return c.off(ctx)
	}
	return errors.New(copiesUsage)
}

func serveCopies(args []string) error {
	fs := flag.NewFlagSet("backup copies serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	socket := fs.String("socket", "", "listen on this path instead of the socket systemd passes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket != "" && !filepath.IsAbs(*socket) {
		return errors.New("--socket must be an absolute path")
	}
	listener, err := roothelper.Listener(*socket)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return copies.NewServer(slog.New(slog.NewJSONHandler(os.Stderr, nil))).Serve(ctx, listener)
}

// export writes the same file as a download in the console.
func (c copiesCommand) export(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("export", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	id := flags.String("backup", "", "")
	passwordFile := flags.String("password-file", "", "")
	if flags.Parse(args) != nil || flags.NArg() != 1 || flags.Arg(0) == "" || *id != "" && !backupwork.ValidID(*id) {
		return errors.New(exportUsage)
	}
	path := flags.Arg(0)
	catalog, err := c.catalog()
	if err != nil {
		return err
	}
	if *id == "" {
		if *id, err = copies.Newest(catalog, time.Now(), c.handedOver); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if *id == "" {
			return errors.New("there is no backup on this server yet. Make one with: systemctl start redgres-backup.service")
		}
	}
	set, err := copies.OpenSet(catalog, *id, c.vaultKey, c.allowed)
	if err != nil {
		return err
	}
	defer set.Close()
	password, err := c.filePassword(*passwordFile)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.say, "The backup of %s, %s when it is locked.\n", dayText(set.MadeAt), sizeText(set.Size))
	if path == "-" {
		buffered := bufio.NewWriterSize(c.out, 1<<20)
		return errors.Join(backupfile.Write(ctx, buffered, password, set.Source), buffered.Flush())
	}
	err = newFile(path, func(file *os.File) error { return backupfile.Write(ctx, file, password, set.Source) })
	if err != nil {
		return err
	}
	fmt.Fprintf(c.say, "Written: %s\nWithout its password nobody can open it, not even you. Keep both, and not on this server alone.\n", path)
	return nil
}

// newFile writes a file that is there under its name only when all of it is, and never
// takes the place of another one.
func newFile(path string, write func(*os.File) error) (err error) {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s exists already", path)
	}
	half := path + halfFile
	file, err := os.OpenFile(half, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s is left from before. Delete it first", half)
	}
	if err != nil {
		return err
	}
	err = write(file)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return errors.Join(err, os.Remove(half))
	}
	return os.Rename(half, path)
}

func (c copiesCommand) filePassword(from string) (string, error) {
	const rule = "the password for the file needs 15 to 128 letters, digits and signs of an English keyboard, without a space at either end"
	if from != "" {
		raw, err := securefile.ReadRegular(from, nil)
		if err != nil {
			return "", err
		}
		password := strings.TrimRight(string(raw), "\r\n")
		if !backupfile.ValidPassword(password) {
			return "", errors.New(rule)
		}
		return password, nil
	}
	password, err := c.secret("A password for the file: ")
	if err != nil {
		return "", err
	}
	if !backupfile.ValidPassword(password) {
		return "", errors.New(rule)
	}
	again, err := c.secret("The same once more: ")
	if err == nil && again != password {
		err = errors.New("the two are not the same")
	}
	return password, err
}

// list says how the copies stand, and names those at the other place.
func (c copiesCommand) list(ctx context.Context) error {
	settings, err := copies.Load(c.dir)
	if errors.Is(err, copies.ErrOff) {
		fmt.Fprintf(c.out, "No copies leave this server by themselves. Turn them on in the console, on the page Backup and restore.\nTo bring one back that another server has sent: sudo %s backup fetch\n", installedBinary)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Copies go to %s.\n", placeName(settings.Place))
	if record, err := copies.ReadRecord(c.record); err == nil {
		c.explain(record)
	}
	store, files, err := c.connect(ctx, settings.Place, copystore.Options{}, "")
	if err != nil {
		return err
	}
	defer store.Close()
	fmt.Fprintln(c.out)
	if len(files) == 0 {
		fmt.Fprintln(c.out, "There is no copy yet.")
		return nil
	}
	c.show(files, false)
	fmt.Fprintf(c.out, "\nBring one back with: sudo %s backup fetch NAME\n", installedBinary)
	return nil
}

func (c copiesCommand) explain(record *backupwork.Copies) {
	switch last := record.Last; {
	case last == nil:
	case last.EndedAt == nil && !record.Running(c.boot): // the server went down under it
		fmt.Fprintf(c.out, "The last one, at %s, did not work: %s\nIt goes on by itself within half an hour.\n", dayText(last.StartedAt), troubleText(backupwork.CopyInterrupted, ""))
	case last.EndedAt == nil:
		fmt.Fprintf(c.out, "One is under way since %s: %s of %s.\n", dayText(last.StartedAt), sizeText(last.Sent), sizeText(last.Bytes))
	case last.Failed != "":
		fmt.Fprintf(c.out, "The last one, at %s, did not work: %s\n", dayText(last.StartedAt), troubleText(last.Failed, last.Detail))
		// Of what was cut off, the look of every half hour wakes the helper, so the time in the record is too early.
		if last.Failed == backupwork.CopyInterrupted && last.Again != nil && time.Until(*last.Again) < 30*time.Minute {
			fmt.Fprintln(c.out, "It goes on by itself within half an hour.")
		} else if last.Again != nil {
			fmt.Fprintf(c.out, "It is tried again at %s.\n", dayText(*last.Again))
		}
	}
	if good := record.Good; good != nil {
		fmt.Fprintf(c.out, "The last complete one is of %s, %s.\n", dayText(good.MadeAt), sizeText(good.Bytes))
	}
	if record.NotDeleted != "" {
		fmt.Fprintf(c.out, "Old ones could not be deleted there: %s\n", troubleText(record.NotDeleted, ""))
	}
}

func (c copiesCommand) show(files []copystore.File, numbered bool) {
	for i, file := range files {
		known, _ := copies.ReadName(file.Name)
		number := ""
		if numbered {
			number = fmt.Sprintf("%3d  ", i+1)
		}
		fmt.Fprintf(c.out, "%s%s  %10s  %s\n", number, known.MadeAt.Format("2006-01-02 15:04 UTC"), sizeText(file.Size), file.Name)
	}
}

// connect opens the place and lists the copies of every server, the newest first. When the key
// may not list, it asks for the one called name alone.
func (c copiesCommand) connect(ctx context.Context, place copystore.Place, options copystore.Options, name string) (copystore.Store, []copystore.File, error) {
	store, err := c.open(ctx, c.dir, place, options)
	if err != nil {
		return nil, nil, trouble(err)
	}
	files, err := store.List(ctx, copies.IsCopy)
	unseen := copystore.CodeOf(err) == copystore.ListRefused
	if unseen && name != "" {
		var size int64
		if size, err = store.Size(ctx, name); err == nil {
			files = []copystore.File{{Name: name, Size: size}}
		}
	}
	if err != nil {
		_ = store.Close()
		if err = trouble(err); unseen && name == "" {
			err = fmt.Errorf("%w. Your provider shows the names of the copies, and this brings one back: sudo %s backup fetch NAME", err, installedBinary)
		}
		return nil, nil, err
	}
	slices.SortFunc(files, func(a, b copystore.File) int {
		first, _ := copies.ReadName(a.Name)
		second, _ := copies.ReadName(b.Name)
		return cmp.Or(second.MadeAt.Compare(first.MadeAt), strings.Compare(a.Name, b.Name))
	})
	return store, files, nil
}

// newPassword gives the helper the password of the console, when that was changed without
// it: by somebody who is not root, or in a restored copy of the records.
func (c copiesCommand) newPassword(ctx context.Context) error {
	if _, err := c.passwords.On(); errors.Is(err, hostterm.ErrOff) {
		return errors.New("no copies leave this server, so there is no password for them")
	}
	hash, err := c.ownerHash(ctx)
	if err != nil {
		return err
	}
	password, err := c.secret("Redgres password: ")
	if err != nil {
		return err
	}
	if err := auth.Verify(hash, password); errors.Is(err, auth.ErrMismatchedHash) {
		return errors.New("that is not the password of the console. Nothing was changed")
	} else if err != nil {
		return err
	}
	if err := c.passwords.Set(password, time.Now()); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Changes of the copies ask for this password now.")
	return nil
}

// follow gives the helper the password that create-owner has just stored in database.
func (c copiesCommand) follow(root bool, database, password string) error {
	if !sameFile(database, c.database) {
		return nil
	}
	if !root { // nobody else can look, so it says so in any case where it could matter
		if _, err := os.Lstat(c.record); err == nil {
			fmt.Fprintf(c.say, "The copies away from this server still ask for the password of before. Give them the new one with: %s\n", newCopiesPassword)
		}
		return nil
	}
	_, err := c.passwords.On()
	if errors.Is(err, hostterm.ErrOff) {
		return nil
	}
	if err == nil {
		err = c.passwords.Set(password, time.Now())
	}
	if err != nil {
		return fmt.Errorf("the owner has the new password, but the copies away from this server still ask for the one of before. Run: %s: %w", newCopiesPassword, err)
	}
	return nil
}

// off is for root, who needs no password.
func (c copiesCommand) off(ctx context.Context) error {
	if _, err := copies.Load(c.dir); errors.Is(err, copies.ErrOff) {
		fmt.Fprintln(c.out, "No copies leave this server.")
		return nil
	}
	if _, err := c.stop(ctx); err != nil { // it could still have the settings
		return fmt.Errorf("the helper could not be stopped. Do it with: systemctl stop %s: %w", copiesService, err)
	}
	if err := copies.Forget(c.dir, c.record); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "No copies leave this server any more, and it has forgotten the place with its passwords. The copies there stay.")
	return nil
}

// fetch brings a copy back to a file, also on a server that has never sent one.
func (c copiesCommand) fetch(ctx context.Context, args []string) error {
	var name, to string
	flags := flag.NewFlagSet("fetch", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&to, "to", "", "")
	for { // options can stand before the name and behind it
		if flags.Parse(args) != nil || flags.NArg() > 0 && (name != "" || !copies.IsCopy(flags.Arg(0))) {
			return errors.New(fetchUsage)
		}
		if flags.NArg() == 0 {
			break
		}
		name, args = flags.Arg(0), flags.Args()[1:]
	}
	settings, err := copies.Load(c.dir)
	options, place := copystore.Options{}, settings.Place
	if errors.Is(err, copies.ErrOff) {
		if place, err = c.askPlace(ctx); err == nil {
			// Root has typed the address, so it may be one of the own network.
			options.Allowed = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}
		}
	}
	if err != nil {
		return err
	}
	store, files, err := c.connect(ctx, place, options, name)
	for errors.Is(err, errHostKey) {
		if place, err = c.askHostKey(place, err); err != nil {
			return err
		}
		store, files, err = c.connect(ctx, place, options, name)
	}
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	file, err := c.choose(files, name)
	if err != nil {
		return err
	}
	if to == "" {
		to = file.Name
	}
	reopen := func() (copystore.Store, error) {
		_ = store.Close()
		next, err := c.open(ctx, c.dir, place, options)
		if err == nil {
			store = next
		}
		return next, err
	}
	if err := c.bring(ctx, store, reopen, file, to); err != nil {
		return err
	}
	full, err := filepath.Abs(to)
	if err != nil {
		full = to
	}
	fmt.Fprintf(c.say, "Here it is: %s\nBring its content back with: sudo %s restore %s\n", full, installedBinary, shellName(full, func(string) bool { return true }))
	return nil
}

func (c copiesCommand) choose(files []copystore.File, name string) (copystore.File, error) {
	if len(files) == 0 {
		return copystore.File{}, errors.New("there is no copy at this place. Look at the bucket and the folder once more")
	}
	if name != "" {
		at := slices.IndexFunc(files, func(file copystore.File) bool { return file.Name == name })
		if at < 0 {
			return copystore.File{}, fmt.Errorf("%s is not there", name)
		}
		return files[at], nil
	}
	if len(files) == 1 {
		return files[0], nil
	}
	files = files[:min(len(files), 30)]
	c.show(files, true)
	answer, err := c.line("Which one? [1] ")
	if err != nil {
		return copystore.File{}, err
	}
	number, err := strconv.Atoi(cmp.Or(answer, "1"))
	if err != nil || number < 1 || number > len(files) {
		return copystore.File{}, errors.New("that is not one of the numbers")
	}
	return files[number-1], nil
}

// bring loads the file and goes on where it stopped: after a line that broke, and when the
// command is started once more.
func (c copiesCommand) bring(ctx context.Context, store copystore.Store, reopen func() (copystore.Store, error), file copystore.File, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%s exists already", to)
	}
	half := to + halfFile
	flag := os.O_CREATE | os.O_EXCL
	if _, err := os.Lstat(half); err == nil {
		flag = 0
	}
	out, err := securefile.OpenRegular(absolute(half), os.O_RDWR|flag, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	at, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	other := at > file.Size
	if at > 0 && !other {
		if other, err = beginsOtherwise(ctx, store, file.Name, out); err != nil {
			return trouble(err)
		}
	}
	if other {
		if err = out.Truncate(0); err == nil {
			at, err = out.Seek(0, io.SeekStart)
		}
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.say, "Loading %s, %s.\n", file.Name, sizeText(file.Size))
	if at > 0 {
		fmt.Fprintf(c.say, "%s are here already.\n", sizeText(at))
	}
	for try := 0; at < file.Size; {
		n, err := part(ctx, store, file.Name, at, out)
		if at += n; n > 0 {
			try = 0
		}
		if at >= file.Size {
			break
		}
		var disk *writeError
		if ctx.Err() != nil || errors.As(err, &disk) || copystore.CodeOf(err) == copystore.NotThere || try >= fetchTries {
			return fmt.Errorf("%w. What came so far is in %s, and the same command goes on from there", trouble(cmp.Or(ctx.Err(), err, io.ErrUnexpectedEOF)), half)
		}
		fmt.Fprintf(c.say, "It stopped at %s and goes on.\n", sizeText(at))
		if err := c.pause(ctx, try); err != nil {
			return err
		}
		try++
		if next, err := reopen(); err == nil {
			store = next
		}
	}
	if at > file.Size {
		return errors.New("more came than the file has. Delete " + half + " and try again")
	}
	if err := errors.Join(out.Sync(), out.Close()); err != nil {
		return err
	}
	return os.Rename(half, to)
}

func absolute(path string) string {
	if full, err := filepath.Abs(path); err == nil {
		return full
	}
	return path
}

// writeError is a disk that takes no more.
type writeError struct{ error }

func (e *writeError) Unwrap() error { return e.error }

type diskWriter struct{ file *os.File }

func (w diskWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	if err != nil {
		err = &writeError{err}
	}
	return n, err
}

// beginsOtherwise reports whether half a file is the rest of another copy. The first bytes
// of each one are different, also of the same backup that was sent a second time.
func beginsOtherwise(ctx context.Context, store copystore.Store, name string, half io.ReaderAt) (bool, error) {
	from, err := store.Open(ctx, name, 0)
	if err != nil {
		return false, err
	}
	defer from.Close()
	have := make([]byte, 512)
	n, err := half.ReadAt(have, 0)
	if err != nil && err != io.EOF {
		return false, err
	}
	there := make([]byte, n)
	_, err = io.ReadFull(from, there)
	return !bytes.Equal(have[:n], there), err
}

func part(ctx context.Context, store copystore.Store, name string, at int64, out *os.File) (int64, error) {
	from, err := store.Open(ctx, name, at)
	if err != nil {
		return 0, err
	}
	defer from.Close()
	return io.Copy(diskWriter{out}, from)
}

// askPlace asks for the place on a server that has none.
func (c copiesCommand) askPlace(ctx context.Context) (p copystore.Place, err error) {
	fmt.Fprint(c.say, "This server knows no place for copies, so say where yours are.\n  1  a storage with S3: AWS, Cloudflare R2, Backblaze B2, Wasabi, Hetzner, MinIO\n  2  a server with SFTP\n")
	var failed error
	ask := func(question string) (answer string) {
		if failed == nil {
			answer, failed = c.line(question)
		}
		return answer
	}
	hidden := func(question string) (answer string) {
		if failed == nil {
			answer, failed = c.secret(question)
		}
		return answer
	}
	switch ask("Which one? [1] ") {
	case "", "1":
		p.Kind = copystore.KindS3
		p.Address = ask("Address, such as s3.eu-central-1.amazonaws.com: ")
		p.Bucket = ask("Bucket: ")
		p.Folder = ask("Folder in it, or nothing: ")
		p.Region = ask("Region, or nothing when the address names it: ")
		p.KeyID = ask("Access key ID: ")
		p.Secret = hidden("Secret access key: ")
	case "2":
		p.Kind = copystore.KindSFTP
		p.Address = ask("Address, such as backup.example.com or backup.example.com:23: ")
		p.User = ask("User: ")
		p.Folder = ask("Folder, or nothing: ")
		p.SignIn, p.Secret = copystore.SignInPassword, hidden("Password, or nothing to sign in with a key: ")
		if p.Secret == "" && failed == nil {
			p.SignIn = copystore.SignInKey
			var public string
			if failed = securefile.EnsureRealDir(c.dir, 0o700); failed == nil {
				p.PrivateKey, public, failed = copies.Key(c.dir)
			}
			if failed == nil {
				fmt.Fprintf(c.say, "Add this line to .ssh/authorized_keys of %s on the other server:\n\n%s\n\n", p.User, public)
				ask("Press Enter when it is there. ")
			}
		}
	default:
		return p, errors.New("that is not one of the numbers")
	}
	if failed != nil {
		return p, failed
	}
	p = p.Tidy()
	if field := p.Invalid(); field != "" {
		return p, fmt.Errorf("this cannot be the %s", fieldNames[field])
	}
	return p, ctx.Err()
}

var fieldNames = map[string]string{
	"address": "address", "bucket": "name of the bucket", "folder": "folder", "region": "region", "key_id": "access key ID", "secret": "secret", "user": "user",
}

// errHostKey is for a server with SFTP that nobody has accepted yet.
var errHostKey = errors.New("nobody has accepted the key of this server yet")

func (c copiesCommand) askHostKey(p copystore.Place, err error) (copystore.Place, error) {
	var known *copystore.Error
	if !errors.As(err, &known) {
		return p, err
	}
	fmt.Fprintf(c.say, "The other server shows this key: %s\nCompare it. The provider of a storage box shows it on its page. If the other server is your own, this command shows it there:\n  ssh-keygen -lf %s\n", copystore.Fingerprint(known.Detail), hostKeyFile(known.Detail))
	answer, err := c.line("Is it the right one? [y/N] ")
	if err != nil {
		return p, err
	}
	if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
		return p, errors.New("nothing was sent to it")
	}
	p.HostKey = known.Detail
	return p, nil
}

// hostKeyFile is where OpenSSH keeps the public half of such a key on its own server.
func hostKeyFile(hostKey string) string {
	kind := "rsa"
	switch {
	case strings.HasPrefix(hostKey, "ssh-ed25519 "):
		kind = "ed25519"
	case strings.HasPrefix(hostKey, "ecdsa-"):
		kind = "ecdsa"
	}
	return "/etc/ssh/ssh_host_" + kind + "_key.pub"
}

// trouble says in words what is wrong with the place.
func trouble(err error) error {
	var known *copystore.Error
	switch {
	case !errors.As(err, &known):
		return err
	case known.Code == copystore.HostKeyNew:
		return errors.Join(errHostKey, err)
	}
	return errors.New(troubleText(known.Code, known.Detail))
}

// troubleText has the same meaning as the text of the console for each code.
func troubleText(code, detail string) string {
	if code == copystore.WrongRegion && detail != "" {
		return "the bucket is in another region: " + detail
	}
	if text := troubles[code]; text != "" {
		return text
	}
	return "it failed for a reason that Redgres does not know. Look into the log: journalctl -u " + copiesService
}

var troubles = map[string]string{
	copystore.AddressUnknown:   "nobody knows this address. Look for a typing mistake",
	copystore.AddressRefused:   "the address is inside this server or its network. Root allows it with a line in " + copies.AllowedFile,
	copystore.NoConnection:     "the other side does not answer, or the connection broke",
	copystore.HungUp:           "the other server hangs up at once. After several wrong tries it does that for some minutes, so wait a little",
	copystore.Certificate:      "the certificate is not one for this address",
	copystore.CertificateDate:  "the certificate is not valid now. Look at the clock of this server",
	copystore.ClockWrong:       "the clock of this server is wrong. Look at it with: timedatectl",
	copystore.KeyRefused:       "the key or the password is not accepted",
	copystore.WrongRegion:      "the bucket is in another region",
	copystore.BucketMissing:    "there is no bucket with this name",
	copystore.FolderMissing:    "the folder is not there and cannot be made",
	copystore.NotAStorage:      "something answers at this address, but it is no storage with S3 and no server with SFTP",
	copystore.WriteRefused:     "the key may not write there",
	copystore.ReadRefused:      "the key may not read there",
	copystore.ListRefused:      "the key may not list what is there",
	copystore.DeleteRefused:    "the key may not delete there",
	copystore.NoRoom:           "there is no room left at the other place",
	copystore.HostKeyChanged:   "the other server shows another key than the one you accepted. Somebody could stand in between",
	copystore.StorageFailed:    "the other side reported a fault of its own",
	copystore.NotThere:         "the file is not there",
	backupwork.CopyBackup:      "the backup on this server cannot be read",
	backupwork.CopyAhead:       "the date of the backup lies in the future. Look at the clock of this server",
	backupwork.CopyInterrupted: "the server or the service was stopped meanwhile",
	backupwork.CopyAllowed:     copies.AllowedFile + " has a line that is no address and no network",
}

func placeName(p copystore.Place) string {
	name := p.Address
	if p.Kind == copystore.KindS3 {
		name = "the bucket " + p.Bucket + " at " + name
	}
	if p.Folder != "" {
		name += ", folder " + p.Folder
	}
	return name
}

// stopService stops a unit, and says whether it ran.
func stopService(ctx context.Context, unit string) (bool, error) {
	var exit *exec.ExitError
	err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unit).Run()
	if errors.As(err, &exit) || errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, exec.CommandContext(ctx, "systemctl", "stop", unit).Run()
}
