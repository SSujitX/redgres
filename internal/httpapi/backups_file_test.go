package httpapi

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/SSujitX/redgres/internal/backupwork"
)

const (
	filePath = backupsPath + "/file"
	fileName = "redgres-db1-2026-12-24.age"
)

type beganBody struct {
	ID            string `json:"id"`
	ReceivedBytes int64  `json:"received_bytes"`
	PieceBytes    int64  `json:"piece_bytes"`
	Key           string `json:"key"` // of the first page, and the three below
	Name          string `json:"name"`
	SizeBytes     int64  `json:"size_bytes"`
	Begins        []byte `json:"begins"`
}

func (f *backupsFixture) beginRequest(name string, size int64) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"name": name, "size_bytes": size})
	return f.call(http.MethodPost, filePath, string(body))
}

func (f *backupsFixture) begin(name string, size int64) beganBody {
	f.Helper()
	rec := f.beginRequest(name, size)
	var body beganBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || !backupwork.ValidID(body.ID) || body.PieceBytes != 8<<20 {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return body
}

func (f *backupsFixture) piece(id string, offset int64, data string) *httptest.ResponseRecorder {
	return f.call(http.MethodPut, fmt.Sprintf("%s/%s?offset=%d", filePath, id, offset), data)
}

// arrived sends a whole file.
func (f *backupsFixture) arrived(name string, data []byte) (id string) {
	f.Helper()
	id = f.begin(name, int64(len(data))).ID
	offset := 0
	for piece := range slices.Chunk(data, backupwork.PieceBytes) {
		if rec := f.piece(id, int64(offset), string(piece)); rec.Code != http.StatusOK {
			f.Fatalf("%d %s", rec.Code, rec.Body)
		}
		offset += len(piece)
	}
	return id
}

func (f *backupsFixture) open(id, password string) *httptest.ResponseRecorder {
	return f.post("/file/"+id+"/open", `"file_password":"`+password+`"`)
}

// opened starts it and waits for its end. nil means that the file is open.
func (f *backupsFixture) opened(id string) *incomingBody {
	f.Helper()
	if rec := f.open(id, filePassword); rec.Code != http.StatusAccepted {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return f.openingEnds()
}

func (f *backupsFixture) openingEnds() *incomingBody {
	f.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if file := f.list().File; file == nil || file.State != fileOpening {
			return file
		}
	}
	f.Fatal("the opening does not end")
	return nil
}

func (f *backupsFixture) folder(path string) (names []string) {
	f.Helper()
	entries, err := os.ReadDir(path)
	if err != nil && !os.IsNotExist(err) {
		f.Fatal(err)
	}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// restart is the service that begins again: nothing in memory is left.
func (f *backupsFixture) restart() {
	before := f.srv.backups
	f.srv.backups = newBackups()
	f.srv.backups.host, f.srv.backups.times = before.host, before.times
}

// downloaded is a real file of a backup that the server no longer has.
func (f *backupsFixture) downloaded(set testSet) []byte {
	f.Helper()
	dir := f.add(set)
	rec := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(set.id).Ticket, "")
	if rec.Code != http.StatusOK {
		f.Fatal(rec.Body)
	}
	if err := os.RemoveAll(dir); err != nil {
		f.Fatal(err)
	}
	return rec.Body.Bytes()
}

// lockedFile makes a file as somebody else could, from pairs of name and content.
func lockedFile(t *testing.T, contents any, files ...string) []byte {
	t.Helper()
	recipient, err := age.NewScryptRecipient(filePassword)
	if err != nil {
		t.Fatal(err)
	}
	recipient.SetWorkFactor(10)
	var out bytes.Buffer
	locked, err := age.Encrypt(&out, recipient)
	if err != nil {
		t.Fatal(err)
	}
	head, err := json.Marshal(contents)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewWriter(locked)
	for one := range slices.Chunk(append([]string{backupwork.ContentsName, string(head)}, files...), 2) {
		name, data := one[0], one[1]
		if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(data)), Mode: 0o600, ModTime: time.Unix(1, 0), Format: tar.FormatGNU}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(archive, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := locked.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestAFileFromAnotherServerBecomesABackup(t *testing.T) {
	f := newBackupsFixture(t)
	at := daysAgo(40)
	file := f.downloaded(testSet{id: setA, at: at, databases: map[string]string{"storefront": strings.Repeat("rows ", 30000), "shop_old": "bad"}, failed: []string{"shop_old"}})
	size := int64(len(file))
	began := f.begin(fileName, size)
	if began.ReceivedBytes != 0 {
		t.Fatalf("%+v", began)
	}
	for at := int64(0); at < size; at += 40000 {
		part := file[at:min(at+40000, size)]
		if rec := f.piece(began.ID, at, string(part)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"received_bytes":%d`, at+int64(len(part)))) {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		// The browser and the service can both begin again in between.
		f.restart()
		if again := f.begin(fileName, size); again.ID != began.ID || again.ReceivedBytes != at+int64(len(part)) {
			t.Fatalf("%+v", again)
		}
	}
	want := incomingBody{ID: began.ID, Name: fileName, SizeBytes: size, ReceivedBytes: size, State: fileComplete}
	if got := f.list().File; got == nil || *got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}

	// A wrong password says nothing about the file.
	if rec := f.open(began.ID, "another password for it"); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := f.openingEnds(); got == nil || got.State != fileFailed || got.Failed != failedPassword || got.ReceivedBytes != size {
		t.Fatalf("%+v", got)
	}
	if again := f.begin(fileName, size); again.ID != began.ID || again.ReceivedBytes != size {
		t.Fatalf("it has to be sent again: %+v", again)
	}
	if got := f.opened(began.ID); got != nil {
		t.Fatalf("%+v", got)
	}

	item := f.item(setA)
	if item.By != backupwork.ByFile || !item.MadeAt.Equal(at) || item.Server != "DB1.example.com" || item.Test != testFailed || item.FileBytes != nil ||
		item.Until == nil || time.Until(*item.Until) < backupwork.OpenedLife-time.Minute || time.Until(*item.Until) > backupwork.OpenedLife || len(item.Databases) != 2 {
		t.Fatalf("%+v", item)
	}
	if names := f.folder(f.srv.backups.host.incoming); len(names) != 0 {
		t.Fatalf("the locked file is still there: %v", names)
	}
	if names := f.folder(f.srv.backups.host.opened); !slices.Equal(names, []string{setA}) {
		t.Fatalf("opened = %v", names)
	}
	if dump, err := os.ReadFile(filepath.Join(f.srv.backups.host.opened, setA, "postgres-0002.dump")); err != nil || string(dump) != strings.Repeat("rows ", 30000) {
		t.Fatalf("%d bytes, %v", len(dump), err)
	}
	f.refused(f.askDownload(setA), http.StatusConflict, CodeConflict, "from_file")
	open := "admin backup.file.open [" + fileName + "] "
	if got := f.audited()[2:]; !slices.Equal(got, []string{"admin backup.file.send [" + fileName + "] started {}", open + "started {}", open + `failure {"failed":"wrong_password"}`, open + "started {}", open + `success {"backup":"` + setA + `"}`}) {
		t.Fatalf("audit = %q", got)
	}
	f.noSecrets(filePassword, ownerPassword, "another password for it")
	// A key of the server that made it belongs to nobody here.
	f.noSecrets("the key of the vault")
}

func TestOnlyThePieceThatFitsIsTaken(t *testing.T) {
	f := newBackupsFixture(t)
	id := f.begin(fileName, 10).ID
	if rec := f.piece(id, 0, "0123"); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	for what, one := range map[string]struct {
		offset int64
		data   string
	}{"the same again": {0, "0123"}, "one too early": {3, "3456"}, "a hole": {5, "56"}, "more than the file": {4, "4567890"}, "nothing": {4, ""}} {
		got := errorOf(t, f.piece(id, one.offset, one.data))
		if got.Code != CodeConflict || got.Fields["received_bytes"] != "4" {
			t.Errorf("%s: %+v", what, got)
		}
	}
	for _, offset := range []string{"", "-1", "4x", "99999999999999999999"} {
		f.refused(f.call(http.MethodPut, filePath+"/"+id+"?offset="+url.QueryEscape(offset), "4567"), http.StatusBadRequest, CodeValidationError, "")
	}
	f.refused(f.piece(setA, 4, "4567"), http.StatusNotFound, CodeNotFound, "")
	got := errorOf(t, f.open(id, filePassword))
	if got.Code != CodeConflict || got.Fields["received_bytes"] != "4" {
		t.Errorf("half a file: %+v", got)
	}
	if rec := f.piece(id, 4, "456789"); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if data, err := os.ReadFile(f.srv.incomingPath(id, endingFile)); err != nil || string(data) != "0123456789" {
		t.Fatalf("%q %v", data, err)
	}
	if got := errorOf(t, f.piece(id, 10, "x")); got.Code != CodeConflict {
		t.Errorf("after the end: %+v", got)
	}

	// Another file takes the place of this one.
	next := f.begin("other.age", 10)
	if next.ID == id || next.ReceivedBytes != 0 || !slices.Equal(f.folder(f.srv.backups.host.incoming), []string{next.ID + endingNote}) {
		t.Fatalf("%+v %v", next, f.folder(f.srv.backups.host.incoming))
	}
	f.refused(f.piece(id, 0, "0123"), http.StatusNotFound, CodeNotFound, "")
	f.refused(f.call(http.MethodDelete, filePath+"/"+id, "{}"), http.StatusNotFound, CodeNotFound, "")
	if rec := f.call(http.MethodDelete, filePath+"/"+next.ID, "{}"); rec.Code != http.StatusOK || f.list().File != nil || len(f.folder(f.srv.backups.host.incoming)) != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestANameOfAFileIsOnlyShown(t *testing.T) {
	f := newBackupsFixture(t)
	for name, size := range map[string]int64{"": 5, "a\nb": 5, strings.Repeat("x", 256): 5, "a.age": 0, "b.age": -5, "c.age": maxFileBytes + 1} {
		f.refused(f.beginRequest(name, size), http.StatusBadRequest, CodeValidationError, "")
	}
	if names := f.folder(f.srv.backups.host.incoming); len(names) != 0 {
		t.Fatal(names)
	}
	id := f.begin("../../etc/passwd", 5).ID
	if names := f.folder(f.srv.backups.host.incoming); !slices.Equal(names, []string{id + endingNote}) {
		t.Fatal(names)
	}
}

func TestAPieceMayBeBiggerThanOtherBodies(t *testing.T) {
	f := newBackupsFixture(t)
	piece := strings.Repeat("x", backupwork.PieceBytes)
	id := f.begin(fileName, 2*backupwork.PieceBytes).ID
	got := f.refused(f.piece(id, 0, piece+"x"), http.StatusRequestEntityTooLarge, CodeValidationError, "")
	if got.Fields["piece_bytes"] != strconv.Itoa(backupwork.PieceBytes) || f.list().File.ReceivedBytes != 0 {
		t.Fatalf("%+v", got)
	}
	// One that says so itself is not read at all.
	big := f.request(http.MethodPut, filePath+"/"+id+"?offset=0", "")
	big.Body, big.ContentLength = io.NopCloser(unread{t}), backupwork.PieceBytes+1
	answer := httptest.NewRecorder()
	f.h.ServeHTTP(answer, big)
	f.refused(answer, http.StatusRequestEntityTooLarge, CodeValidationError, "")
	// Without a length in front it is counted on the way.
	req := f.request(http.MethodPut, filePath+"/"+id+"?offset=0", "")
	req.Body, req.ContentLength = io.NopCloser(strings.NewReader(piece+"x")), -1
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	f.refused(rec, http.StatusRequestEntityTooLarge, CodeValidationError, "")
	if rec := f.piece(id, 0, piece); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if rec := f.call(http.MethodPost, filePath, `{"size_bytes":5,"name":"`+strings.Repeat("x", 70<<10)+`"}`); rec.Code < 400 || rec.Code >= 500 || !strings.Contains(rec.Body.String(), "large") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

type unread struct{ *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.Error("the body is read")
	return 0, io.EOF
}

// send speaks to a real server. The body comes as slowly as it is written.
func (f *backupsFixture) send(server *httptest.Server, client *http.Client, method, path string, length int64, body io.Reader) (*http.Response, error) {
	f.Helper()
	req, err := http.NewRequestWithContext(f.Context(), method, server.URL+path, body)
	if err != nil {
		f.Fatal(err)
	}
	req.ContentLength = length
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: f.cookie})
	req.Header.Set("X-CSRF-Token", f.csrf)
	req.Header.Set("Origin", "http://127.0.0.1:8790")
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if res != nil {
		f.Cleanup(func() { _ = res.Body.Close() })
	}
	return res, err
}

func slowly(parts ...string) io.Reader {
	in, out := io.Pipe()
	go func() {
		for i, part := range parts {
			if i > 0 {
				time.Sleep(serverLimit / 2)
			}
			if _, err := io.WriteString(out, part); err != nil {
				return
			}
		}
		_ = out.Close()
	}()
	return in
}

func TestASlowPieceArrivesAndOtherBodiesKeepTheirLimit(t *testing.T) {
	bothVersions(t, func(t *testing.T, http2 bool) {
		f := newBackupsFixture(t)
		id := f.begin(fileName, 8).ID
		server, client := f.realServer(http2) // ends other bodies after serverLimit
		res, err := f.send(server, client, http.MethodPut, filePath+"/"+id+"?offset=0", 8, slowly("01", "23", "45", "67"))
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%v %v", res, err)
		}
		body := `{"name":"b.age","size_bytes":5}`
		res, err = f.send(server, client, http.MethodPost, filePath, int64(len(body)), slowly(body[:4], body[4:8], body[8:12], body[12:]))
		if err == nil && res.StatusCode == http.StatusOK {
			t.Fatal("any body may be slow")
		}
		if got := f.list().File; got.ID != id || got.State != fileComplete {
			t.Fatalf("%+v", got)
		}
	})
}

func TestABrokenLineLeavesNoHalfPiece(t *testing.T) {
	f := newBackupsFixture(t)
	id := f.begin(fileName, 8).ID
	server, _ := f.realServer(false)
	line, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(line, "PUT %s/%s?offset=0 HTTP/1.1\r\nHost: %s\r\nOrigin: http://127.0.0.1:8790\r\nCookie: %s=%s\r\nX-CSRF-Token: %s\r\nContent-Length: 8\r\n\r\n0123",
		filePath, id, strings.TrimPrefix(server.URL, "http://"), sessionCookieName, f.cookie, f.csrf)
	time.Sleep(50 * time.Millisecond)
	_ = line.Close()
	for deadline := time.Now().Add(10 * time.Second); len(f.srv.backups.incoming.readers) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the reader is still there")
		}
	}
	if got := f.list().File; got.ReceivedBytes != 0 {
		t.Fatalf("%+v", got)
	}
	if rec := f.piece(id, 0, "01234567"); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
}

func TestTwoPiecesAtOnceDoNotMix(t *testing.T) {
	f := newBackupsFixture(t)
	const length = 300000
	id := f.begin(fileName, 3*length).ID
	for round := range 3 {
		var wg sync.WaitGroup
		codes := make([]int, maxPieceReaders)
		for i := range codes {
			wg.Go(func() {
				codes[i] = f.piece(id, int64(round*length), strings.Repeat(strconv.Itoa(i), length)).Code
			})
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{200, 409, 409, 409}) {
			t.Fatalf("round %d: %v", round, codes)
		}
	}
	data, err := os.ReadFile(f.srv.incomingPath(id, endingFile))
	if err != nil || len(data) != 3*length {
		t.Fatalf("%d bytes, %v", len(data), err)
	}
	for round := range 3 {
		if part := data[round*length : (round+1)*length]; strings.Trim(string(part), string(part[0])) != "" {
			t.Fatalf("piece %d is mixed", round)
		}
	}

	// Pieces that nobody waits for any more do not fill the memory.
	id = f.begin("other.age", 8).ID
	for range maxPieceReaders {
		f.srv.backups.incoming.readers <- struct{}{}
	}
	f.refused(f.piece(id, 0, "0123"), http.StatusConflict, CodeOperationInProgress, "")
	<-f.srv.backups.incoming.readers
	if rec := f.piece(id, 0, "0123"); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
}

func TestAFileNeverFillsTheDisk(t *testing.T) {
	f := newBackupsFixture(t)
	const size = 1000
	f.free.Store(2*size + diskReserve - 1)
	got := f.refused(f.beginRequest(fileName, size), http.StatusConflict, CodeConflict, backupwork.FailedNoSpace)
	if got.Fields["need_bytes"] != strconv.Itoa(2*size+diskReserve) || got.Fields["free_bytes"] != strconv.Itoa(2*size+diskReserve-1) {
		t.Fatalf("%+v", got)
	}
	f.free.Add(1)
	id := f.begin(fileName, size).ID
	half := strings.Repeat("x", size/2)
	if rec := f.piece(id, 0, half); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	// PostgreSQL has grown meanwhile.
	f.free.Store(size/2 + diskReserve - 1)
	got = f.refused(f.piece(id, size/2, half), http.StatusConflict, CodeConflict, backupwork.FailedNoSpace)
	if got.Fields["need_bytes"] != strconv.Itoa(size/2+diskReserve) || f.list().File.ReceivedBytes != size/2 {
		t.Fatalf("%+v", got)
	}
	// What is there already does not have to fit once more.
	f.free.Store(2*size - size/2 + diskReserve)
	if again := f.begin(fileName, size); again.ID != id || again.ReceivedBytes != size/2 {
		t.Fatalf("%+v", again)
	}
	if rec := f.piece(id, size/2, half); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}

	file := f.downloaded(testSet{id: setA, at: daysAgo(3), databases: map[string]string{"storefront": noise(1)}})
	f.free.Store(100 << 30)
	id = f.arrived(fileName, file)
	f.free.Store(1<<20 + diskReserve)
	failed := f.opened(id)
	if failed == nil || failed.Failed != backupwork.FailedNoSpace || failed.FreeBytes != 1<<20+diskReserve || failed.NeedBytes <= failed.FreeBytes || len(f.folder(f.srv.backups.host.opened)) != 0 {
		t.Fatalf("%+v %v", failed, f.folder(f.srv.backups.host.opened))
	}
	f.free.Store(100 << 30)
	if got := f.opened(id); got != nil {
		t.Fatalf("%+v", got)
	}
}

// Opening a big file takes long, and a database can grow in that time.
func TestAnOpeningStopsBeforeTheDiskIsFull(t *testing.T) {
	f := newBackupsFixture(t)
	const size = 12 << 20
	id := f.arrived(fileName, f.downloaded(testSet{id: setA, at: daysAgo(3), databases: map[string]string{"storefront": noise(12)}}))
	asked := 0
	f.srv.backups.host.free = func(dir string) *int64 {
		free := int64(diskReserve + 100<<20)
		if dir == f.srv.backups.host.opened {
			if asked++; asked > 2 {
				free = diskReserve - 1
			}
		}
		return &free
	}
	failed := f.opened(id)
	if failed == nil || failed.Failed != backupwork.FailedNoSpace || failed.NeedBytes < size+diskReserve || failed.FreeBytes >= failed.NeedBytes || failed.FreeBytes < diskReserve {
		t.Fatalf("%+v", failed)
	}
	if asked != 3 || len(f.folder(f.srv.backups.host.opened)) != 0 {
		t.Fatalf("asked %d times, %v", asked, f.folder(f.srv.backups.host.opened))
	}
	asked = -1000
	if got := f.opened(id); got != nil {
		t.Fatalf("the file has to be sent again: %+v", got)
	}
}

// fullDisk takes half of what is written and then has no room.
type fullDisk struct{ *os.File }

func (f fullDisk) WriteAt(p []byte, at int64) (int, error) {
	n, _ := f.File.WriteAt(p[:len(p)/2], at)
	return n, syscall.ENOSPC
}

func TestAPieceThatDoesNotFitIsTakenBack(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := writePiece(file, 0, []byte("0123")); err != nil {
		t.Fatal(err)
	}
	if err := writePiece(fullDisk{file}, 4, []byte("4567")); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file.Name()); string(data) != "0123" {
		t.Fatalf("%q", data)
	}
}

// The same backup, downloaded twice, has the same name and size and is another file.
func TestASecondDownloadDoesNotGoOnWithTheFirst(t *testing.T) {
	f := newBackupsFixture(t)
	begin := func(name string, size int, begins []byte) beganBody {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": name, "size_bytes": size, "begins": begins})
		rec := f.call(http.MethodPost, filePath, string(body))
		var began beganBody
		if err := json.Unmarshal(rec.Body.Bytes(), &began); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return began
	}
	first, second := f.downloaded(testSet{id: setA, at: daysAgo(3)}), f.downloaded(testSet{id: setA, at: daysAgo(3)})
	if len(first) != len(second) {
		t.Fatalf("%d and %d bytes", len(first), len(second))
	}
	size, half := len(first), len(first)/2
	id := begin(fileName, size, first[:256]).ID
	if rec := f.piece(id, 0, string(first[:half])); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for what, begins := range map[string][]byte{"the same file": first[:256], "a page that does not know": nil} {
		if again := begin(fileName, size, begins); again.ID != id || again.ReceivedBytes != int64(half) {
			t.Errorf("%s: %+v", what, again)
		}
	}
	other := begin(fileName, size, second[:256])
	if other.ID == id || other.ReceivedBytes != 0 {
		t.Fatalf("the other file goes on with %+v", other)
	}
	if rec := f.piece(other.ID, 0, string(second)); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := f.opened(other.ID); got != nil {
		t.Fatalf("%+v", got)
	}

	// All of it is here, and still it is not the other one. A few bytes are enough to see it.
	id = f.arrived("short.age", []byte("abcdef"))
	if again := begin("short.age", 6, []byte("abcdef")); again.ID != id || again.ReceivedBytes != 6 {
		t.Errorf("%+v", again)
	}
	id = begin("short.age", 6, []byte("abcxyz")).ID
	if rec := f.piece(id, 0, "ab"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if again := begin("short.age", 6, []byte("abcdef")); again.ID != id || again.ReceivedBytes != 2 {
		t.Errorf("%+v", again)
	}
	if again := begin("short.age", 6, []byte("xbcdef")); again.ID == id || again.ReceivedBytes != 0 {
		t.Errorf("%+v", again)
	}

	// Two windows with one download each: the piece that is still on its way belongs to nobody.
	id = begin(fileName, size, first[:256]).ID
	other = begin(fileName, size, second[:256])
	if rec := f.piece(id, 0, string(first[:half])); rec.Code != http.StatusNotFound || other.ID == id {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if rec := f.piece(other.ID, 0, string(second[:half])); rec.Code != http.StatusOK {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}

	f.refused(f.call(http.MethodPost, filePath, fmt.Sprintf(`{"name":%q,"size_bytes":%d,"begins":"no Base64"}`, fileName, size)), http.StatusBadRequest, CodeValidationError, "")
	body, _ := json.Marshal(map[string]any{"name": fileName, "size_bytes": size, "begins": first[:maxFirstBytes+1]})
	if got := f.refused(f.call(http.MethodPost, filePath, string(body)), http.StatusBadRequest, CodeValidationError, ""); got.Fields["begins"] != "invalid" {
		t.Errorf("%+v", got)
	}
	if again := begin(fileName, size, second[:256]); again.ID != other.ID || again.ReceivedBytes != int64(half) {
		t.Errorf("what was refused changed %+v", again)
	}
}

func TestAFileThatIsNoGoodBackup(t *testing.T) {
	f := newBackupsFixture(t)
	good := f.downloaded(testSet{id: setA, at: daysAgo(3)})
	damaged := slices.Clone(good)
	damaged[len(damaged)-3000] ^= 1
	inventory := testInventory(daysAgo(3))
	inventory.Databases = []backupwork.Database{testDatabase("storefront", "postgres-0001.dump")}
	raw, _ := json.Marshal(inventory)
	sum := sha256.Sum256(raw)
	contents := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: setA, MadeAt: daysAgo(3), Tested: testPassed,
		Files: []backupwork.File{{Name: backupwork.InventoryName, Bytes: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}}}
	newer, late := contents, contents
	newer.Version = 2
	late.MadeAt = time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("", -86340)) // no JSON in UTC
	for want, file := range map[string][]byte{
		failedNoBackup:       []byte("holiday pictures"),
		failedNoBackup + " ": lockedFile(t, late, backupwork.InventoryName, string(raw)),
		failedDamaged:        damaged,
		failedNewer:          lockedFile(t, newer, backupwork.InventoryName, string(raw)),
		// It is whole, but a database in it has no dump.
		failedDamaged + " ": lockedFile(t, contents, backupwork.InventoryName, string(raw)),
	} {
		want = strings.TrimSpace(want)
		name := want + ".age"
		id := f.arrived(name, file)
		got := f.opened(id)
		if got == nil || got.State != fileFailed || got.Failed != want {
			t.Errorf("%s: %+v", want, got)
			continue
		}
		if names := f.folder(f.srv.backups.host.opened); len(names) != 0 {
			t.Errorf("%s left %v", want, names)
		}
		f.refused(f.open(id, filePassword), http.StatusConflict, CodeConflict, want)
		// The page can say so after a restart too, and the file has to be sent again.
		f.restart()
		if got := f.list().File; got == nil || got.Failed != want {
			t.Errorf("%s after a restart: %+v", want, got)
		}
		if again := f.begin(name, int64(len(file))); again.ID == id || again.ReceivedBytes != 0 {
			t.Errorf("%s goes on with %+v", want, again)
		}
	}
	if len(f.list().Backups) != 0 {
		t.Fatal("a backup came out of it")
	}
}

func TestOpeningAFileIsRefused(t *testing.T) {
	f := newBackupsFixture(t)
	id := f.arrived(fileName, []byte("holiday pictures"))
	got := f.refused(f.open(id, "short"), http.StatusBadRequest, CodeValidationError, "")
	if got.Fields["file_password"] != "invalid" {
		t.Fatalf("%+v", got)
	}
	f.refused(f.open(setA, filePassword), http.StatusNotFound, CodeNotFound, "")
	body := `{"file_password":"` + filePassword + `","owner_password":"`
	f.refused(f.call(http.MethodPost, filePath+"/"+id+"/open", body+`no"}`), http.StatusForbidden, CodeReauthRequired, "")
	req := f.request(http.MethodPost, filePath+"/"+id+"/open", body+ownerPassword+`"}`)
	req.Host, req.RemoteAddr = "203.0.113.5:8989", "198.51.100.7:4711"
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	f.refused(rec, http.StatusForbidden, CodeForbidden, "not_encrypted")
	if got := f.list().File; got.State != fileComplete {
		t.Fatalf("%+v", got)
	}
}

func TestOneOpeningAtATimeAndItsEnd(t *testing.T) {
	f := newBackupsFixture(t)
	file := f.downloaded(testSet{id: setA, at: daysAgo(3), databases: map[string]string{"storefront": noise(8)}})
	id := f.arrived(fileName, file)
	start := func() {
		t.Helper()
		if rec := f.open(id, filePassword); rec.Code != http.StatusAccepted {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	start()
	if got := f.list().File; got == nil || got.State != fileOpening {
		t.Fatalf("%+v", got)
	}
	f.refused(f.open(id, filePassword), http.StatusConflict, CodeOperationInProgress, "")
	f.refused(f.beginRequest("other.age", 10), http.StatusConflict, CodeOperationInProgress, "")
	f.srv.cleanBackupFiles(time.Now().Add(100 * 24 * time.Hour)) // is not in its way
	f.srv.stopIncoming()
	if got := f.list().File; got == nil || got.State != fileFailed || got.Failed != backupwork.FailedInterrupted || len(f.folder(f.srv.backups.host.opened)) != 0 {
		t.Fatalf("%+v %v", got, f.folder(f.srv.backups.host.opened))
	}

	// The power went: there was no time to clean up or to say so.
	note, _, err := readCareFile[incomingFile](f.srv.incomingPath(id, endingNote), maxRunFile)
	if err != nil {
		t.Fatal(err)
	}
	note.Opening, note.Failed = true, ""
	f.say(f.srv.incomingPath(id, endingNote), note)
	half := filepath.Join(f.srv.backups.host.opened, halfOpened+id)
	if err := os.MkdirAll(half, 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(half, "postgres-0001.dump"), "half")
	f.restart()
	stop := f.watch()
	defer stop()
	open := "admin backup.file.open [" + fileName + "] "
	cut := open + `failure {"failed":"interrupted"}`
	for deadline := time.Now().Add(10 * time.Second); f.audited()[len(f.audited())-1] != cut || len(f.folder(f.srv.backups.host.opened)) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%q %v", f.audited(), f.folder(f.srv.backups.host.opened))
		}
	}
	if got := f.list().File; got == nil || got.State != fileFailed || got.Failed != backupwork.FailedInterrupted {
		t.Fatalf("%+v", got)
	}

	// Cancel on the page.
	start()
	if rec := f.call(http.MethodDelete, filePath+"/"+id, "{}"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.list().File != nil || len(f.folder(f.srv.backups.host.incoming)) != 0 || len(f.folder(f.srv.backups.host.opened)) != 0 {
		t.Fatal("something is left")
	}
	of := "admin backup.file."
	if got := f.audited()[2:]; !slices.Equal(got, []string{of + "send [" + fileName + "] started {}", open + "started {}", cut, cut, open + "started {}", cut, of + "forget [" + fileName + "] success {}"}) {
		t.Fatalf("audit = %q", got)
	}
}

func TestAFileOfABackupThatIsStillHereMakesNoSecond(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(3)})
	rec := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(setA).Ticket, "")
	if got := f.opened(f.arrived(fileName, rec.Body.Bytes())); got != nil {
		t.Fatalf("%+v", got)
	}
	if got := f.list().Backups; len(got) != 1 || got[0].By != backupwork.ByTimer || got[0].Until != nil || len(f.folder(f.srv.backups.host.opened)) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAFileHelpsWhenTheBackupHereIsDamaged(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setB, at: daysAgo(9)})
	dir := f.add(testSet{id: setA, at: daysAgo(3)})
	file := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(setA).Ticket, "").Body.Bytes()
	dump := filepath.Join(dir, "postgres-0001.dump")
	good, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	for what, damage := range map[string]func(){
		"another byte": func() { f.write(dump, "X"+string(good[1:])) },
		"no dump":      func() { _ = os.Remove(dump) },
	} {
		damage()
		if got := f.opened(f.arrived(fileName, file)); got != nil {
			t.Fatalf("%s: %+v", what, got)
		}
		list := f.list().Backups
		if len(list) != 2 || list[0].ID != setA || list[0].By != backupwork.ByFile || list[0].Until == nil || list[0].NewestGood || !list[1].NewestGood {
			t.Fatalf("%s: %+v", what, list)
		}
		if got, err := os.ReadFile(filepath.Join(f.srv.backups.host.opened, setA, "postgres-0001.dump")); err != nil || !bytes.Equal(got, good) {
			t.Fatalf("%s: %q %v", what, got, err)
		}
		if !strings.Contains(f.log.String(), "takes the place") {
			t.Errorf("%s: nothing says why", what)
		}
		// What is deleted is the one that the list shows.
		if rec := f.post("/"+setA+"/delete", `"last_of":[]`); rec.Code != http.StatusOK {
			t.Fatal(rec.Body)
		}
		if item := f.item(setA); item.By != backupwork.ByTimer || len(f.folder(f.srv.backups.host.opened)) != 0 {
			t.Fatalf("%s: %+v", what, item)
		}
		f.write(dump, string(good))
	}

	// A restore takes the one that is whole.
	f.write(dump, "X"+string(good[1:]))
	if got := f.opened(f.arrived(fileName, file)); got != nil {
		t.Fatalf("%+v", got)
	}
	if rec := f.post("/restore", restoreFields(setA, "database", "storefront", "beside")); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	if request, _, err := readCareFile[backupwork.Request](f.srv.backups.host.restoreRequest, 1<<10); err != nil || !request.Opened || request.Backup != setA {
		t.Fatalf("%+v %v", request, err)
	}
}

// The ID stands in every download, so that somebody else can write it into his own file.
func TestAFileDoesNotPassForABackupThatIsHere(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.cfg.FeaturePostgresDrop = true
	at, mine := daysAgo(1), map[string]string{"storefront": "the data of the owner"}
	forged := newBackupsFixture(t).downloaded(testSet{id: setA, at: at, databases: map[string]string{"storefront": "other data"}})
	users := newBackupsFixture(t).downloaded(testSet{id: setA, at: at, databases: mine, change: func(in *backupwork.Inventory) { in.Roles[0].Verifier = "SCRAM-SHA-256$4096:c2FsdA==$c3RvcmVk:c2VydmVy" }})
	dir := f.add(testSet{id: setA, at: at, databases: mine})
	honest := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(setA).Ticket, "").Body.Bytes()
	dump := filepath.Join(dir, "postgres-0001.dump")
	refused := func(what string, file []byte) {
		t.Helper()
		id := f.arrived(fileName, file)
		if got := f.opened(id); got == nil || got.State != fileFailed || got.Failed != failedDiffers {
			t.Fatalf("%s: %+v", what, got)
		}
		f.refused(f.open(id, filePassword), http.StatusConflict, CodeConflict, failedDiffers)
	}
	own := func(what string) {
		t.Helper()
		if list := f.list().Backups; len(list) != 1 || list[0].By != backupwork.ByTimer || !list[0].NewestGood || len(f.folder(f.srv.backups.host.opened)) != 0 {
			t.Fatalf("%s: %+v", what, list)
		}
		if at, _, err := f.srv.downloadOf(setA, "storefront"); err != nil || at.IsZero() {
			t.Fatalf("%s: the download of the owner does not count: %v", what, err)
		}
	}
	refused("another dump", forged)
	refused("other users", users)
	own("whole")
	// Also a damaged one says what it held.
	f.write(dump, "THE data of the owner")
	refused("another dump for a damaged one", forged)
	own("damaged")
	f.write(dump, mine["storefront"])

	// Without its inventory the one that is here can bring back no deleted database.
	inventory := filepath.Join(dir, backupwork.InventoryName)
	if err := os.Remove(inventory); err != nil {
		t.Fatal(err)
	}
	refused("another dump for one without inventory", forged)
	if got := f.opened(f.arrived(fileName, honest)); got != nil || f.item(setA).By != backupwork.ByFile {
		t.Fatalf("%+v", got)
	}
	// Nor for one that is only here from a file.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	refused("another dump for one from a file", forged)
	if got := f.opened(f.arrived(fileName, honest)); got != nil {
		t.Fatalf("%+v", got)
	}
	if got, err := os.ReadFile(filepath.Join(f.srv.backups.host.opened, setA, "postgres-0001.dump")); err != nil || string(got) != mine["storefront"] {
		t.Fatalf("%q %v", got, err)
	}
}

