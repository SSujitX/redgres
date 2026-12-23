package redisadmin

import (
	"testing"
)

func TestGeneratePasswordEntropy(t *testing.T) {
	pw, err := GeneratePassword()
	if err != nil {
		t.Fatal(err)
	}
	if len(pw) != 32 {
		t.Fatalf("password length = %d", len(pw))
	}
	pw2, err := GeneratePassword()
	if err != nil {
		t.Fatal(err)
	}
	if pw == pw2 {
		t.Fatal("passwords must be unique")
	}
}

func TestProjectConnectionURL(t *testing.T) {
	if got := ProjectConnectionURL(true, "redis.example.com:6380", "project_a", "p@ss:word/x"); got != "rediss://project_a:p%40ss%3Aword%2Fx@redis.example.com:6380/0" {
		t.Fatalf("with TLS: %s", got)
	}
	if got := ProjectConnectionURL(false, "127.0.0.1:6380", "project_a", "secret"); got != "redis://project_a:secret@127.0.0.1:6380/0" {
		t.Fatalf("without TLS: %s", got)
	}
}
