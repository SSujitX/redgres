package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// maxTalk is more than a mail server has to say in one session, certificates included.
const maxTalk = 1 << 20

// talk ends a session in which the other side does not stop talking.
type talk struct {
	net.Conn
	left int
}

func (t *talk) Read(p []byte) (int, error) {
	if t.left <= 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n, err := t.Conn.Read(p[:min(len(p), t.left)])
	t.left -= n
	return n, err
}

// email hands a message to the mail server of the owner's provider. Nothing is said
// before the connection is encrypted and the certificate is checked. ctx ends with the time
// for it, and console only with the console.
func (s *Sender) email(ctx, console context.Context, w Way, m Message) error {
	line, err := s.dial(ctx, net.JoinHostPort(w.Host, strconv.Itoa(w.Port)), false)
	if err != nil {
		return why(err)
	}
	defer line.Close()
	// The client of the standard library knows no context.
	hangUp := func() { _ = line.SetDeadline(time.Unix(1, 0)) }
	inTime := context.AfterFunc(ctx, hangUp)
	defer inTime()

	var conn net.Conn = &talk{Conn: line, left: maxTalk}
	if w.Port == PortTLS {
		secure := tls.Client(conn, s.tls(w.Host))
		if err := secure.HandshakeContext(ctx); err != nil {
			return why(err)
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, w.Host)
	if err != nil {
		return whyMail(ctx, err, Refused)
	}
	defer client.Close()
	if err := client.Hello(ownName()); err != nil {
		return whyMail(ctx, err, Refused)
	}
	if w.Port != PortTLS {
		if can, _ := client.Extension("STARTTLS"); !can {
			return NoTLS
		}
		if err := client.StartTLS(s.tls(w.Host)); err != nil {
			return whyMail(ctx, err, NoTLS)
		}
	}
	_, ways := client.Extension("AUTH")
	if err := client.Auth(signIn(w, ways)); err != nil {
		return whyMail(ctx, err, SignInRefused)
	}
	if err := client.Mail(w.From); err != nil {
		return whyMail(ctx, err, SenderRefused)
	}
	if err := client.Rcpt(w.To); err != nil {
		return whyMail(ctx, err, RecipientRefused)
	}
	body, err := client.Data()
	if err != nil {
		return whyMail(ctx, err, Refused)
	}
	if _, err := body.Write(letter(w, m)); err != nil {
		return whyMail(ctx, err, Refused)
	}
	if !inTime() {
		return TimedOut
	}
	// From here on the server has it, whatever comes back and whenever.
	_ = line.SetDeadline(time.Now().Add(cmp.Or(s.checkTime, checkTime)))
	defer context.AfterFunc(console, hangUp)()
	if err := body.Close(); err != nil {
		if said := new(textproto.Error); !errors.As(err, &said) { // it is late, or the line is cut
			return NoAnswer
		}
		return whyMail(ctx, err, Refused)
	}
	_ = line.SetDeadline(time.Now().Add(time.Second))
	_ = client.Quit()
	return nil
}

// whyMail returns refused when the server said no for good, and says that it was the
// server when it only cannot do it now.
func whyMail(ctx context.Context, err error, refused Failure) error {
	var said *textproto.Error
	if errors.As(err, &said) {
		if said.Code >= 400 && said.Code < 500 {
			return ServerError
		}
		// Many servers judge the sender only when they know the recipient, or the message.
		if text := strings.ToLower(said.Msg); refused != SignInRefused && (strings.Contains(text, "sender") || strings.Contains(text, "sendas")) {
			return SenderRefused
		}
		return refused
	}
	if ctx.Err() != nil {
		return TimedOut
	}
	if errors.Is(err, errNoWay) {
		return SignInRefused
	}
	return why(err)
}

var errNoWay = errors.New("no common way to sign in")

// signIn takes PLAIN, which nearly every server has, or LOGIN, the only one of some.
func signIn(w Way, ways string) smtp.Auth {
	offered := strings.Fields(strings.ToUpper(ways))
	for _, way := range offered {
		if way == "PLAIN" {
			return smtp.PlainAuth("", w.User, w.Password, w.Host)
		}
	}
	for _, way := range offered {
		if way == "LOGIN" {
			return loginAuth{w.User, w.Password}
		}
	}
	return noAuth{}
}

type noAuth struct{}

func (noAuth) Start(*smtp.ServerInfo) (string, []byte, error) { return "", nil, errNoWay }
func (noAuth) Next([]byte, bool) ([]byte, error)              { return nil, errNoWay }

type loginAuth struct{ user, password string }

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errNoWay
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(asked []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	question := strings.ToLower(string(asked))
	switch {
	case strings.HasPrefix(question, "user"):
		return []byte(a.user), nil
	case strings.HasPrefix(question, "pass"):
		return []byte(a.password), nil
	}
	return nil, errNoWay
}

func ownName() string {
	if name, err := os.Hostname(); err == nil && len(name) <= maxText && hostName.MatchString(name) {
		return name
	}
	return "localhost"
}

// letter is the whole message. What the owner typed and what a check found stands in it
// only in a form that cannot begin a new line of the head.
func letter(w Way, m Message) []byte {
	var out bytes.Buffer
	_, domain, _ := strings.Cut(w.From, "@")
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	for _, line := range [][2]string{
		{"From", (&mail.Address{Name: "Redgres", Address: w.From}).String()},
		{"To", (&mail.Address{Address: w.To}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Title))},
		{"Date", m.At.Format(time.RFC1123Z)},
		{"Message-ID", fmt.Sprintf("<%s@%s>", hex.EncodeToString(id), domain)},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		out.WriteString(line[0] + ": " + line[1] + "\r\n")
	}
	out.WriteString("\r\n")
	body := quotedprintable.NewWriter(&out)
	_, _ = io.WriteString(body, strings.ReplaceAll(m.Text, "\n", "\r\n")+"\r\n")
	_ = body.Close()
	return out.Bytes()
}

func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}