// The list names it already, and root has not handed it over yet.
func TestAFileDoesNotPassForTheBackupThatIsBeingMade(t *testing.T) {
	f := newBackupsFixture(t)
	forged := newBackupsFixture(t).downloaded(testSet{id: setA, at: daysAgo(1)})
	if err := os.Remove(filepath.Join(f.add(testSet{id: setA, at: daysAgo(0)}), setManifest)); err != nil {
		t.Fatal(err)
	}
	run := backupwork.BackupRun{ID: runA, StartedAt: time.Now(), Backup: setA, Step: backupwork.StepTesting, BootID: thisBoot}
	f.say(f.srv.backups.host.backupRun, run)
	id := f.arrived(fileName, forged)
	if got := f.opened(id); got == nil || got.Failed != failedDiffers {
		t.Fatalf("%+v", got)
	}
	// One that nobody can read any more stands in no way.
	ended := time.Now()
	run.EndedAt = &ended
	f.say(f.srv.backups.host.backupRun, run)
	if got := f.opened(f.arrived(fileName, forged)); got != nil || f.item(setA).By != backupwork.ByFile {
		t.Fatalf("%+v", got)
	}
}

func TestARestoreKeepsTheOpenedBackupThatItReads(t *testing.T) {
	f := newBackupsFixture(t)
	host := f.srv.backups.host
	file := f.downloaded(testSet{id: setA, at: daysAgo(3)})
	if got := f.opened(f.arrived(fileName, file)); got != nil {
		t.Fatalf("%+v", got)
	}
	mark := filepath.Join(host.opened, setA, "mark")
	f.write(mark, "")
	if rec := f.post("/restore", restoreFields(setA, "database", "storefront", "beside")); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	id := f.arrived(fileName, file)
	stays := func(when string) {
		t.Helper()
		if rec := f.open(id, filePassword); rec.Code != http.StatusAccepted {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		for deadline := time.Now().Add(10 * time.Second); !slices.Contains(f.folder(filepath.Join(host.opened, halfOpened+id)), backupwork.ContentsName); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("it is not unlocked")
			}
		}
		time.Sleep(100 * time.Millisecond)
		if _, err := os.Stat(mark); err != nil || f.list().File.State != fileOpening {
			t.Fatalf("%s: %v %+v", when, err, f.list().File)
		}
	}
	stays("while the restore is asked for")
	f.srv.stopIncoming() // and it can be ended
	if got := f.list().File; got == nil || got.Failed != backupwork.FailedInterrupted {
		t.Fatalf("%+v", got)
	}

	request, _, err := readCareFile[backupwork.Request](host.restoreRequest, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	f.runs[restoreUnit].Store(true)
	run := backupwork.RestoreRun{Request: *request, StartedAt: time.Now(), Step: backupwork.StepRestoring, BootID: thisBoot}
	f.say(host.restoreRun, run)
	if err := os.Remove(host.restoreRequest); err != nil {
		t.Fatal(err)
	}
	stays("while it runs")
	ended := time.Now()
	run.EndedAt = &ended
	f.say(host.restoreRun, run)
	f.runs[restoreUnit].Store(false)
	if got := f.openingEnds(); got != nil {
		t.Fatalf("%+v", got)
	}
	f.gone(mark)
	f.item(setA)
}

