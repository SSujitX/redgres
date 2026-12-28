package redisadmin

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// What Redis can refuse, as ACL LOG names it.
const (
	RefusedCommand = "command"
	RefusedKey     = "key"
	RefusedChannel = "channel"
	RefusedSignIn  = "auth"
)

const (
	maxRefusals = 20
	// maxNameStart is how much of the name of a refused key or channel is shown.
	maxNameStart = 40
)

// ACLLogEntry is one entry of ACL LOG. Redis keeps 128 of them until it restarts, and
// counts what is repeated within a minute in one.
type ACLLogEntry struct {
	Count    int64
	Reason   string
	InScript bool
	// Object is the refused command, or the full name of the refused key or channel.
	Object   string
	Username string
	// Command is what the program had sent, such as "set" for a refused key.
	Command     string
	First, Last time.Time
}

// Refusal is what Redis refused a user lately, with everything that is alike as one.
type Refusal struct {
	Reason  string
	Command string // empty for a sign-in
	// NameStart is the start of the name of a key or a channel: up to its first colon, and
	// never more than a few letters, because the rest can be a session token.
	NameStart string
	Printable bool
	// BelowPrefix is true for a name that begins with the prefix of the user and was refused
	// all the same. For PSUBSCRIBE that is a pattern that does not stand in the rules: Redis
	// compares patterns letter by letter.
	BelowPrefix bool
	InScript    bool
	Count       int64
	First       time.Time
	Last        time.Time
	// CanAllow is true for a command that is on the allow-list.
	CanAllow bool
}

// Refused lists what Redis refused this user, the latest first. What its present rules
// allow is left out: that was before somebody changed them.
func (s *Service) Refused(ctx context.Context, username string) ([]Refusal, error) {
	user, err := s.GetUser(ctx, username)
	if err != nil {
		return nil, err
	}
	entries, err := s.client.ACLLog(ctx)
	if err != nil {
		return nil, classifyKeyError(err) // a name can be larger than what Redgres takes in
	}
	type kind struct {
		reason, command, name    string
		printable, below, script bool
	}
	found := map[kind]*Refusal{}
	for _, entry := range entries {
		if entry.Username != username || user.allows(entry) || isIntroduction(entry) {
			continue
		}
		k := kind{reason: entry.Reason, printable: true, script: entry.InScript}
		switch entry.Reason {
		case RefusedCommand:
			k.command = strings.ToLower(entry.Object)
		case RefusedKey, RefusedChannel:
			k.command = strings.ToLower(entry.Command)
			k.name, k.printable = nameStart(entry.Object)
			k.below = belowPattern(user.KeyPattern, entry.Object)
		case RefusedSignIn:
		default:
			continue
		}
		have := found[k]
		if have == nil {
			have = &Refusal{Reason: k.reason, Command: k.command, NameStart: k.name, Printable: k.printable, BelowPrefix: k.below, InScript: k.script,
				First: entry.First, Last: entry.Last, CanAllow: k.reason == RefusedCommand && slices.Contains(inspectApp, k.command)}
			found[k] = have
		}
		have.Count += entry.Count
		if entry.First.Before(have.First) {
			have.First = entry.First
		}
		if entry.Last.After(have.Last) {
			have.Last = entry.Last
		}
	}
	out := make([]Refusal, 0, len(found))
	for _, refusal := range found {
		out = append(out, *refusal)
	}
	slices.SortFunc(out, func(a, b Refusal) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(b.Count, a.Count), strings.Compare(a.Command, b.Command), strings.Compare(a.NameStart, b.NameStart))
	})
	return out[:min(len(out), maxRefusals)], nil
}

// isIntroduction is true for the command with which a library tells Redis its own name at every
// connection. It does not wait for a yes, so this is never why an application fails, and it
// would stand above what is.
func isIntroduction(entry ACLLogEntry) bool {
	return entry.Reason == RefusedCommand && strings.EqualFold(entry.Object, "client|setinfo")
}

// allows says whether the present rules of the user would let this through. It knows only
// rules that Redgres makes, so with others it says no.
func (u User) allows(entry ACLLogEntry) bool {
	switch entry.Reason {
	case RefusedCommand:
		command := strings.ToLower(entry.Object)
		container, _, _ := strings.Cut(command, "|")
		return slices.Contains(u.Commands, command) || slices.Contains(u.Commands, container)
	case RefusedKey:
		return belowPattern(u.KeyPattern, entry.Object)
	case RefusedChannel:
		if strings.EqualFold(entry.Command, "psubscribe") {
			return slices.Contains(u.Channels, entry.Object)
		}
		return len(u.Channels) > 0 && belowPattern(u.KeyPattern, entry.Object)
	}
	return false
}

func belowPattern(pattern, name string) bool {
	prefix, err := ownPrefix(pattern)
	return err == nil && strings.HasPrefix(name, prefix)
}

// ownPrefix is "shop:" for the pattern shop:*, the only form that Redgres writes.
func ownPrefix(pattern string) (string, error) {
	if own, err := NormalizePrefix(pattern); err != nil || own != pattern {
		return "", ErrNoPrefix
	}
	return strings.TrimSuffix(pattern, "*"), nil
}

func nameStart(name string) (string, bool) {
	start, cut := name, false
	if at := strings.IndexByte(name, ':'); at >= 0 && at < len(name)-1 {
		start, cut = name[:at+1], true
	}
	if short, was := cutText(start, maxNameStart); was {
		start, cut = short, true
	}
	text, ok := PrintableName(start)
	if cut {
		text += "…"
	}
	return text, ok
}
