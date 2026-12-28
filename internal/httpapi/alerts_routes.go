package httpapi

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/notify"
	"github.com/SSujitX/redgres/internal/watch"
)

const (
	auditAlertsAdd      = "alerts.way.add"
	auditAlertsChange   = "alerts.way.change"
	auditAlertsRemove   = "alerts.way.remove"
	auditAlertsSettings = "alerts.settings"
	auditAlertsLife     = "alerts.life"
	auditAlertsTest     = "alerts.test"

	lifeTarget  = "Sign of life"
	maxNameText = 60

	// A test goes to somebody else's server, so there are not many of them.
	alertTests      = 10
	alertTestWindow = time.Minute

	alertsUnwritten = "The settings of the alerts could not be written on the server. Nothing was changed."
)

// alertsBody is what the page shows. The secrets are not in it, only their last letters.
type alertsBody struct {
	ServerName        string `json:"server_name"`
	ServerNameDefault string `json:"server_name_default"`
	// SignIns is a word about a sign-in from an address that is new.
	SignIns  bool       `json:"sign_ins"`
	Ways     []alertWay `json:"ways"`
	MostWays int        `json:"most_ways"`
	Life     *alertLife `json:"life"`
	// Unreadable says that the file is damaged, so nobody is told anything.
	Unreadable bool   `json:"unreadable"`
	Added      string `json:"added,omitempty"` // the new way
	RequestID  string `json:"request_id"`
}

type alertWay struct {
	ID         string      `json:"id"`
	Kind       notify.Kind `json:"kind"`
	Host       string      `json:"host,omitempty"`
	Port       int         `json:"port,omitempty"`
	User       string      `json:"user,omitempty"`
	From       string      `json:"from,omitempty"`
	To         string      `json:"to,omitempty"`
	Token      string      `json:"token,omitempty"`
	Chat       string      `json:"chat,omitempty"`
	Address    string      `json:"address,omitempty"`
	OwnNetwork bool        `json:"own_network,omitempty"`
	watch.Delivery
}

type alertLife struct {
	Address    string `json:"address"`
	OwnNetwork bool   `json:"own_network"`
	// TellsTrouble says that the service can be told that something is wrong. Another one
	// gets no call then.
	TellsTrouble bool `json:"tells_trouble"`
	watch.Delivery
}

// alertWayRequest is one way as the owner types it. A secret that is empty stays as it
// was, as long as it goes to the same server.
type alertWayRequest struct {
	Kind          notify.Kind `json:"kind"`
	Host          string      `json:"host"`
	Port          int         `json:"port"`
	User          string      `json:"user"`
	Password      string      `json:"password"`
	From          string      `json:"from"`
	To            string      `json:"to"`
	Token         string      `json:"token"`
	Chat          string      `json:"chat"`
	Address       string      `json:"address"`
	OwnNetwork    bool        `json:"own_network"`
	OwnerPassword string      `json:"owner_password"`
}

// way keeps only what belongs to the kind.
func (b alertWayRequest) way(id string) notify.Way {
	way := notify.Way{ID: id, Kind: b.Kind}
	switch b.Kind {
	case notify.Email:
		way.Host, way.Port, way.User = strings.ToLower(strings.TrimSpace(b.Host)), b.Port, strings.TrimSpace(b.User)
		// A password copied from a web page can have spaces that do not break a line. Nobody sees
		// the difference, and mail servers take only the ordinary ones.
		way.Password = strings.ReplaceAll(b.Password, "\u00a0", " ")
		way.From, way.To = strings.TrimSpace(b.From), strings.TrimSpace(b.To)
	case notify.Telegram:
		way.Token, way.Chat = strings.TrimSpace(b.Token), strings.TrimSpace(b.Chat)
	case notify.Ntfy:
		way.Address, way.Token, way.OwnNetwork = strings.TrimSpace(b.Address), strings.TrimSpace(b.Token), b.OwnNetwork
	case notify.Web:
		way.Address, way.OwnNetwork = strings.TrimSpace(b.Address), b.OwnNetwork
	default:
		way.Address = strings.TrimSpace(b.Address)
	}
	return way
}

func (s *Server) alertsAnswer(settings alertsSettings, unreadable bool) alertsBody {
	ways, life := s.alerts.watcher.Deliveries()
	body := alertsBody{
		ServerName: s.alertsName(settings), ServerNameDefault: s.alerts.name(), SignIns: !settings.QuietSignIns,
		Ways: []alertWay{}, MostWays: maxAlertWays, Unreadable: unreadable,
	}
	for _, w := range settings.Ways {
		body.Ways = append(body.Ways, alertWay{
			ID: w.ID, Kind: w.Kind, Host: w.Host, Port: w.Port, User: w.User, From: w.From, To: w.To,
			Token: notify.Tail(w.Token), Chat: w.Chat, Address: notify.ShownAddress(w.Address), OwnNetwork: w.OwnNetwork,
			Delivery: ways[w.ID],
		})
	}
	if l := settings.Life; l != nil {
		body.Life = &alertLife{Address: notify.ShownAddress(l.Address), OwnNetwork: l.OwnNetwork, TellsTrouble: l.TellsTrouble(), Delivery: life}
	}
	return body
}

