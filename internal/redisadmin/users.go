package redisadmin

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/platform"
)

// MaxUserPage is the most users that one list has. ListUsers gives as many when nobody asks
// for less.
const MaxUserPage = 500

// UserQuery asks for a part of the users. The zero value is the first page of all of them.
type UserQuery struct {
	Q     string // a part of the name, upper and lower case alike
	After string // Next of the page before
	Limit int
}

type UserList struct {
	Users []User
	// Total is how many there are on all pages.
	Total int
	// Truncated says that more follow, and Next is where they begin.
	Truncated bool
	Next      string
}

type SearchHit struct {
	Name string
}

type SearchResult struct {
	Hits      []SearchHit
	Truncated bool
}

func (s *Service) usernames(ctx context.Context) ([]string, error) {
	if s == nil || s.client == nil {
		return nil, ErrNotConfigured
	}
	names, err := s.client.ACLUsernames(ctx)
	if err != nil {
		return nil, classifyRedisError(err)
	}
	return names, nil
}

// usersNamed reads the rules of these users. Whoever is gone by now is left out.
func (s *Service) usersNamed(ctx context.Context, names ...string) ([]User, error) {
	if s == nil || s.client == nil {
		return nil, ErrNotConfigured
	}
	lines, err := s.client.ACLUserLines(ctx, names...)
	if err != nil {
		return nil, classifyRedisError(err)
	}
	return s.parsed(lines), nil
}

func (s *Service) parsed(lines []string) []User {
	users := make([]User, 0, len(lines))
	for _, line := range lines {
		if u, ok := parseACLLine(line); ok {
			u.Protected = IsProtectedUsername(u.Username, s.adminUser)
			users = append(users, u)
		}
	}
	return users
}

func (s *Service) GetUser(ctx context.Context, username string) (User, error) {
	users, err := s.usersNamed(ctx, username)
	if err != nil {
		return User{}, err
	}
	if len(users) == 0 {
		return User{}, ErrNotFound
	}
	return users[0], nil
}

// ListUsers returns one page of the users, sorted by name. It asks Redis for all names and
// then for the rules of this page.
func (s *Service) ListUsers(ctx context.Context, query UserQuery) (UserList, error) {
	out := UserList{Users: []User{}}
	names, err := s.usernames(ctx)
	if err != nil {
		return out, err
	}
	if needle := strings.ToLower(query.Q); needle != "" {
		names = slices.DeleteFunc(names, func(name string) bool { return !strings.Contains(strings.ToLower(name), needle) })
	}
	slices.Sort(names)
	out.Total = len(names)
	if query.After != "" {
		at, there := slices.BinarySearch(names, query.After)
		if there {
			at++
		}
		names = names[at:]
	}
	limit := query.Limit
	if limit <= 0 || limit > MaxUserPage {
		limit = MaxUserPage
	}
	if len(names) > limit {
		names = names[:limit]
		out.Truncated, out.Next = true, names[limit-1]
	}
	if len(names) == 0 {
		return out, nil
	}
	users, err := s.page(ctx, names, out.Total)
	if err != nil {
		return UserList{Users: []User{}}, err
	}
	out.Users = users
	return out, nil
}

// aclListShare is how many users Redis writes out with ACL LIST in the time of one ACL
// GETUSER: it keeps the finished line of everybody, and puts the other answer together anew,
// which takes half a millisecond with the preset app.
const aclListShare = 20

// page reads the rules of these users, who are some of all.
func (s *Service) page(ctx context.Context, names []string, all int) ([]User, error) {
	if len(names)*aclListShare < all {
		return s.usersNamed(ctx, names...)
	}
	lines, err := s.client.ACLList(ctx)
	if errors.Is(err, ErrTooLarge) {
		return s.usersNamed(ctx, names...)
	}
	if err != nil {
		return nil, classifyRedisError(err)
	}
	return s.parsed(linesOf(lines, names)), nil
}

func (s *Service) Search(ctx context.Context, q string, limit int) (SearchResult, error) {
	names, err := s.usernames(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return IsProtectedUsername(name, s.adminUser) })
	best, more := platform.BestNames(names, q, limit)
	out := SearchResult{Hits: make([]SearchHit, 0, len(best)), Truncated: more}
	for _, name := range best {
		out.Hits = append(out.Hits, SearchHit{Name: name})
	}
	return out, nil
}

// overlapping are the other users that may use keys below this prefix too. Only for this
// Redgres needs the rules of everybody.
func (s *Service) overlapping(ctx context.Context, username, prefix string) ([]string, error) {
	lines, err := s.client.ACLList(ctx)
	if err != nil {
		return nil, classifyRedisError(err)
	}
	others := []string{}
	for _, line := range lines {
		name, rules, ok := cutACLLine(line)
		if !ok || name == username || IsProtectedUsername(name, s.adminUser) {
			continue
		}
		if slices.ContainsFunc(keyPatterns(rules), func(pattern string) bool {
			if glob := strings.IndexAny(pattern, `*?[\`); glob >= 0 {
				pattern = pattern[:glob]
			}
			return strings.HasPrefix(pattern, prefix) || strings.HasPrefix(prefix, pattern)
		}) {
			others = append(others, name)
		}
	}
	slices.Sort(others)
	return others, nil
}
