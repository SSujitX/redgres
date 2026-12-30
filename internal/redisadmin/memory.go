package redisadmin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

type ACLSetUserCall struct {
	Username string
	Rules    []string
}

type MemoryClient struct {
	PingErr         error
	InfoErr         error
	InfoText        string
	DBSizeErr       error
	Size            int64
	ACLListErr      error
	ACLListCalls    int
	ACLLines        []string
	ACLSetUserErr   error
	ACLSetUserCalls []ACLSetUserCall
	// ACLSetUserLost does the change and then loses the answer.
	ACLSetUserLost  bool
	ACLDelUserErr   error
	ACLDelUserN     *int64
	ACLDelUserCalls []string
	ACLSaveErr      error
	ACLSaveCalls    int
	ACLFilePath     string
	ACLFileErr      error
	Log             []ACLLogEntry
	LogErr          error
	// Connections are the open ones of each user.
	Connections map[string]int64
	KillErr     error
	KillCalls   []string
	DatabaseErr error
	// OtherDatabases are those beside the database 0, which is MemoryKeys.
	OtherDatabases map[int]*MemoryKeys
	MemoryKeys
}

func (m *MemoryClient) ACLLog(context.Context) ([]ACLLogEntry, error) { return m.Log, m.LogErr }

func (m *MemoryClient) KillUser(_ context.Context, username string) (int64, error) {
	m.KillCalls = append(m.KillCalls, username)
	if m.KillErr != nil {
		return 0, m.KillErr
	}
	ended := m.Connections[username]
	delete(m.Connections, username)
	return ended, nil
}