func (s *Server) writeAlerts(w http.ResponseWriter, r *http.Request, status int, settings alertsSettings, unreadable bool, added string) {
	body := s.alertsAnswer(settings, unreadable)
	body.Added, body.RequestID = added, requestID(r)
	s.writeJSON(w, r, status, body)
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	settings, err := s.readAlerts()
	if err != nil {
		s.noteAlertsFailure(&s.alerts.failure, "settings not read", err)
	}
	s.writeAlerts(w, r, http.StatusOK, settings, err != nil, "")
}

// changeAlerts reads the settings, lets change alter them, and stores them with their
// line in the audit log. A file that cannot be read is replaced: the page says that it is
// lost. target may name what is there only after change.
func (s *Server) changeAlerts(w http.ResponseWriter, r *http.Request, password, action string, change func(*alertsSettings) (target string, ok bool)) (alertsSettings, bool) {
	s.alerts.mu.Lock()
	defer s.alerts.mu.Unlock()
	settings, _ := s.readAlerts()
	target, ok := change(&settings)
	if !ok || !s.reauthenticate(w, r, password, action, target, nil) {
		return settings, false
	}
	return settings, s.storeAlerts(w, r, settings, action, target)
}

func (s *Server) storeAlerts(w http.ResponseWriter, r *http.Request, settings alertsSettings, action, target string) bool {
	if err := s.saveAlerts(r, settings, action, target); err != nil {
		s.log.Error("alerts not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, alertsUnwritten)
		return false
	}
	return true
}

// saveAlerts writes the file between the audit entry and its commit, as saveSchedule does.
func (s *Server) saveAlerts(r *http.Request, settings alertsSettings, action, target string) error {
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	actor, clientIP := sessionFrom(r).Username, requestClientIP(r)
	if err := audit.RecordTx(tx, actor, action, target, "success", requestID(r), clientIP, nil); err != nil {
		return err
	}
	path := s.alertsSettingsFile()
	old, readErr := os.ReadFile(path)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), writeForJob(path, raw)); err != nil {
		_ = tx.Rollback() // frees the one connection for the audit log
		_ = s.audit.Record(actor, action, target, "failure", requestID(r), clientIP, nil)
		return err
	}
	if err := tx.Commit(); err != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return errors.Join(err, os.Remove(path))
		}
		return errors.Join(err, readErr, writeForJob(path, old))
	}
	return nil
}

// lastWord tells a place once more, with the settings from before, that its settings were
// changed and from where. Otherwise whoever has the password of the owner could take away
// the place that would tell of him, within the minute before the next look. The answer does
// not wait for it, and what was removed is not tried twice.
func (s *Server) lastWord(r *http.Request, server, what string, ways ...notify.Way) {
	ctx, message := context.WithoutCancel(r.Context()), watch.LastWord(server, what, shownClient(requestClientIP(r)), time.Now())
	for _, way := range ways {
		s.alerts.lastWords.Go(func() {
			if err := s.alerts.sender.Send(ctx, way, message); err != nil {
				s.log.Error("alerts", slog.String("what", "a way was not told that it was changed"), slog.String("way", wayTarget(way)), slog.String("error", notify.CodeOf(err)))
			}
		})
	}
}

func validServerName(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= maxNameText && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}

