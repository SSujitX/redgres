package notify

import (
	"bytes"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRealPostfix hands messages to a real mail server. deploy/tests/mail_server.sh sets
// it up on a throwaway machine, and fills the folder in REDGRES_REAL_MAIL.
func TestRealPostfix(t *testing.T) {
	folder := os.Getenv("REDGRES_REAL_MAIL")
	if folder == "" {
		t.Skip("REDGRES_REAL_MAIL is not set")
	}
	authority, err := os.ReadFile(filepath.Join(folder, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	sender := &Sender{Roots: x509.NewCertPool()}
	if !sender.Roots.AppendCertsFromPEM(authority) {
		t.Fatal("no certificate")
	}
	mailbox := func(port int) Way {
		return Way{
			Kind: Email, Host: "mail.example.com", Port: port, User: "alerts@example.com", Password: "abcd efgh ijkl mnop",
			From: "alerts@example.com", To: "owner@example.com",
		}
	}

	for _, test := range []struct {
		name   string
		change func(*Way)
		want   Failure
	}{
		{"wrong password", func(w *Way) { w.Password = "abcd efgh ijkl mnox" }, SignInRefused},
		{"wrong password on 465", func(w *Way) { w.Port, w.Password = PortTLS, "abcd efgh ijkl mnox" }, SignInRefused},
		{"the sender of somebody else", func(w *Way) { w.From = "somebody@example.com" }, SenderRefused},
		{"nobody has this mailbox", func(w *Way) { w.To = "nobody-here@example.com" }, RecipientRefused},
		{"nobody listens there", func(w *Way) { w.Port = 2525 }, NoConnection},
		{"the certificate of another name", func(w *Way) { w.Host = "another.example.com" }, Certificate},
		{"a name that leads to this server", func(w *Way) { w.Host = "inside.example.com" }, AddressRefused},
	} {
		way := mailbox(587)
		test.change(&way)
		if err := sender.Send(t.Context(), way, down); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", test.name, err, test.want)
		}
	}

	// 587 signs in with PLAIN, 465 with LOGIN.
	box := filepath.Join(folder, "box")
	title, text := "Größe", "Zwölf Prozent sind frei.\n.\n. so begins no end of the message\n\nThe last line."
	for i, port := range []int{587, PortTLS} {
		if err := sender.Send(t.Context(), mailbox(port), Message{Kind: Test, Title: title, Text: text, At: time.Now()}); err != nil {
			t.Fatalf("%d: %v", port, err)
		}
		var arrived [][]byte
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			raw, err := os.ReadFile(box)
			if err != nil {
				t.Fatal(err)
			}
			if arrived = bytes.Split(raw, []byte("From alerts@example.com ")); len(arrived) > i+1 && bytes.HasSuffix(raw, []byte("\n\n")) {
				break
			}
		}
		if len(arrived) != i+2 {
			t.Fatalf("%d: %d messages have arrived, want %d", port, len(arrived)-1, i+1)
		}
		_, letter, _ := bytes.Cut(arrived[i+1], []byte("\n")) // the line of the mailbox itself
		got, err := mail.ReadMessage(bytes.NewReader(letter))
		if err != nil {
			t.Fatal(err)
		}
		subject, err := new(mime.WordDecoder).DecodeHeader(got.Header.Get("Subject"))
		if err != nil || subject != title {
			t.Errorf("%d: subject %q, %v", port, subject, err)
		}
		body, err := io.ReadAll(quotedprintable.NewReader(got.Body))
		if err != nil || string(bytes.TrimRight(body, "\n")) != text {
			t.Errorf("%d: %q, %v", port, body, err)
		}
	}
}
