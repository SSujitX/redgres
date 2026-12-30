package redisadmin

import (
	"context"
	"errors"
	"testing"
)

type mutation struct {
	name string
	run  func(context.Context, *Service) (bool, error)
}

func persistMutations() []mutation {
	return []mutation{
		{"create", func(ctx context.Context, s *Service) (bool, error) {
			res, err := s.CreateUser(ctx, "project_b", "project_b", "", "", nil)
			return res.Persisted, err
		}},
		{"update", func(ctx context.Context, s *Service) (bool, error) {
			res, err := s.UpdatePermissions(ctx, "project_a", "project_a", PresetReadOnly, "", nil, nil)
			return res.Persisted, err
		}},
		{"disable", func(ctx context.Context, s *Service) (bool, error) {
			res, err := s.SetEnabled(ctx, "project_a", false)
			return res.Persisted, err
		}},
		{"rotate", func(ctx context.Context, s *Service) (bool, error) {
			res, err := s.RotateUser(ctx, "project_a", false)
			return res.Persisted, err
		}},
		{"delete", func(ctx context.Context, s *Service) (bool, error) {
			return s.DeleteUser(ctx, "project_a")
		}},
	}
}

func TestMutationsSaveACLAndReportOutcome(t *testing.T) {
	for _, m := range persistMutations() {
		for _, tc := range []struct {
			name    string
			saveErr error
			want    bool
		}{
			{"saved", nil, true},
			{"no acl file", errors.New("ERR This Redis instance is not configured to use an ACL file."), false},
		} {
			t.Run(m.name+"/"+tc.name, func(t *testing.T) {
				mem := &MemoryClient{ACLLines: []string{enableACLLine}, ACLSaveErr: tc.saveErr}
				persisted, err := m.run(context.Background(), NewService(mem))
				if err != nil {
					t.Fatalf("a failed save must not hide a live change: %v", err)
				}
				if persisted != tc.want {
					t.Fatalf("persisted = %v want %v", persisted, tc.want)
				}
				if mem.ACLSaveCalls != 1 {
					t.Fatalf("ACL SAVE calls = %d", mem.ACLSaveCalls)
				}
			})
		}
	}
}

func TestRejectedMutationsDoNotSaveACL(t *testing.T) {
	mem := &MemoryClient{ACLLines: []string{enableACLLine}, ACLSetUserErr: errors.New("ERR nope")}
	svc := NewService(mem)
	if _, err := svc.CreateUser(context.Background(), "project_b", "project_b", "", "", nil); err == nil {
		t.Fatal("create succeeded")
	}
	if _, err := svc.RotateUser(context.Background(), "project_a", false); err == nil {
		t.Fatal("rotate succeeded")
	}
	if _, err := svc.DeleteUser(context.Background(), "missing_user"); err == nil {
		t.Fatal("delete succeeded")
	}
	if mem.ACLSaveCalls != 0 {
		t.Fatalf("ACL SAVE calls = %d", mem.ACLSaveCalls)
	}
}

// cancelOnMutate cancels the caller as soon as Redis accepted the change.
type cancelOnMutate struct {
	*MemoryClient
	cancel context.CancelFunc
}

func (c cancelOnMutate) ACLSetUser(ctx context.Context, username string, rules ...string) error {
	err := c.MemoryClient.ACLSetUser(ctx, username, rules...)
	c.cancel()
	return err
}

func TestACLSaveSurvivesCancelledCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mem := &MemoryClient{ACLLines: []string{enableACLLine}}
	res, err := NewService(cancelOnMutate{mem, cancel}).RotateUser(ctx, "project_a", false)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("caller context was not cancelled")
	}
	if !res.Persisted {
		t.Fatal("rotation was not saved after the caller went away")
	}
}

// listOnce fails every look at a user after the first.
type listOnce struct {
	*MemoryClient
	calls *int
}

func (l listOnce) ACLUserLines(ctx context.Context, usernames ...string) ([]string, error) {
	*l.calls++
	if *l.calls > 1 {
		return nil, errors.New("connection lost")
	}
	return l.MemoryClient.ACLUserLines(ctx, usernames...)
}

func TestRotateReturnsPasswordWithoutReadBack(t *testing.T) {
	calls := 0
	mem := &MemoryClient{ACLLines: []string{enableACLLine}}
	res, err := NewService(listOnce{mem, &calls}).RotateUser(context.Background(), "project_a", false)
	if err != nil {
		t.Fatalf("the old password is already gone, so the new one must be returned: %v", err)
	}
	if len(res.Password) != 32 || res.User.Username != "project_a" {
		t.Fatalf("user = %#v password length = %d", res.User, len(res.Password))
	}
}

func TestACLPersistence(t *testing.T) {
	for _, tc := range []struct {
		name string
		svc  *Service
		want string
	}{
		{"file", NewService(&MemoryClient{ACLFilePath: "/data/users.acl"}), ACLPersistenceFile},
		{"memory", NewService(&MemoryClient{}), ACLPersistenceMemory},
		{"error", NewService(&MemoryClient{ACLFileErr: errors.New("NOPERM")}), ACLPersistenceUnknown},
		{"not configured", nil, ACLPersistenceUnknown},
	} {
		if got := tc.svc.ACLPersistence(context.Background()); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}
