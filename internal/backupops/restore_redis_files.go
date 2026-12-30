package backupops

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

var errDump = errors.New("this is not a dump of Redis")

// dumpHead is what a dump says about itself before the first key.
type dumpHead struct {
	version int    // of the form
	redis   string // that wrote it
	used    int64  // bytes of memory that its data took
}

// readDumpHead reads "REDIS0012" and the fields behind it, at most 4 KiB.
func readDumpHead(from io.Reader) (dumpHead, error) {
	r := bufio.NewReader(io.LimitReader(from, 4<<10))
	magic := make([]byte, 9)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic[:5]) != "REDIS" {
		return dumpHead{}, errDump
	}
	version, err := strconv.ParseUint(string(magic[5:]), 10, 16)
	if err != nil || version == 0 {
		return dumpHead{}, errDump
	}
	head := dumpHead{version: int(version), used: -1}
	for {
		code, err := r.ReadByte()
		if err != nil {
			return dumpHead{}, errDump
		}
		if code != 0xfa { // the fields end here
			break
		}
		name, err1 := dumpText(r)
		value, err2 := dumpText(r)
		if err1 != nil || err2 != nil {
			return dumpHead{}, errDump
		}
		switch name {
		case "redis-ver":
			head.redis = strings.ToValidUTF8(value[:min(len(value), 20)], "")
		case "used-mem":
			if head.used, err = strconv.ParseInt(value, 10, 64); err != nil {
				return dumpHead{}, errDump
			}
		}
	}
	if head.used < 0 {
		return dumpHead{}, errDump
	}
	return head, nil
}

// dumpText reads one text of a dump. Redis writes numbers in a short form.
func dumpText(r *bufio.Reader) (string, error) {
	first, err := r.ReadByte()
	if err != nil {
		return "", err
	}
	switch first {
	case 0xc0:
		var n int8
		err = binary.Read(r, binary.LittleEndian, &n)
		return strconv.Itoa(int(n)), err
	case 0xc1:
		var n int16
		err = binary.Read(r, binary.LittleEndian, &n)
		return strconv.Itoa(int(n)), err
	case 0xc2:
		var n int32
		err = binary.Read(r, binary.LittleEndian, &n)
		return strconv.Itoa(int(n)), err
	}
	size := int(first & 0x3f)
	switch first >> 6 {
	case 0:
	case 1:
		low, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		size = size<<8 | int(low)
	default:
		return "", errDump // no field is that long
	}
	text := make([]byte, size)
	_, err = io.ReadFull(r, text)
	return string(text), err
}

// userFile makes a user file: the line of default as this server has it, from its
// ACL LIST, and the users in that of a backup which Redgres could have made. left has
// the names of the others.
func userFile(present string, backup io.Reader) (file string, names []string, left []backupwork.Left, err error) {
	raw, err := io.ReadAll(io.LimitReader(backup, redisadmin.MaxUsersBytes+1))
	if err != nil {
		return "", nil, nil, failed(backupwork.FailedInternal, err)
	}
	if len(raw) > redisadmin.MaxUsersBytes {
		return "", nil, nil, failedf(backupwork.FailedDamaged, "the list of Redis users is too long")
	}
	var lines []string
	for line := range strings.SplitSeq(present, "\n") {
		if strings.HasPrefix(line, "user default ") {
			lines, names = append(lines, line), append(names, "default")
		}
	}
	if len(lines) != 1 {
		return "", nil, nil, failedf(backupwork.FailedRedis, "Redis does not name its user default")
	}
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 2 || fields[0] != "user" {
			return "", nil, nil, failedf(backupwork.FailedDamaged, "this is not a list of Redis users")
		}
		name := fields[1]
		if name == "default" {
			continue
		}
		clean, ok := projectUser(name, fields[2:])
		if !ok {
			left = append(left, backupwork.Left{Kind: "REDIS USER", Name: cutText(name, 100)})
			continue
		}
		if slices.Contains(names, name) {
			return "", nil, nil, failedf(backupwork.FailedDamaged, "the list of Redis users has one twice")
		}
		lines, names = append(lines, clean), append(names, name)
	}
	return strings.Join(lines, "\n") + "\n", names, left, nil
}

var redisHash = regexp.MustCompile(`^#[0-9a-f]{64}$`)

// projectUser accepts the rules of an ACL LIST only when Redgres gives them to a user
// (redisadmin): one password, the keys of one prefix, channels below the same one, and single
// commands from its list. An owner may add a pattern of channels by hand (OPERATIONS.md), so
// each of them is looked at. It writes them again itself, so nothing else comes along.
func projectUser(name string, rules []string) (string, bool) {
	if redisadmin.ValidateUsername(name) != nil || redisadmin.IsProtectedUsername(name, "") {
		return "", false
	}
	allowed := redisadmin.AllowedCommands()
	var state, hash, keys string
	var channels, commands []string
	nothing := false // -@all, before any command
	for _, rule := range rules {
		pattern, isPattern := strings.CutPrefix(rule, "~")
		command, isCommand := strings.CutPrefix(rule, "+")
		switch {
		case (rule == "on" || rule == "off") && state == "":
			state = rule
		case rule == "sanitize-payload" || rule == "resetchannels":
		case rule == "-@all" && !nothing:
			nothing = true
		case redisHash.MatchString(rule) && hash == "":
			hash = rule
		case isPattern && keys == "":
			if normal, err := redisadmin.NormalizePrefix(pattern); err != nil || normal != pattern {
				return "", false
			}
			keys = rule
		case strings.HasPrefix(rule, "&"):
			channels = append(channels, rule)
		case isCommand && nothing && slices.Contains(allowed, command):
			commands = append(commands, rule)
		default:
			return "", false
		}
	}
	if state == "" || hash == "" || keys == "" || len(commands) == 0 {
		return "", false
	}
	below := "&" + strings.TrimSuffix(strings.TrimPrefix(keys, "~"), "*")
	for _, channel := range channels {
		if !strings.HasPrefix(channel, below) {
			return "", false
		}
	}
	line := slices.Concat([]string{"user", name, state, "sanitize-payload", hash, keys, "resetchannels"}, channels, []string{"-@all"}, commands)
	return strings.Join(line, " "), true
}

// cutText shortens foreign text for a page.
func cutText(text string, most int) string {
	if len(text) > most {
		text = text[:most]
	}
	return strings.ToValidUTF8(text, "")
}
