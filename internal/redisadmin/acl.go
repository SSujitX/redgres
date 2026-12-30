package redisadmin

import (
	"slices"
	"strings"
)

type User struct {
	Username     string   `json:"username"`
	Enabled      bool     `json:"enabled"`
	KeyPattern   string   `json:"key_pattern"`
	Preset       string   `json:"preset"`
	QueueKind    string   `json:"queue_kind,omitempty"`
	Protected    bool     `json:"protected"`
	RuleFidelity string   `json:"rule_fidelity"`
	Commands     []string `json:"commands"`
	Categories   []string `json:"categories"`
	// Channels are the patterns of the channels it may use, without the "&".
	Channels []string `json:"channels"`
	// ByHand are rules as Redis writes them that Redgres would not have made. A change of
	// the permissions takes them away.
	ByHand []string `json:"by_hand"`
}

func IsProtectedUsername(username, adminUsername string) bool {
	switch strings.ToLower(username) {
	case "default", "admin", "redact_admin":
		return true
	}
	if adminUsername != "" && strings.EqualFold(username, adminUsername) {
		return true
	}
	return false
}

// aclTokens splits a line of ACL LIST. A selector, (~x:* +get), is one token.
func aclTokens(line string) []string {
	var out []string
	open := false
	for _, field := range strings.Fields(line) {
		if open {
			out[len(out)-1] += " " + field
		} else {
			out = append(out, field)
			open = strings.HasPrefix(field, "(")
		}
		if open && strings.HasSuffix(field, ")") {
			open = false
		}
	}
	return out
}

func parseACLLine(line string) (User, bool) {
	fields := aclTokens(line)
	if len(fields) < 2 || fields[0] != "user" || fields[1] == "" {
		return User{}, false
	}
	u := User{
		Username:     fields[1],
		KeyPattern:   "",
		Enabled:      false,
		Preset:       PresetCustom,
		RuleFidelity: RuleExact,
		Commands:     []string{},
		Categories:   []string{},
		Channels:     []string{},
		ByHand:       []string{},
		Protected:    IsProtectedUsername(fields[1], ""),
	}
	limited := false
	sawMinusAll := false
	sawKeyPattern := false
	var cmds, cats, foreign []string
	for _, f := range fields[2:] {
		switch {
		case f == "on":
			u.Enabled = true
		case f == "off":
			u.Enabled = false
		case f == "nopass":
			continue
		// Redis 8.2/8.8 ACL LIST adds sanitize-payload to every user and keeps
		// resetchannels/resetkeys/nocommands after idempotent resets. None of
		// them change key/command/channel fidelity for exact +cmd allow-lists,
		// so they must not degrade preset inference to custom/limited.
		case f == "sanitize-payload" || f == "resetchannels" || f == "resetkeys" || f == "nocommands":
			continue
		case strings.HasPrefix(f, "#") || strings.HasPrefix(f, "!") || strings.HasPrefix(f, ">"):
			continue
		case f == "allkeys":
			if !takeKeyPattern(&u, &sawKeyPattern, "*") {
				limited = true
			}
			foreign = append(foreign, f)
		case strings.HasPrefix(f, "~"):
			if !takeKeyPattern(&u, &sawKeyPattern, strings.TrimPrefix(f, "~")) {
				limited = true
				foreign = append(foreign, f)
			} else if own, err := NormalizePrefix(u.KeyPattern); err != nil || own != u.KeyPattern {
				foreign = append(foreign, f)
			}
		case strings.HasPrefix(f, "+") && !strings.HasPrefix(f, "+@"):
			command := strings.ToLower(strings.TrimPrefix(f, "+"))
			cmds = append(cmds, command)
			if !onAllowList[command] {
				foreign = append(foreign, f)
			}
		case strings.HasPrefix(f, "+@"):
			limited = true
			cats = append(cats, strings.ToLower(strings.TrimPrefix(f, "+")))
			foreign = append(foreign, f)
		case f == "-@all":
			if sawMinusAll {
				limited = true
			}
			sawMinusAll = true
		case strings.HasPrefix(f, "-@"):
			limited = true
			cats = append(cats, strings.ToLower(strings.TrimPrefix(f, "-")))
			foreign = append(foreign, f)
		case strings.HasPrefix(f, "&"):
			u.Channels = append(u.Channels, strings.TrimPrefix(f, "&"))
		case f == "allchannels":
			u.Channels = append(u.Channels, "*")
		default: // %R~x, selectors, -command, and what a later Redis may add
			limited = true
			foreign = append(foreign, f)
		}
	}
	cmds = uniqueSorted(cmds)
	if len(cmds) > maxACLCommands {
		cmds = cmds[:maxACLCommands]
		limited = true
	}
	u.Commands = cmds
	u.Categories = uniqueSorted(cats)
	own := channelsFor(u.KeyPattern, cmds)
	for _, channel := range u.Channels {
		if !slices.Contains(own, channel) {
			foreign = append(foreign, "&"+channel)
		}
	}
	if !equalSet(own, u.Channels) {
		limited = true
	}
	if !u.Protected {
		u.ByHand = append(u.ByHand, foreign...)
	}
	if limited || len(u.Categories) > 0 {
		u.RuleFidelity = RuleLimited
		u.Preset = PresetCustom
		return u, true
	}
	spec := inferPreset(u.Commands)
	u.Preset = spec.preset
	u.QueueKind = spec.queueKind
	u.RuleFidelity = RuleExact
	return u, true
}

// cutACLLine takes the name from a line of ACL LIST and leaves its rules.
func cutACLLine(line string) (username, rules string, ok bool) {
	rest, ok := strings.CutPrefix(line, "user ")
	if !ok {
		return "", "", false
	}
	username, rules, _ = strings.Cut(rest, " ")
	return username, rules, username != ""
}

// keyPatterns are the patterns of all keys that these rules name, also with less than full
// rights and in a selector.
func keyPatterns(rules string) []string {
	var out []string
	for rule := range strings.FieldsSeq(rules) {
		rule = strings.TrimPrefix(rule, "(")
		if rule == "allkeys" {
			out = append(out, "*")
		} else if start, pattern, ok := strings.Cut(rule, "~"); ok && (start == "" || start[0] == '%') {
			out = append(out, strings.TrimSuffix(pattern, ")"))
		}
	}
	return out
}

func takeKeyPattern(u *User, saw *bool, pattern string) bool {
	if *saw {
		return false
	}
	*saw = true
	u.KeyPattern = pattern
	return true
}
