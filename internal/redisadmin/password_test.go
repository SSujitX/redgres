package redisadmin

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHasPasswordKnowsTheOneThatWorks(t *testing.T) {
	mem := &MemoryClient{}
	service := NewService(mem)
	created, err := service.CreateUser(context.Background(), "worker", "worker:*", "cache-read-write", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	has := func(username, password string) bool {
		t.Helper()
		got, err := service.HasPassword(context.Background(), username, password)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if !has("worker", created.Password) {
		t.Error("the password of the new user does not count")
	}
	for _, wrong := range []string{"", created.Password + "x", created.Password[1:], strings.ToUpper(created.Password)} {
		if has("worker", wrong) {
			t.Errorf("%q counts as the password", wrong)
		}
	}
	rotated, err := service.RotateUser(context.Background(), "worker", false)
	if err != nil {
		t.Fatal(err)
	}
	if has("worker", created.Password) || !has("worker", rotated.Password) {
		t.Error("after a rotation the new password counts, and the old one does not")
	}
}

// Lines as Redis writes them.
func TestHasPasswordReadsTheHashesOfThisUserOnly(t *testing.T) {
	const of = "#9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08" // "test"
	service := NewService(&MemoryClient{ACLLines: []string{
		"user default on nopass ~* &* +@all",
		"user other on sanitize-payload " + of + " ~other:* resetchannels -@all +ping",
		"user worker off sanitize-payload #0000000000000000000000000000000000000000000000000000000000000000 " + of + " ~worker:* resetchannels -@all +ping",
		"user worker_2 on sanitize-payload ~worker_2:* resetchannels -@all +ping",
	}})
	for username, want := range map[string]bool{"other": true, "worker": true, "worker_2": false, "default": false} {
		if got, err := service.HasPassword(context.Background(), username, "test"); err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", username, got, err, want)
		}
	}
	if _, err := service.HasPassword(context.Background(), "work", "test"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a user that does not exist: %v", err)
	}
	if _, err := NewService(&MemoryClient{ACLListErr: ErrUnavailable}).HasPassword(context.Background(), "worker", "test"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Redis is away: %v", err)
	}
}

func TestMaskedProjectConnectionURL(t *testing.T) {
	if got := MaskedProjectConnectionURL(true, "redis.example.com:6379", "worker"); got != "rediss://worker:********@redis.example.com:6379/0" {
		t.Error(got)
	}
	if got := MaskedProjectConnectionURL(false, "127.0.0.1:6380", "wor:ker"); got != "redis://wor%3Aker:********@127.0.0.1:6380/0" {
		t.Error(got)
	}
}