func (m *MemoryClient) Databases(context.Context) ([]int, error) {
	if m.DatabaseErr != nil {
		return nil, m.DatabaseErr
	}
	out := []int{}
	if len(m.Keys) > 0 {
		out = append(out, 0)
	}
	for number, keys := range m.OtherDatabases {
		if len(keys.Keys) > 0 {
			out = append(out, number)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (m *MemoryClient) InDatabase(number int) (KeyClient, func()) {
	if keys := m.OtherDatabases[number]; keys != nil {
		return keys, func() {}
	}
	return &m.MemoryKeys, func() {}
}

func (m *MemoryClient) ACLSave(ctx context.Context) error {
	m.ACLSaveCalls++
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.ACLSaveErr
}

func (m *MemoryClient) ACLFile(context.Context) (string, error) {
	return m.ACLFilePath, m.ACLFileErr
}

func (m *MemoryClient) Ping(context.Context) error {
	if m.PingErr != nil {
		return m.PingErr
	}
	return nil
}

func (m *MemoryClient) Info(context.Context) (string, error) {
	if m.InfoErr != nil {
		return "", m.InfoErr
	}
	return m.InfoText, nil
}

func (m *MemoryClient) DBSize(context.Context) (int64, error) {
	if m.DBSizeErr != nil {
		return 0, m.DBSizeErr
	}
	return m.Size, nil
}

func (m *MemoryClient) ACLList(context.Context) ([]string, error) {
	m.ACLListCalls++
	if m.ACLListErr != nil {
		return nil, m.ACLListErr
	}
	// As Redis does: a password goes in as >word and is listed as #hash.
	lines := make([]string, len(m.ACLLines))
	for i, line := range m.ACLLines {
		fields := strings.Split(line, " ")
		for j, field := range fields {
			if password, plain := strings.CutPrefix(field, ">"); plain {
				sum := sha256.Sum256([]byte(password))
				fields[j] = "#" + hex.EncodeToString(sum[:])
			}
		}
		lines[i] = strings.Join(fields, " ")
	}
	return lines, nil
}

func (m *MemoryClient) ACLUsernames(ctx context.Context) ([]string, error) {
	lines, err := m.ACLList(ctx)
	names := []string{}
	for _, line := range lines {
		if name, _, ok := cutACLLine(line); ok {
			names = append(names, name)
		}
	}
	return names, err
}

func (m *MemoryClient) ACLUserLines(ctx context.Context, usernames ...string) ([]string, error) {
	lines, err := m.ACLList(ctx)
	return linesOf(lines, usernames), err
}

func (m *MemoryClient) ACLSetUser(ctx context.Context, username string, rules ...string) error {
	if m.ACLSetUserLost {
		m.ACLSetUserLost = false
		if err := m.ACLSetUser(ctx, username, rules...); err != nil {
			return err
		}
		return ErrOutcomeUnknown
	}
	if m.ACLSetUserErr != nil {
		return m.ACLSetUserErr
	}
	copied := append([]string(nil), rules...)
	m.ACLSetUserCalls = append(m.ACLSetUserCalls, ACLSetUserCall{Username: username, Rules: copied})
	if mergeOnOffOnly(m.ACLLines, username, copied) {
		return nil
	}
	if mergePasswordReset(m.ACLLines, username, copied) {
		return nil
	}
	if mergePermissionsUpdate(m.ACLLines, username, copied) {
		return nil
	}
	// "reset" is an order and not a rule: ACL LIST does not show it.
	line := strings.Join(append([]string{"user", username}, slices.DeleteFunc(slices.Clone(copied), func(rule string) bool { return rule == "reset" })...), " ")
	replaced := false
	for i, existing := range m.ACLLines {
		fields := strings.Fields(existing)
		if len(fields) >= 2 && fields[0] == "user" && fields[1] == username {
			m.ACLLines[i] = line
			replaced = true
			break
		}
	}
	if !replaced {
		m.ACLLines = append(m.ACLLines, line)
	}
	return nil
}

func mergeOnOffOnly(lines []string, username string, rules []string) bool {
	if len(rules) != 1 || (rules[0] != "on" && rules[0] != "off") {
		return false
	}
	flag := rules[0]
	for i, existing := range lines {
		fields := strings.Fields(existing)
		if len(fields) < 2 || fields[0] != "user" || fields[1] != username {
			continue
		}
		replaced := false
		for j := 2; j < len(fields); j++ {
			if fields[j] == "on" || fields[j] == "off" {
				fields[j] = flag
				replaced = true
			}
		}
		if !replaced {
			merged := make([]string, 0, len(fields)+1)
			merged = append(merged, fields[0], fields[1], flag)
			merged = append(merged, fields[2:]...)
			fields = merged
		}
		lines[i] = strings.Join(fields, " ")
		return true
	}
	return false
}

func mergePasswordReset(lines []string, username string, rules []string) bool {
	if len(rules) != 2 || rules[0] != "resetpass" || !strings.HasPrefix(rules[1], ">") || rules[1] == ">" {
		return false
	}
	password := rules[1]
	for i, existing := range lines {
		fields := strings.Fields(existing)
		if len(fields) < 2 || fields[0] != "user" || fields[1] != username {
			continue
		}
		kept := make([]string, 0, len(fields)+1)
		kept = append(kept, fields[0], fields[1])
		for _, f := range fields[2:] {
			if f == "nopass" || strings.HasPrefix(f, "#") || strings.HasPrefix(f, ">") || strings.HasPrefix(f, "!") {
				continue
			}
			kept = append(kept, f)
		}
		kept = append(kept, password)
		lines[i] = strings.Join(kept, " ")
		return true
	}
	return false
}

func mergePermissionsUpdate(lines []string, username string, rules []string) bool {
	pattern, channels, cmds, ok := permissionsUpdateGrants(rules)
	if !ok {
		return false
	}
	for i, existing := range lines {
		fields := strings.Fields(existing)
		if len(fields) < 2 || fields[0] != "user" || fields[1] != username {
			continue
		}
		kept := make([]string, 0, 4+len(cmds))
		kept = append(kept, fields[0], fields[1])
		onOff := ""
		passwords := make([]string, 0)
		for _, f := range fields[2:] {
			switch {
			case f == "on" || f == "off":
				if onOff == "" {
					onOff = f
				}
			case f == "nopass" || strings.HasPrefix(f, "#") || strings.HasPrefix(f, ">") || strings.HasPrefix(f, "!"):
				passwords = append(passwords, f)
			}
		}
		if onOff != "" {
			kept = append(kept, onOff)
		}
		kept = append(kept, passwords...)
		kept = append(kept, pattern)
		kept = append(kept, channels...)
		kept = append(kept, "-@all")
		kept = append(kept, cmds...)
		lines[i] = strings.Join(kept, " ")
		return true
	}
	return false
}

func permissionsUpdateGrants(rules []string) (string, []string, []string, bool) {
	if len(rules) > 0 && rules[0] == "clearselectors" {
		rules = rules[1:]
	}
	if len(rules) < 5 || rules[0] != "resetkeys" {
		return "", nil, nil, false
	}
	pattern := ""
	cmds := make([]string, 0)
	channels := make([]string, 0)
	hasResetChannels := false
	hasNoCommands := false
	hasMinusAll := false
	for _, rule := range rules {
		switch {
		case rule == "reset" || rule == "resetpass" || rule == "on" || rule == "off":
			return "", nil, nil, false
		case strings.HasPrefix(rule, ">") && rule != ">":
			return "", nil, nil, false
		case strings.HasPrefix(rule, "~"):
			pattern = rule
		case strings.HasPrefix(rule, "&"):
			channels = append(channels, rule)
		case rule == "resetchannels":
			hasResetChannels = true
		case rule == "nocommands":
			hasNoCommands = true
		case rule == "-@all":
			hasMinusAll = true
		case strings.HasPrefix(rule, "+") && !strings.HasPrefix(rule, "+@"):
			cmds = append(cmds, rule)
		}
	}
	if pattern == "" || !hasResetChannels || !hasNoCommands || !hasMinusAll {
		return "", nil, nil, false
	}
	return pattern, channels, cmds, true
}

func (m *MemoryClient) ACLDelUser(_ context.Context, username string) (int64, error) {
	m.ACLDelUserCalls = append(m.ACLDelUserCalls, username)
	if m.ACLDelUserErr != nil {
		return 0, m.ACLDelUserErr
	}
	if m.ACLDelUserN != nil {
		return *m.ACLDelUserN, nil
	}
	kept := make([]string, 0, len(m.ACLLines))
	found := false
	for _, existing := range m.ACLLines {
		fields := strings.Fields(existing)
		if len(fields) >= 2 && fields[0] == "user" && fields[1] == username {
			found = true
			continue
		}
		kept = append(kept, existing)
	}
	if !found {
		return 0, nil
	}
	m.ACLLines = kept
	return 1, nil
}
