package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// certificate makes one that signs itself, for these names.
func certificate(t *testing.T, names ...string) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	raw, err := x509.CreateCertificate(rand.Reader, &template, &template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key, Leaf: leaf}}}
}

func roots(t *testing.T, config *tls.Config) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(config.Certificates[0].Leaf)
	return pool
}

// mailServer is a small one that really speaks SMTP and TLS.
type mailServer struct {
	implicit bool          // TLS from the first byte
	noTLS    bool          // does not offer STARTTLS
	auth     string        // what it offers after TLS
	refuse   string        // the command that it answers with 550, or 451 with "later:"
	flood    bool          // never stops talking
	check    time.Duration // before it says that it takes a letter
	hangUp   bool          // instead of saying it

	signedIn, from, to, letter string
	clear                      []string // commands that came before TLS
}

func (m *mailServer) start(t *testing.T, names ...string) *Sender {
	t.Helper()
	config := certificate(t, names...)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			m.talk(conn, config)
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	return &Sender{Roots: roots(t, config), Connect: func(ctx context.Context, _ string, _ bool) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", listener.Addr().String())
	}}
}

func (m *mailServer) talk(conn net.Conn, config *tls.Config) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	secure := m.implicit
	if secure {
		conn = tls.Server(conn, config)
	}
	in := bufio.NewReader(conn)
	say := func(lines ...string) { _, _ = io.WriteString(conn, strings.Join(lines, "\r\n")+"\r\n") }
	read := func() string { line, _ := in.ReadString('\n'); return strings.TrimRight(line, "\r\n") }
	decode := func(text string) string { raw, _ := base64.StdEncoding.DecodeString(text); return string(raw) }
	if m.flood {
		for {
			if _, err := io.WriteString(conn, "220-"+strings.Repeat("x", 900)+"\r\n"); err != nil {
				return
			}
		}
	}
	say("220 mail.example.com ESMTP")
	for {
		line := read()
		if line == "" {
			return
		}
		if !secure {
			m.clear = append(m.clear, line)
		}
		verb := strings.ToUpper(strings.Fields(line)[0])
		switch m.refuse {
		case verb:
			say("550 5.7.1 no, and canary-answer")
			continue
		case "later:" + verb:
			say("451 4.3.0 later")
			continue
		case "sender:" + verb:
			say("553 5.7.1 <redgres@example.com>: Sender address rejected: not owned by user me@example.com")
			continue
		}
		switch verb {
		case "EHLO":
			switch {
			case secure:
				say("250-mail.example.com", "250 AUTH "+m.auth)
			case m.noTLS:
				say("250-mail.example.com", "250 AUTH PLAIN LOGIN")
			default:
				say("250-mail.example.com", "250 STARTTLS")
			}
		case "STARTTLS":
			say("220 go on")
			conn = tls.Server(conn, config)
			in, secure = bufio.NewReader(conn), true
		case "AUTH":
			user, password := "", ""
			if f := strings.Fields(line); f[1] == "PLAIN" {
				parts := strings.Split(decode(f[2]), "\x00")
				user, password = parts[1], parts[2]
			} else {
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				user = decode(read())
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				password = decode(read())
			}
			if password != "right" {
				say("535 5.7.8 wrong")
				continue
			}
			m.signedIn = user
			say("235 ok")
		case "MAIL":
			m.from = line
			say("250 ok")
		case "RCPT":
			m.to = line
			say("250 ok")
		case "DATA":
			say("354 go on")
			var letter strings.Builder
			for text := read(); text != "."; text = read() {
				letter.WriteString(strings.TrimPrefix(text, ".") + "\r\n")
			}
			m.letter = letter.String()
			time.Sleep(m.check)
			if m.hangUp {
				return
			}
			say("250 ok")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func mailWay(port int) Way {
	return Way{Kind: Email, Host: "mail.example.com", Port: port, User: "me@example.com", Password: "right", From: "redgres@example.com", To: "owner@example.com"}
}

func TestEmail(t *testing.T) {
	message := down
	message.Title = "Büro-1: Redis\r\nBcc: other@example.com"
	message.Text = "Redis antwortet nicht. Größe 5 %.\n\n.\n\nWhat to do: restart it, and " + strings.Repeat("long ", 40)
	for _, test := range []struct {
		name   string
		port   int
		server mailServer
	}{
		{"TLS from the start", PortTLS, mailServer{implicit: true, auth: "LOGIN PLAIN"}},
		{"STARTTLS", 587, mailServer{auth: "PLAIN LOGIN XOAUTH2"}},
		{"only LOGIN", 2525, mailServer{auth: "LOGIN XOAUTH2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := test.server
			sender := server.start(t, "mail.example.com")
			if err := sender.Send(t.Context(), mailWay(test.port), message); err != nil {
				t.Fatal(err)
			}
			if server.signedIn != "me@example.com" || server.from != "MAIL FROM:<redgres@example.com>" || server.to != "RCPT TO:<owner@example.com>" {
				t.Errorf("signed in as %q, %s, %s", server.signedIn, server.from, server.to)
			}
			for _, line := range server.clear {
				if !strings.HasPrefix(line, "EHLO ") && line != "STARTTLS" {
					t.Errorf("said in clear: %q", line)
				}
			}
			letter, err := mail.ReadMessage(strings.NewReader(server.letter))
			if err != nil {
				t.Fatal(err)
			}
			if letter.Header.Get("Bcc") != "" {
				t.Error("the title began a line of its own in the head")
			}
			subject, err := new(mime.WordDecoder).DecodeHeader(letter.Header.Get("Subject"))
			if err != nil || subject != "Büro-1: Redis  Bcc: other@example.com" {
				t.Errorf("subject %q, %v", subject, err)
			}
			if letter.Header.Get("From") != `"Redgres" <redgres@example.com>` || letter.Header.Get("To") != "<owner@example.com>" || letter.Header.Get("Date") != "Mon, 28 Dec 2026 14:03:00 +0000" {
				t.Errorf("head %v", letter.Header)
			}
			body, err := io.ReadAll(quotedprintable.NewReader(letter.Body))
			if want := strings.ReplaceAll(message.Text, "\n", "\r\n") + "\r\n"; err != nil || string(body) != want {
				t.Errorf("body %q, %v", body, err)
			}
			for line := range strings.SplitSeq(server.letter, "\r\n") {
				if len(line) > 998 {
					t.Errorf("a line of %d letters", len(line))
				}
			}
		})
	}
}

func TestEmailRefused(t *testing.T) {
	wrong := mailWay(587)
	wrong.Password = "wrong"
	for _, test := range []struct {
		name   string
		server mailServer
		cert   string
		way    Way
		want   Failure
	}{
		{"wrong password", mailServer{auth: "PLAIN"}, "mail.example.com", wrong, SignInRefused},
		{"no way to sign in", mailServer{auth: "XOAUTH2"}, "mail.example.com", mailWay(587), SignInRefused},
		{"no encryption", mailServer{noTLS: true}, "mail.example.com", mailWay(587), NoTLS},
		{"another certificate", mailServer{auth: "PLAIN"}, "other.example.com", mailWay(587), Certificate},
		{"another certificate on 465", mailServer{implicit: true, auth: "PLAIN"}, "other.example.com", mailWay(PortTLS), Certificate},
		{"sender", mailServer{auth: "PLAIN", refuse: "MAIL"}, "mail.example.com", mailWay(587), SenderRefused},
		{"recipient", mailServer{auth: "PLAIN", refuse: "RCPT"}, "mail.example.com", mailWay(587), RecipientRefused},
		{"sender, said late", mailServer{auth: "PLAIN", refuse: "sender:RCPT"}, "mail.example.com", mailWay(587), SenderRefused},
		{"sender, said last", mailServer{auth: "PLAIN", refuse: "sender:DATA"}, "mail.example.com", mailWay(587), SenderRefused},
		{"not now", mailServer{auth: "PLAIN", refuse: "later:RCPT"}, "mail.example.com", mailWay(587), ServerError},
		{"never stops", mailServer{flood: true}, "mail.example.com", mailWay(587), NoConnection},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := test.server
			sender := server.start(t, test.cert)
			err := sender.Send(t.Context(), test.way, down)
			if !errors.Is(err, test.want) || CodeOf(err) != string(test.want) {
				t.Errorf("%v, want %v", err, test.want)
			}
			if server.letter != "" {
				t.Error("the letter went out")
			}
			for _, line := range server.clear {
				if strings.HasPrefix(line, "AUTH") {
					t.Errorf("signed in without encryption: %q", line)
				}
			}
		})
	}
}

