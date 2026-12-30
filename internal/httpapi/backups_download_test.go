package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

type ticketBody struct {
	Ticket    string `json:"ticket"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
}

func (f *backupsFixture) askDownload(id string) *httptest.ResponseRecorder {
	return f.post("/"+id+"/download", `"file_password":"`+filePassword+`"`)
}

func (f *backupsFixture) ticket(id string) ticketBody {
	f.Helper()
	rec := f.askDownload(id)
	var body ticketBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.Ticket == "" {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store, max-age=0" {
		f.Fatalf("Cache-Control = %q", got)
	}
	return body
}

func openBackupFile(t *testing.T, raw []byte) (*backupfile.Reader, string) {
	t.Helper()
	reader, err := backupfile.Open(bytes.NewReader(raw), int64(len(raw)), filePassword)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := reader.Extract(t.Context(), root, nil); err != nil {
		t.Fatal(err)
	}
	return reader, dir
}

func TestADownloadHoldsTheWholeBackup(t *testing.T) {
	f := newBackupsFixture(t)
	at := daysAgo(1)
	dir := f.add(testSet{id: setA, at: at, databases: map[string]string{"storefront": strings.Repeat("rows ", 40000), "shop_old": "bad"}, failed: []string{"shop_old"}})
	size := *f.item(setA).FileBytes
	ticket := f.ticket(setA)
	name := "redgres-db1-" + at.Format(time.DateOnly) + ".age"
	if ticket.SizeBytes != size || ticket.Name != name {
		t.Fatalf("%+v, want %d", ticket, size)
	}
	rec := f.call(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, "")
	head := rec.Header()
	if rec.Code != http.StatusOK || int64(rec.Body.Len()) != size || head.Get("Content-Type") != "application/octet-stream" ||
		head.Get("Content-Disposition") != `attachment; filename="`+name+`"` || !strings.Contains(head.Get("Cache-Control"), "no-store") || !strings.Contains(head.Get("Cache-Control"), "no-transform") {
		t.Fatalf("%d, %d bytes of %d, %v", rec.Code, rec.Body.Len(), size, head)
	}

	reader, out := openBackupFile(t, rec.Body.Bytes())
	contents := reader.Contents()
	var names []string
	for _, file := range contents.Files {
		names = append(names, file.Name)
	}
	if want := []string{"inventory.json", "postgres-0001.dump", "postgres-0002.dump", "redis.rdb", "redis-users.acl", "redgres.sqlite", "vault-key", "README.txt"}; !slices.Equal(names, want) {
		t.Fatalf("files = %v", names)
	}
	if contents.Backup != setA || !contents.MadeAt.Equal(at) || contents.Tested != testFailed || contents.Files[1].Database != "shop_old" || contents.Files[1].Verified || !contents.Files[2].Verified {
		t.Fatalf("%+v", contents)
	}
	for _, same := range []string{"inventory.json", "postgres-0002.dump", "redis.rdb"} {
		want, _ := os.ReadFile(filepath.Join(dir, same))
		if got, err := os.ReadFile(filepath.Join(out, same)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs: %v", same, err)
		}
	}
	// With the line end: the fingerprint and older readers go by the exact bytes.
	if key, err := os.ReadFile(filepath.Join(out, backupwork.VaultKeyName)); err != nil || string(key) != "the key of the vault\n" {
		t.Errorf("vault key = %q %v", key, err)
	}

	if done := f.list().Downloaded; done == nil || done.BackupID != setA || time.Since(done.At) > time.Minute {
		t.Errorf("downloaded = %+v", done)
	}
	meta := `"backup":"` + setA + `"`
	target := "[" + at.Format(time.RFC3339) + "]"
	if got := f.audited(); len(got) != 2 || got[0] != "admin backup.download "+target+" started {"+meta+"}" || !strings.HasPrefix(got[1], "admin backup.download "+target+" success {"+meta) {
		t.Errorf("audit = %q", got)
	}
	f.noSecrets(filePassword, ownerPassword, "the key of the vault", ticket.Ticket)

	// A browser asks again when it lists the download as failed.
	again := f.call(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, "")
	f.refused(again, http.StatusNotFound, CodeNotFound, "")
}

func TestADownloadIsRefused(t *testing.T) {
	f := newBackupsFixture(t)
	dir := f.add(testSet{id: setA, at: daysAgo(1)})
	f.add(testSet{id: setC, at: daysAgo(9), old: true})
	for _, password := range []string{"", "too short", strings.Repeat("x", 129), " a password for the file", "ein Passwort für die Datei"} {
		got := f.refused(f.post("/"+setA+"/download", `"file_password":"`+password+`"`), http.StatusBadRequest, CodeValidationError, "")
		if got.Fields["file_password"] != "invalid" {
			t.Errorf("%q: %+v", password, got)
		}
	}
	f.refused(f.askDownload(setD), http.StatusNotFound, CodeNotFound, "")
	f.refused(f.askDownload(setC), http.StatusConflict, CodeConflict, oldBackup)
	f.refused(f.call(http.MethodPost, backupsPath+"/"+setA+"/download", `{"file_password":"`+filePassword+`","owner_password":"no"}`), http.StatusForbidden, CodeReauthRequired, "")

	// The first address of a server, port 8989, is plain HTTP.
	open := f.request(http.MethodPost, backupsPath+"/"+setA+"/download", `{"file_password":"`+filePassword+`","owner_password":"`+ownerPassword+`"}`)
	open.Host, open.RemoteAddr = "203.0.113.5:8989", "198.51.100.7:4711"
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, open)
	f.refused(rec, http.StatusForbidden, CodeForbidden, "not_encrypted")
	ticket := f.ticket(setA)
	fetch := f.request(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, "")
	fetch.Host = "203.0.113.5:8989"
	rec = httptest.NewRecorder()
	f.h.ServeHTTP(rec, fetch)
	f.refused(rec, http.StatusForbidden, CodeForbidden, "not_encrypted")

	f.write(filepath.Join(dir, "redis.rdb"), "another size than in the manifest")
	f.refused(f.askDownload(setA), http.StatusServiceUnavailable, CodeDependencyUnavailable, "")
	if err := os.Remove(f.srv.cfg.LegacyVaultSecretFile); err != nil {
		t.Fatal(err)
	}
	if size := f.item(setA).FileBytes; size != nil {
		t.Errorf("without the key of the vault there is no file: %d", *size)
	}
	f.noSecrets(filePassword, ownerPassword)
}

func TestATicketBelongsToItsSessionAndTheNewestWins(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1)})
	first, second := f.ticket(setA), f.ticket(setA)
	f.refused(f.call(http.MethodGet, backupsPath+"/download/"+first.Ticket, ""), http.StatusNotFound, CodeNotFound, "")
	mine := f.cookie
	f.cookie, f.csrf = login(t, f.h) // ends the session before
	f.refused(f.call(http.MethodGet, backupsPath+"/download/"+second.Ticket, ""), http.StatusNotFound, CodeNotFound, "")
	f.refused(f.call(http.MethodGet, backupsPath+"/download/"+second.Ticket, ""), http.StatusNotFound, CodeNotFound, "")
	if mine == f.cookie {
		t.Fatal("the same session")
	}
	// What was not fetched is closed after a minute.
	f.ticket(setA)
	f.srv.backups.download.ready.expiry.Reset(0)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		f.srv.backups.download.mu.Lock()
		over := f.srv.backups.download.ready == nil
		f.srv.backups.download.mu.Unlock()
		if over {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the ticket does not end")
		}
	}
}

// serverLimit leaves room for a processor that has a lot to do.
const serverLimit = 1500 * time.Millisecond

// realServer listens as the service does, with short limits that a download has to
// outlive. The two that it does not have to are long: a test that has to wait for the
// processor would lose its connection before it asked, or with the answer on the way.
// HTTP/2 is what a browser speaks to a proxy in front.
func (f *backupsFixture) realServer(http2 bool) (*httptest.Server, *http.Client) {
	f.Helper()
	server := httptest.NewUnstartedServer(f.h)
	server.Config.ReadTimeout, server.Config.WriteTimeout = serverLimit, serverLimit
	server.Config.ReadHeaderTimeout, server.Config.IdleTimeout = time.Minute, time.Minute
	if http2 {
		server.EnableHTTP2 = true
		server.StartTLS()
	} else {
		server.Start()
	}
	f.Cleanup(server.Close)
	return server, server.Client()
}

func (f *backupsFixture) fetch(server *httptest.Server, client *http.Client, ticket string) *http.Response {
	f.Helper()
	req, err := http.NewRequestWithContext(f.Context(), http.MethodGet, server.URL+backupsPath+"/download/"+ticket, nil)
	if err != nil {
		f.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: f.cookie})
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := client.Do(req)
	if err != nil {
		f.Fatal(err)
	}
	return res
}

func (f *backupsFixture) waitForDownloads(want ...string) {
	f.Helper()
	var got []string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		got = nil
		for _, event := range f.audited() {
			got = append(got, regexp.MustCompile(`started|success|failure|no_answer`).FindString(event))
		}
		if slices.Equal(got, want) {
			return
		}
	}
	f.Fatalf("audit = %q, want %q", got, want)
}

func bothVersions(t *testing.T, test func(t *testing.T, http2 bool)) {
	t.Run("HTTP/1.1", func(t *testing.T) { test(t, false) })
	t.Run("HTTP/2", func(t *testing.T) { test(t, true) })
}

// noise is a dump that is bigger than all buffers on the way together.
func noise(megabytes int) string { return strings.Repeat("0123456789abcdef", megabytes<<16) }

func TestADownloadOverARealConnection(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(12)}})
		server, client := f.realServer(http2)
		ticket := f.ticket(setA)
		res := f.fetch(server, client, ticket.Ticket)
		defer res.Body.Close()
		if res.ProtoAtLeast(2, 0) != http2 || res.ContentLength != ticket.SizeBytes || res.Header.Get("Content-Encoding") != "" {
			t.Fatalf("%s, %d bytes, %v", res.Proto, res.ContentLength, res.Header)
		}
		// Slower than the limit of the server for any other answer.
		var got bytes.Buffer
		for range 5 {
			if _, err := io.CopyN(&got, res.Body, 1<<20); err != nil {
				t.Fatal(err)
			}
			time.Sleep(serverLimit / 4)
		}
		if _, err := io.Copy(&got, res.Body); err != nil || int64(got.Len()) != ticket.SizeBytes {
			t.Fatalf("%d of %d bytes, %v", got.Len(), ticket.SizeBytes, err)
		}
		if reader, _ := openBackupFile(t, got.Bytes()); reader.Contents().Backup != setA {
			t.Fatal("another backup")
		}
		f.waitForDownloads("started", "success")
	})
}

func TestADamagedBackupNeverEndsCleanly(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		dir := f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(4)}})
		// The same size, but not what the manifest says.
		f.write(filepath.Join(dir, "postgres-0001.dump"), strings.Replace(noise(4), "0", "1", 1))
		server, client := f.realServer(http2)
		res := f.fetch(server, client, f.ticket(setA).Ticket)
		defer res.Body.Close()
		n, err := io.Copy(io.Discard, res.Body)
		if err == nil || n >= res.ContentLength || n == 0 {
			t.Fatalf("%d of %d bytes and no error: %v", n, res.ContentLength, err)
		}
		f.waitForDownloads("started", "failure")
		if f.list().Downloaded != nil {
			t.Fatal("it counts as downloaded")
		}
		if strings.Contains(f.log.String(), `"msg":"panic"`) {
			t.Fatalf("logged as a panic: %s", f.log.String())
		}
	})
}

// The browser believes the length in front, and so must the page.
func TestADownloadOfAnotherLengthIsNoCopy(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		// Not small: where a broken connection takes away what was not read yet, there
		// would sometimes be no answer to look at.
		f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(4)}})
		server, client := f.realServer(http2)
		ticket := f.ticket(setA)
		f.srv.backups.download.ready.size++
		res := f.fetch(server, client, ticket.Ticket)
		defer res.Body.Close()
		if n, err := io.Copy(io.Discard, res.Body); err == nil {
			t.Fatalf("%d bytes and a clean end", n)
		}
		f.waitForDownloads("started", "failure")
		if f.list().Downloaded != nil {
			t.Fatal("it counts as downloaded")
		}
	})
}

func TestABrowserThatLeavesFreesTheDownload(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(24)}})
		server, client := f.realServer(http2)
		res := f.fetch(server, client, f.ticket(setA).Ticket)
		if _, err := io.CopyN(io.Discard, res.Body, 1<<20); err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		f.waitForDownloads("started", "failure")
		res = f.fetch(server, client, f.ticket(setA).Ticket)
		defer res.Body.Close()
		if n, err := io.Copy(io.Discard, res.Body); err != nil || n != res.ContentLength {
			t.Fatalf("the next one: %d bytes, %v", n, err)
		}
		f.waitForDownloads("started", "failure", "started", "success")
	})
}

// leaver is a browser that closes the connection as soon as it has the last byte.
type leaver struct {
	*httptest.ResponseRecorder
	left  int64
	leave func()
}

func (l *leaver) Write(p []byte) (int, error) {
	n, err := l.ResponseRecorder.Write(p)
	if l.left -= int64(n); l.left == 0 {
		l.leave()
	}
	return n, err
}

func TestABrowserThatLeavesWithTheWholeFileHasIt(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(12)}})
	ticket := f.ticket(setA)
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	rec := &leaver{httptest.NewRecorder(), ticket.SizeBytes, leave}
	f.h.ServeHTTP(rec, f.request(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, "").WithContext(ctx))
	if ctx.Err() == nil || int64(rec.Body.Len()) != ticket.SizeBytes {
		t.Fatalf("%d of %d bytes, %v", rec.Body.Len(), ticket.SizeBytes, ctx.Err())
	}
	f.waitForDownloads("started", "success")
	if f.list().Downloaded == nil {
		t.Fatal("the page does not know that the owner has the file")
	}
}

func TestALineThatStandsStillEndsTheDownload(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		f.srv.backups.download.wait = 8 * time.Second // the key from the password takes a part of it, seconds with the race detector
		f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(24)}})
		server, client := f.realServer(http2)
		stuck := f.fetch(server, client, f.ticket(setA).Ticket)
		defer stuck.Body.Close()
		if _, err := io.CopyN(io.Discard, stuck.Body, 1000); err != nil {
			t.Fatal(err)
		}
		f.waitForDownloads("started", "failure") // and it reads nothing more
		if _, err := io.Copy(io.Discard, stuck.Body); err == nil {
			t.Fatal("it ended cleanly")
		}
	})
}

func TestANewTicketEndsADownloadThatStandsStill(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(24)}})
		server, client := f.realServer(http2)
		stuck := f.fetch(server, client, f.ticket(setA).Ticket)
		defer stuck.Body.Close()
		if _, err := io.CopyN(io.Discard, stuck.Body, 1000); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond) // the buffers on the way are full, and it reads nothing more
		// It is refused after slotWait when the older one has not let go.
		res := f.fetch(server, client, f.ticket(setA).Ticket)
		defer res.Body.Close()
		if n, err := io.Copy(io.Discard, res.Body); err != nil || n != res.ContentLength || res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d bytes, %v", res.Status, n, err)
		}
		if _, err := io.Copy(io.Discard, stuck.Body); err == nil {
			t.Fatal("the older one ended cleanly")
		}
		f.waitForDownloads("started", "failure", "started", "success")
	})
}

func TestADownloadEndsWithTheOwnerWhoAskedForIt(t *testing.T) {
	const next = "another-owner-secret-42"
	for what, test := range map[string]struct {
		do   func(f *backupsFixture)
		ends bool
	}{
		"sign out": {func(f *backupsFixture) {
			if rec := f.call(http.MethodPost, "/api/v1/auth/logout", ""); rec.Code != http.StatusOK {
				f.Fatal(rec.Body)
			}
		}, true},
		"another password": {func(f *backupsFixture) {
			rec := f.call(http.MethodPost, "/api/v1/auth/password", `{"current_password":"`+ownerPassword+`","new_password":"`+next+`"}`)
			if rec.Code != http.StatusOK {
				f.Fatal(rec.Body)
			}
		}, true},
		"another password from root": {func(f *backupsFixture) {
			if _, err := auth.CreateOrReplaceOwner(f.srv.db, "", next, true); err != nil {
				f.Fatal(err)
			}
		}, true},
		"another name from root": {func(f *backupsFixture) {
			if _, err := auth.CreateOrReplaceOwner(f.srv.db, "somebody", next, true); err != nil {
				f.Fatal(err)
			}
		}, true},
		// A big file takes longer than a session, and the owner may look from his phone.
		"the end of the session": {func(f *backupsFixture) {
			execSQL(f.T, f.srv, `UPDATE sessions SET idle_expires_at = '2020-01-01T00:00:00Z', absolute_expires_at = '2020-01-01T00:00:00Z'`)
			if rec := f.call(http.MethodGet, backupsPath, ""); rec.Code != http.StatusUnauthorized {
				f.Fatal(rec.Body)
			}
		}, false},
		"another sign-in": {func(f *backupsFixture) { login(f.T, f.h) }, false},
	} {
		t.Run(what, func(t *testing.T) {
			f := newBackupsFixture(t)
			f.srv.backups.download.look = 10 * time.Millisecond
			f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(24)}})
			server, client := f.realServer(false)
			res := f.fetch(server, client, f.ticket(setA).Ticket)
			defer res.Body.Close()
			if _, err := io.CopyN(io.Discard, res.Body, 1<<20); err != nil {
				t.Fatal(err)
			}
			test.do(f)
			if test.ends {
				f.waitForDownloads("started", "failure") // while nobody reads on, so that the end cannot come first
			} else {
				time.Sleep(100 * time.Millisecond) // it looks again and again
			}
			_, err := io.Copy(io.Discard, res.Body)
			if (err != nil) != test.ends {
				t.Fatalf("the download: %v", err)
			}
			f.waitForDownloads("started", map[bool]string{true: "failure", false: "success"}[test.ends])
			f.noSecrets(ownerPassword, next, filePassword)
		})
	}
}

func TestTheServiceEndsDownloadsWhenItGoes(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": noise(24)}})
	stop := f.watch()
	server, client := f.realServer(false)
	res := f.fetch(server, client, f.ticket(setA).Ticket)
	defer res.Body.Close()
	stop()
	if _, err := io.Copy(io.Discard, res.Body); err == nil {
		t.Fatal("it ended cleanly")
	}
	f.waitForDownloads("started", "failure")

	// One that was cut off with the service has no end. The next start says so once.
	if _, err := f.srv.db.Exec(`DELETE FROM audit_events WHERE outcome = 'failure'`); err != nil {
		t.Fatal(err)
	}
	f.watch()()
	f.watch()()
	f.waitForDownloads("started", "no_answer")
}

func TestABackupThatGoesDuringTheDownloadIsStillSent(t *testing.T) {
	f := newBackupsFixture(t)
	if filepath.Separator == '\\' {
		t.Skip("Windows keeps the names of open files")
	}
	dir := f.add(testSet{id: setA, at: daysAgo(1)})
	ticket := f.ticket(setA)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if rec := f.call(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, ""); int64(rec.Body.Len()) != ticket.SizeBytes {
		t.Fatalf("%d %d", rec.Code, rec.Body.Len())
	}
}

func TestTheRecovererLetsAnAnswerBreakOff(t *testing.T) {
	srv, _ := testServer(t, nil)
	handler := srv.recoverer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("half"))
		panic(http.ErrAbortHandler)
	}))
	server := httptest.NewServer(handler)
	defer server.Close()
	res, err := http.Get(server.URL)
	if err != nil {
		var broken *net.OpError
		if errors.As(err, &broken) || errors.Is(err, io.EOF) {
			return
		}
		t.Fatal(err)
	}
	defer res.Body.Close()
	if raw, err := io.ReadAll(res.Body); err == nil || strings.Contains(string(raw), "error") {
		t.Fatalf("%q %v", raw, err)
	}
}

// A copy that the owner has downloaded counts as the one outside this server.
func TestADownloadedBackupLetsTheOwnerDeleteADatabase(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.cfg.FeaturePostgresDrop = true
	f.cat.Rows = append(f.cat.Rows, postgresadmin.CatalogRow{Name: "from_a_shell", Owner: "app_shell", AllowConn: true})
	dir := f.add(testSet{id: setA, at: time.Now().Add(-2 * time.Hour), databases: map[string]string{"from_a_shell": "in the backup", "storefront": "in the file too"},
		change: func(in *backupwork.Inventory) { in.Databases = in.Databases[1:] }})
	current := func(change func(*backup.Manifest)) {
		t.Helper()
		manifest, err := backup.ParseManifest(dir, setManifest)
		if err != nil {
			t.Fatal(err)
		}
		for i := range manifest.Artifacts {
			manifest.Artifacts[i].Path = setsFolder + "/" + setA + "/" + manifest.Artifacts[i].Path
		}
		if change != nil {
			change(&manifest)
		}
		f.say(filepath.Join(f.catalog, "current.json"), manifest)
	}
	drop := func(more string) *httptest.ResponseRecorder {
		return f.call(http.MethodDelete, "/api/v1/postgres/databases/storefront", `{"database_confirmation":"storefront",`+more+`"owner_password":"`+ownerPassword+`"}`)
	}
	current(nil)
	got := f.refused(drop(`"have_file":true,`), http.StatusForbidden, CodeForbidden, "not_downloaded")
	if got.Fields["backup_id"] != setA || !strings.Contains(got.Message, "page Backup and restore") {
		t.Fatalf("%+v", got)
	}
	// Half a file is not a copy.
	ticket := f.ticket(setA)
	f.srv.backups.download.stop()
	f.refused(f.call(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, ""), http.StatusNotFound, CodeNotFound, "")
	f.refused(drop(`"have_file":true,`), http.StatusForbidden, CodeForbidden, "not_downloaded")

	if rec := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(setA).Ticket, ""); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	f.refused(drop(""), http.StatusForbidden, CodeForbidden, "confirm_file")
	f.refused(drop(`"have_file":false,`), http.StatusForbidden, CodeForbidden, "confirm_file")
	f.refused(drop(`"backup_confirmed":true,`), http.StatusBadRequest, CodeValidationError, "")
	other := f.call(http.MethodDelete, "/api/v1/postgres/databases/from_a_shell", `{"database_confirmation":"from_a_shell","have_file":true,"owner_password":"`+ownerPassword+`"}`)
	f.refused(other, http.StatusForbidden, CodeForbidden, "not_downloaded") // it is not in the file

	// All other conditions hold as before.
	unverified := func(m *backup.Manifest) {
		for i := range m.Artifacts {
			if m.Artifacts[i].Name == "storefront" {
				m.Artifacts[i].Kind = backup.ArtifactKindPostgresUnverified
			}
		}
	}
	current(unverified) // it is in the file as well, but nobody knows whether it can be restored
	if got := errorOf(t, drop(`"have_file":true,`)); got.Message != "Backup has no matching PostgreSQL artifact." {
		t.Errorf("%+v", got)
	}
	for want, change := range map[string]func(*backup.Manifest){
		"Backup is older than 24 hours.":              func(m *backup.Manifest) { m.CompletedAt = daysAgo(2) },
		"Restore evidence is missing or stale.":       func(m *backup.Manifest) { m.Restore.Outcome = backup.RestoreOutcomeFailed },
		"Backup has no matching PostgreSQL artifact.": func(m *backup.Manifest) { m.Artifacts = m.Artifacts[2:] },
	} {
		current(change)
		if got := errorOf(t, drop(`"have_file":true,`)); got.Message != want {
			t.Errorf("%+v, want %s", got, want)
		}
	}
	current(func(m *backup.Manifest) {
		m.BackupSetID, m.Restore.BackupSetID = setB, setB
	})
	f.refused(drop(`"have_file":true,`), http.StatusForbidden, CodeForbidden, "no_download") // it is not in the list
	f.add(testSet{id: setB, at: time.Now().Add(-time.Hour), old: true, databases: map[string]string{"storefront": "before 1.4.0"}})
	if got := f.refused(drop(""), http.StatusForbidden, CodeForbidden, "no_download"); !strings.Contains(got.Message, "Make a new one") {
		t.Errorf("%+v", got)
	}
	if f.cat.DropCalls != 0 {
		t.Fatal("dropped")
	}
	current(nil)
	if rec := drop(`"have_file":true,`); rec.Code != http.StatusOK || f.cat.DropCalls != 1 {
		t.Fatalf("%d %s, %d drops", rec.Code, rec.Body, f.cat.DropCalls)
	}
}

// A key can delete a database when it may, but only the owner knows what is on their
// computer.
func TestAKeyCannotSayThatSomebodyHasTheFile(t *testing.T) {
	f := newKeyFixture(t)
	f.srv.cfg.FeaturePostgresDrop = true
	key := f.key("script", "postgres.destructive")
	drop := func(more string) *httptest.ResponseRecorder {
		return f.send(keyRequest(http.MethodDelete, "/api/v1/postgres/databases/project_a", key, `{"database_confirmation":"project_a"`+more+`}`))
	}
	got := f.expect(drop(`,"have_file":true`), http.StatusBadRequest, CodeValidationError)
	if got.Fields["have_file"] != "not_with_key" {
		t.Fatalf("%+v", got)
	}
	f.expect(drop(`,"have_file":false`), http.StatusServiceUnavailable, CodeDependencyUnavailable) // it has no backup

	// It is not told to do what it may not do.
	f = &keyFixture{T: t, srv: dropServer(t, dropCatalog(), true)}
	seedOwner(t, f.srv)
	f.h, key = f.srv.Handler(), f.key("script", "postgres.destructive")
	manifest := allowDropManifest(dropGateSystemID, "project_a")
	manifest.OffHost = backup.OffHost{}
	f.srv.cfg.BackupCatalogDir = writeDropCurrentJSON(t, manifest)
	if got := f.expect(drop(""), http.StatusForbidden, CodeForbidden); got.Message != postgresDropByKey || got.Fields["reason"] != "no_download" {
		t.Fatalf("%+v", got)
	}
}

func TestDownloadNamesAreHarmless(t *testing.T) {
	at := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)
	for server, want := range map[string]string{
		"DB1.example.com":       "db1",
		"":                      "server",
		`a"b/../c`:              "a-b",
		"--":                    "server",
		strings.Repeat("x", 90): strings.Repeat("x", 40),
	} {
		if got := downloadName(&storedBackup{server: server, madeAt: at}); got != "redgres-"+want+"-2026-12-25.age" {
			t.Errorf("%q: %s", server, got)
		}
	}
}