func (s *Server) handleAlertsSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ServerName    string `json:"server_name"`
		SignIns       *bool  `json:"sign_ins"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	name := strings.TrimSpace(body.ServerName)
	fields := map[string]string{}
	if !validServerName(name) {
		fields["server_name"] = notify.Invalid
	}
	if body.SignIns == nil {
		fields["sign_ins"] = notify.Missing
	}
	if len(fields) > 0 {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Check the marked fields", fields)
		return
	}
	server, turnedOff := "", false
	settings, ok := s.changeAlerts(w, r, body.OwnerPassword, auditAlertsSettings, func(settings *alertsSettings) (string, bool) {
		server, turnedOff = s.alertsName(*settings), !settings.QuietSignIns && !*body.SignIns
		if name == s.alerts.name() {
			name = "" // so that it follows when the server gets another one
		}
		settings.ServerName, settings.QuietSignIns = name, !*body.SignIns
		target := "Name " + s.alertsName(*settings) + ", sign-ins from a new address "
		if settings.QuietSignIns {
			return target + "are not told", true
		}
		return target + "are told", true
	})
	if ok {
		if turnedOff {
			s.lastWord(r, server, watch.SignInsOff, settings.Ways...)
		}
		s.writeAlerts(w, r, http.StatusOK, settings, false, "")
	}
}

func (s *Server) handleAlertWayAdd(w http.ResponseWriter, r *http.Request) { s.setAlertWay(w, r, "") }

func (s *Server) handleAlertWaySet(w http.ResponseWriter, r *http.Request) {
	s.setAlertWay(w, r, chi.URLParam(r, "id"))
}

// setAlertWay adds a way, or changes the one with this ID.
func (s *Server) setAlertWay(w http.ResponseWriter, r *http.Request, id string) {
	if s.readableByOthers(w, r) { // the password of a mailbox, a token
		return
	}
	var body alertWayRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	var before notify.Way
	way := body.way(id)
	action, status := auditAlertsChange, http.StatusOK
	if id == "" {
		way.ID, action, status = newWayID(), auditAlertsAdd, http.StatusCreated
	}

	s.alerts.mu.Lock()
	defer s.alerts.mu.Unlock()
	settings, _ := s.readAlerts()
	at := slices.IndexFunc(settings.Ways, func(one notify.Way) bool { return one.ID == way.ID })
	switch {
	case id != "" && (at < 0 || settings.Ways[at].Kind != way.Kind):
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "This way is not there any more")
		return
	case id == "" && len(settings.Ways) >= maxAlertWays:
		s.writeError(w, r, http.StatusConflict, CodeConflict, "There can be five ways at once. Remove one first.")
		return
	case id != "":
		before = settings.Ways[at]
		way = withOldSecrets(way, before)
	}
	// Telegram says itself which chat it is, once somebody has written to the bot.
	find := way.Kind == notify.Telegram && way.Chat == ""
	checked := way
	if find {
		checked.Chat = "1"
	}
	if s.refuseField(w, r, checked.Check()) {
		return
	}
	target := wayTarget(way)
	if !s.reauthenticate(w, r, body.OwnerPassword, action, target, nil) {
		return
	}
	if find {
		if way.Chat = s.findChat(w, r, way.Token); way.Chat == "" {
			return
		}
	}
	if at < 0 {
		settings.Ways = append(settings.Ways, way)
	} else {
		settings.Ways[at] = way
	}
	if !s.storeAlerts(w, r, settings, action, target) {
		return
	}
	s.alerts.watcher.Changed(way.ID)
	added := ""
	if at < 0 {
		added = way.ID
	} else if way != before {
		s.lastWord(r, s.alertsName(settings), watch.WayChanged, before)
	}
	s.writeAlerts(w, r, status, settings, false, added)
}

// withOldSecrets keeps what the owner did not type again. A secret never goes to another
// server than the one it was typed for, so that needs it anew.
func withOldSecrets(way, old notify.Way) notify.Way {
	if way.Address == "" {
		way.Address = old.Address
	}
	switch way.Kind {
	case notify.Email:
		if way.Password == "" && way.Host == old.Host && way.User == old.User {
			way.Password = old.Password
		}
	case notify.Telegram:
		way.Token = cmp.Or(way.Token, old.Token)
	case notify.Ntfy:
		if way.Token == "" && originOf(way.Address) == originOf(old.Address) {
			way.Token = old.Token
		}
	}
	return way
}

func originOf(address string) string {
	at, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(at.Scheme + "://" + at.Host)
}

func newWayID() string {
	id := make([]byte, 8)
	_, _ = rand.Read(id) // it ends the program rather than fail
	return hex.EncodeToString(id)
}

// refuseField answers with the field of the form that is wrong.
func (s *Server) refuseField(w http.ResponseWriter, r *http.Request, err error) bool {
	var wrong notify.FieldError
	switch {
	case err == nil:
		return false
	case errors.As(err, &wrong):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Check the marked field", map[string]string{wrong.Field: wrong.Reason})
	default:
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Check the fields")
	}
	return true
}

// findChat asks Telegram who wrote to the bot. It answers the request when there is nobody.
func (s *Server) findChat(w http.ResponseWriter, r *http.Request, token string) string {
	chat, err := s.alerts.sender.FindChat(r.Context(), token)
	if err == nil && chat != "" {
		return chat
	}
	code, field := notify.CodeOf(err), "token"
	if code == "" || code == string(notify.NobodyWrote) || code == string(notify.SeveralWrote) || code == string(notify.BotTaken) {
		code, field = cmp.Or(code, string(notify.NobodyWrote)), "chat"
	}
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Telegram did not say which chat it is", map[string]string{field: code})
	return ""
}

// wayTarget names a way in the audit log: what it is and where it leads, without the
// address, which is a secret for most of them.
func wayTarget(way notify.Way) string {
	switch way.Kind {
	case notify.Email:
		return "E-mail through " + way.Host
	case notify.Telegram:
		return "Telegram"
	case notify.Discord:
		return "Discord"
	case notify.Slack:
		return "Slack"
	case notify.Ntfy:
		return "ntfy at " + hostOf(way.Address)
	}
	return "Web address at " + hostOf(way.Address)
}

func hostOf(address string) string {
	at, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return at.Host
}

func (s *Server) handleAlertWayRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	var gone notify.Way
	settings, ok := s.changeAlerts(w, r, body.OwnerPassword, auditAlertsRemove, func(settings *alertsSettings) (string, bool) {
		at := slices.IndexFunc(settings.Ways, func(one notify.Way) bool { return one.ID == chi.URLParam(r, "id") })
		if at < 0 {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "This way is not there any more")
			return "", false
		}
		gone = settings.Ways[at]
		settings.Ways = slices.Delete(settings.Ways, at, at+1)
		return wayTarget(gone), true
	})
	if ok {
		s.lastWord(r, s.alertsName(settings), watch.WayRemoved, gone)
		s.writeAlerts(w, r, http.StatusOK, settings, false, "")
	}
}

// handleAlertsLifeSet stores the address of a watch service. An empty one turns it off.
func (s *Server) handleAlertsLifeSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address       string `json:"address"`
		OwnNetwork    bool   `json:"own_network"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	var life *notify.Life
	target := lifeTarget + " off"
	if address := strings.TrimSpace(body.Address); address != "" {
		if s.readableByOthers(w, r) {
			return
		}
		life = &notify.Life{Address: address, OwnNetwork: body.OwnNetwork}
		if s.refuseField(w, r, life.Check()) {
			return
		}
		target = lifeTarget + " to " + hostOf(address)
	}
	settings, ok := s.changeAlerts(w, r, body.OwnerPassword, auditAlertsLife, func(settings *alertsSettings) (string, bool) {
		settings.Life = life
		return target, true
	})
	if ok {
		s.alerts.watcher.Changed("")
		s.writeAlerts(w, r, http.StatusOK, settings, false, "")
	}
}