// Some look for viruses before they say that they took the mail. It has arrived then, and
// is not sent again a minute later.
func TestEmailServerThatChecksFirst(t *testing.T) {
	server := mailServer{auth: "PLAIN", check: 1500 * time.Millisecond}
	sender := server.start(t, "mail.example.com")
	sender.patience = time.Second
	if err := sender.Send(t.Context(), mailWay(587), down); err != nil || server.letter == "" {
		t.Errorf("%v", err)
	}
	sender.checkTime = 100 * time.Millisecond
	if err := sender.Send(t.Context(), mailWay(587), down); !errors.Is(err, NoAnswer) {
		t.Errorf("%v, want %v", err, NoAnswer)
	}
	// A firewall can cut a line on which nobody says anything, and the letter is there too.
	cut := mailServer{auth: "PLAIN", hangUp: true}
	sender = cut.start(t, "mail.example.com")
	if err := sender.Send(t.Context(), mailWay(587), down); !errors.Is(err, NoAnswer) {
		t.Errorf("%v, want %v", err, NoAnswer)
	}
}

// A server that says nothing costs no more than the time of one message.
func TestEmailSilentServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sender := &Sender{Connect: func(ctx context.Context, _ string, _ bool) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", listener.Addr().String())
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	begun := time.Now()
	if err := sender.Send(ctx, mailWay(587), down); !errors.Is(err, TimedOut) {
		t.Errorf("%v", err)
	}
	if waited := time.Since(begun); waited > 5*time.Second {
		t.Errorf("waited %v", waited)
	}
}