func TestNothingIsClearedDuringARestore(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.backups.times.clean = 10 * time.Millisecond
	host := f.srv.backups.host
	if got := f.opened(f.arrived(fileName, f.downloaded(testSet{id: setA, at: daysAgo(3)}))); got != nil {
		t.Fatalf("%+v", got)
	}
	f.runs[restoreUnit].Store(true)
	run := backupwork.RestoreRun{Request: backupwork.Request{ID: runA, Action: backupwork.Restore, What: backupwork.WhatRedis, Backup: setA, Opened: true}, StartedAt: time.Now(), BootID: thisBoot}
	f.say(host.restoreRun, run)
	old := time.Now().Add(-backupwork.OpenedLife - time.Hour)
	if err := os.Chtimes(filepath.Join(host.opened, setA, backupwork.ContentsName), old, old); err != nil {
		t.Fatal(err)
	}
	defer f.watch()()
	time.Sleep(200 * time.Millisecond)
	if got := f.folder(host.opened); !slices.Equal(got, []string{setA}) {
		t.Fatalf("opened = %v", got)
	}
	ended := time.Now()
	run.EndedAt = &ended
	f.say(host.restoreRun, run)
	f.runs[restoreUnit].Store(false)
	for deadline := time.Now().Add(10 * time.Second); len(f.folder(host.opened)) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it is never cleared")
		}
	}
}