// admitAlertTest counts the tests. The answer to one too many is written here.
func (s *Server) admitAlertTest(w http.ResponseWriter, r *http.Request) bool {
	count, left := s.alerts.tests.add("test", time.Now(), alertTestWindow)
	if count > alertTests {
		w.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, "Too many tests at once. Try again in a minute.")
		return false
	}
	return true
}

// handleAlertWayTest sends a message now. How it went stands in the way of the answer, as
// after every message. It needs no password: it changes nothing and goes where the owner
// said that messages go.
func (s *Server) handleAlertWayTest(w http.ResponseWriter, r *http.Request) {
	settings, _ := s.readAlerts()
	at := slices.IndexFunc(settings.Ways, func(one notify.Way) bool { return one.ID == chi.URLParam(r, "id") })
	if at < 0 {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "This way is not there any more")
		return
	}
	if !s.admitAlertTest(w, r) {
		return
	}
	way := settings.Ways[at]
	err := s.alerts.sender.Send(r.Context(), way, watch.TestMessage(s.alertsName(settings), time.Now()))
	s.alerts.watcher.Tested(way.ID, way.Kind, time.Now(), notify.CodeOf(err))
	s.finishAlertTest(w, r, settings, wayTarget(way), err)
}

func (s *Server) handleAlertsLifeTest(w http.ResponseWriter, r *http.Request) {
	settings, _ := s.readAlerts()
	if settings.Life == nil {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "No watch service is set up")
		return
	}
	if !s.admitAlertTest(w, r) {
		return
	}
	err := s.alerts.sender.Alive(r.Context(), *settings.Life, false)
	s.alerts.watcher.Tested("", "", time.Now(), notify.CodeOf(err))
	s.finishAlertTest(w, r, settings, lifeTarget+" to "+hostOf(settings.Life.Address), err)
}

func (s *Server) finishAlertTest(w http.ResponseWriter, r *http.Request, settings alertsSettings, target string, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	if err := s.audit.Record(sessionFrom(r).Username, auditAlertsTest, target, outcome, requestID(r), requestClientIP(r), nil); err != nil {
		s.log.Error("alerts.test", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
	s.writeAlerts(w, r, http.StatusOK, settings, false, "")
}