// The last piece is written, and the service ends before it says so.
func TestAFileIsCompleteAfterACutAtItsEnd(t *testing.T) {
	f := newBackupsFixture(t)
	id := f.arrived(fileName, []byte("0123"))
	if err := os.Rename(f.srv.incomingPath(id, endingFile), f.srv.incomingPath(id, endingPart)); err != nil {
		t.Fatal(err)
	}
	f.restart()
	if got := f.list().File; got == nil || got.State != fileComplete || got.ReceivedBytes != 4 {
		t.Fatalf("%+v", got)
	}
}

// The first page sent it, and everything of it came back.
func TestTheSentFileGoesWhenEverythingIsBack(t *testing.T) {
	f := newBackupsFixture(t)
	incoming, moved := f.srv.backups.host.incoming, f.srv.backups.host.moved
	id := f.arrived(fileName, []byte("0123"))
	came := time.Now().Add(time.Minute)
	missing := backupwork.Moved{Backup: setA, EndedAt: came, Databases: []backupwork.Outcome{{Name: "shop"}, {Name: "maps", Failed: backupwork.FailedExtension}}}
	f.say(moved, missing)
	if got := f.list().File; got == nil || got.ID != id {
		t.Fatalf("a database is missing, and the file is %+v", got)
	}
	missing.Databases[1].Failed = backupwork.FailedOutside // so it is not in the file
	f.say(moved, missing)
	if got := f.list().File; got != nil {
		t.Fatalf("%+v", got)
	}
	if got := f.folder(incoming); len(got) != 0 {
		t.Fatalf("incoming = %v", got)
	}
	// One that is sent later stays, also the same one.
	missing.EndedAt = time.Now().Add(-time.Minute)
	f.say(moved, missing)
	id = f.arrived(fileName, []byte("0123"))
	f.restart()
	if got := f.list().File; got == nil || got.ID != id || got.State != fileComplete {
		t.Fatalf("%+v", got)
	}
}

func TestOldFilesAreCleared(t *testing.T) {
	f := newBackupsFixture(t)
	if got := f.opened(f.arrived(fileName, f.downloaded(testSet{id: setA, at: daysAgo(3)}))); got != nil {
		t.Fatalf("%+v", got)
	}
	id := f.arrived(fileName, []byte("0123"))
	incoming, opened := f.srv.backups.host.incoming, f.srv.backups.host.opened
	f.write(filepath.Join(incoming, setB+endingPart), "from a file that another one replaced")
	if err := os.MkdirAll(filepath.Join(opened, halfOpened+setB), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f.srv.cleanBackupFiles(now.Add(backupwork.IncomingLife - time.Minute))
	if got := f.folder(incoming); !slices.Equal(got, []string{id + endingFile, id + endingNote}) {
		t.Fatalf("incoming = %v", got)
	}
	if got := f.folder(opened); !slices.Equal(got, []string{setA}) {
		t.Fatalf("opened = %v", got)
	}
	f.srv.cleanBackupFiles(now.Add(backupwork.IncomingLife + time.Minute))
	if got := f.folder(incoming); len(got) != 0 || f.list().File != nil {
		t.Fatalf("incoming = %v", got)
	}
	f.srv.cleanBackupFiles(now.Add(backupwork.OpenedLife - time.Minute))
	f.item(setA)
	f.srv.cleanBackupFiles(now.Add(backupwork.OpenedLife + time.Minute))
	if got := f.folder(opened); len(got) != 0 || len(f.list().Backups) != 0 {
		t.Fatalf("opened = %v", got)
	}
}

func TestOnlyTheServiceReadsAFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("modes are those of Linux")
	}
	f := newBackupsFixture(t)
	file := f.downloaded(testSet{id: setA, at: daysAgo(3)})
	id := f.begin(fileName, int64(len(file))).ID
	if rec := f.piece(id, 0, string(file[:10])); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	host := f.srv.backups.host
	mode := func(path string, want os.FileMode) {
		t.Helper()
		if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, info, err)
		}
	}
	mode(host.incoming, 0o700)
	mode(f.srv.incomingPath(id, endingPart), 0o600)
	mode(f.srv.incomingPath(id, endingNote), 0o600)
	if rec := f.piece(id, 10, string(file[10:])); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if got := f.opened(id); got != nil {
		t.Fatalf("%+v", got)
	}
	mode(host.opened, 0o700)
	mode(filepath.Join(host.opened, setA), 0o700)
	for _, name := range f.folder(filepath.Join(host.opened, setA)) {
		mode(filepath.Join(host.opened, setA, name), 0o600)
	}

	// A link in the place of the file leads nowhere.
	id = f.begin(fileName, 10).ID
	secret := filepath.Join(t.TempDir(), "secret")
	f.write(secret, "")
	if err := os.Symlink(secret, f.srv.incomingPath(id, endingPart)); err != nil {
		t.Fatal(err)
	}
	if rec := f.piece(id, int64(len(secret)), "x"); rec.Code == http.StatusOK {
		t.Fatal("written through a link")
	}
	if rec := f.piece(id, 0, "0123456789"); rec.Code == http.StatusOK {
		t.Fatal("written through a link")
	}
	if data, _ := os.ReadFile(secret); len(data) != 0 {
		t.Fatalf("%q", data)
	}
}
