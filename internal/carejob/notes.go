package carejob

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/servercare"
)

// What a release says about itself comes from GitHub. The program itself comes from
// there too, so the text is as trustworthy as that, but it is read like the text of a
// stranger: with limits, never as HTML, and with no way out to another website.

const (
	releaseList   = "https://api.github.com/repos/SSujitX/redgres/releases?per_page=30"
	releasesAsked = 30

	maxNoteBody = 64 << 10 // of one release; the list of its commits comes later
	maxNoteLine = 4 << 10
	maxNoteText = 1200 // letters of one item
	// Both count what stands in the file of the state.
	maxNotesOfOne = 40 << 10
	maxNotesOfAll = 96 << 10
)

// withNotes takes this version for the newest one and asks what it and the ones
// before it say. Without an answer it keeps what was known.
func (j *Job) withNotes(ctx context.Context, known servercare.Release, latest string) servercare.Release {
	known.Latest, known.Failed = latest, ""
	body, err := j.sys.Get(ctx, releaseList)
	if err == nil {
		err = readReleases(&known, body)
	}
	if err != nil {
		j.log.Warn("the notes of the releases are not known", "error", err)
		if known.Notes == nil {
			known.Notes = []servercare.ReleaseNotes{}
		}
	}
	known.Settle(known.Installed)
	return known
}

// readReleases fills in the notes that are for the owner of this server.
func readReleases(r *servercare.Release, body []byte) error {
	var list []struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Published  string `json:"published_at"`
		Body       string `json:"body"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return errors.New("GitHub sent no list of releases")
	}
	notes, older := []servercare.ReleaseNotes{}, false
	for _, release := range list {
		version := strings.TrimPrefix(release.Tag, "v")
		if release.Draft || release.Prerelease || !plainVersion.MatchString(version) {
			continue
		}
		if !r.Wants(version) {
			older = older || !servercare.Newer(version, r.Installed)
			continue
		}
		n := readNotes(release.Body)
		n.Version = version
		if at, err := time.Parse(time.RFC3339, release.Published); err == nil {
			n.At = at.UTC()
		}
		notes = append(notes, n)
	}
	slices.SortStableFunc(notes, func(a, b servercare.ReleaseNotes) int {
		return servercare.CompareVersions(b.Version, a.Version)
	})
	notes = slices.CompactFunc(notes, func(a, b servercare.ReleaseNotes) bool { return a.Version == b.Version })
	// The list ends before it comes to the version that runs here.
	known := older || slices.ContainsFunc(notes, func(n servercare.ReleaseNotes) bool { return n.Version == r.Installed })
	r.NotesCut = len(list) >= releasesAsked && !known
	var cut bool
	r.Notes, cut = fitNotes(notes)
	r.NotesCut = r.NotesCut || cut
	return nil
}

// fitNotes keeps the state small. What the owner has to know before an upgrade goes
// last, and the newest release stays whole.
func fitNotes(notes []servercare.ReleaseNotes) (kept []servercare.ReleaseNotes, cut bool) {
	size := 0
	for _, n := range notes {
		size += jsonSize(n)
	}
	for i := len(notes) - 1; i > 0 && size > maxNotesOfAll; i-- {
		n := &notes[i]
		size -= jsonSize(*n)
		before := len(n.Sections)
		n.Sections = slices.DeleteFunc(n.Sections, func(s servercare.NoteSection) bool { return s.Kind != servercare.NoteUpgrade })
		n.Cut = n.Cut || len(n.Sections) < before
		size += jsonSize(*n)
	}
	for len(notes) > 1 && size > maxNotesOfAll {
		size -= jsonSize(notes[len(notes)-1])
		notes, cut = notes[:len(notes)-1], true
	}
	return notes, cut
}

func jsonSize(value any) int {
	body, _ := json.Marshal(value)
	return len(body)
}

var (
	noteHeading = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)[ \t]*#*$`)
	noteRule    = regexp.MustCompile(`^ {0,3}(?:-[ \t]*){3,}$`)
	noteItem    = regexp.MustCompile(`^[ \t]*[-*+][ \t]+(.*)$`)
	onlyLink    = regexp.MustCompile(`^\[[^\[\]]*\]\([^()]*\)$`)

	noteKinds = map[string]servercare.NoteKind{
		"upgrade notes": servercare.NoteUpgrade,
		"added":         servercare.NoteAdded,
		"changed":       servercare.NoteChanged,
		"fixed":         servercare.NoteFixed,
		"security":      servercare.NoteSecurity,
		"removed":       servercare.NoteRemoved,
	}
)

// readNotes reads the form that the release script writes: a paragraph, then sections
// with lists. It ends at the first thing that is not a part of it, such as the list of
// commits. A text without any known section gives nothing.
func readNotes(body string) (n servercare.ReleaseNotes) {
	half := len(body) > maxNoteBody
	if half {
		// The last line may be half a line.
		body = body[:strings.LastIndexByte(body[:maxNoteBody], '\n')+1]
	}
	var (
		kind    servercare.NoteKind
		summary []string
		text    strings.Builder // the item that is being read
		open    bool            // the next line can go on with it
		fenced  bool
		room    = maxNotesOfOne
	)
	end := func() {
		raw := strings.TrimSpace(text.String())
		text.Reset()
		open = false
		if raw == "" || kind == "" {
			return
		}
		item, cut := marked(raw)
		if len(item) == 0 {
			return
		}
		if room -= jsonSize(item); room < 0 {
			n.Cut = true
			return
		}
		n.Cut = n.Cut || cut
		at := slices.IndexFunc(n.Sections, func(s servercare.NoteSection) bool { return s.Kind == kind })
		if at < 0 {
			at = len(n.Sections)
			n.Sections = append(n.Sections, servercare.NoteSection{Kind: kind})
		}
		n.Sections[at].Items = append(n.Sections[at].Items, item)
	}
	add := func(line string) {
		if text.Len() > 0 {
			text.WriteByte(' ')
		}
		text.WriteString(line)
	}
	blank := false
lines:
	for line := range strings.Lines(body) {
		line = strings.TrimRight(line, "\r\n\t ")
		if len(line) > maxNoteLine {
			line, n.Cut = strings.ToValidUTF8(line[:maxNoteLine], ""), true
		}
		words := strings.TrimSpace(line)
		wasBlank := blank
		blank = words == ""
		if strings.HasPrefix(words, "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			// A command of an item. It stays one, whatever is in it.
			if words != "" && kind != "" {
				add("`` " + strings.ReplaceAll(words, "``", "") + " ``")
			}
			continue
		}
		heading := noteHeading.FindStringSubmatch(line)
		switch {
		case heading != nil:
			end()
			known, ok := noteKinds[strings.ToLower(heading[1])]
			if !ok {
				half = false
				break lines
			}
			kind = known
		case noteRule.MatchString(line), strings.HasPrefix(strings.ToLower(words), "<details"):
			// What is missing are commits, and no notes.
			half = false
			break lines
		case kind == "":
			// Only the first paragraph.
			if words != "" && (len(summary) == 0 || !wasBlank) && len(summary) < 100 {
				summary = append(summary, words)
			} else if words != "" {
				blank = true
			}
		case words == "":
			open = open && text.Len() > 0
		case noteItem.MatchString(line):
			end()
			add(noteItem.FindStringSubmatch(line)[1])
			open = true
		case open && (!wasBlank || line != strings.TrimLeft(line, " \t")):
			add(words)
		default:
			// A paragraph of its own. What an owner has to know may stand in one.
			end()
			if kind == servercare.NoteUpgrade && !onlyLink.MatchString(words) {
				add(words)
				open = true
			} else if !onlyLink.MatchString(words) {
				n.Cut = true
			}
		}
	}
	end()
	if len(n.Sections) == 0 {
		return servercare.ReleaseNotes{}
	}
	var cut bool
	n.Summary, cut = marked(strings.Join(summary, " "))
	n.Cut = n.Cut || cut || half
	return n
}

var (
	noteLink = regexp.MustCompile(`^!?\[([^\[\]]{1,300})\]\(<?([^()<>\s]{1,300})>?(?:[ \t]+"[^"]*")?\)`)
	// Nothing in it needs decoding, so nothing in it means something else to a browser.
	ownLink  = regexp.MustCompile(`^https://(?:github\.com/SSujitX/redgres|redgres\.com)(?:/[A-Za-z0-9._~/-]*)?(?:\?[A-Za-z0-9._~=&-]*)?(?:#[A-Za-z0-9._~-]*)?$`)
	dotsOnly = regexp.MustCompile(`/\.{1,2}(?:[/?#]|$)`)
)

// marked splits one text into pieces that are plain, bold, code or a link to Redgres.
// Every other mark stays the text that it is.
func marked(text string) (spans []servercare.Span, cut bool) {
	letters := 0
	put := func(s string, look servercare.Span) {
		if s = visible(s); s == "" || cut {
			return
		}
		if n := utf8.RuneCountInString(s); letters+n > maxNoteText {
			s, cut = strings.TrimRight(string([]rune(s)[:maxNoteText-letters]), " ")+" …", true
		} else {
			letters += n
		}
		look.Text = s
		if last := len(spans) - 1; last >= 0 && spans[last].Bold == look.Bold && spans[last].Code == look.Code && spans[last].Link == look.Link {
			spans[last].Text += s
			return
		}
		spans = append(spans, look)
	}
	var read func(s string, look servercare.Span)
	read = func(s string, look servercare.Span) {
		var word strings.Builder
		flush := func() { put(word.String(), look); word.Reset() }
		for len(s) > 0 && !cut {
			switch {
			case s[0] == '\\' && len(s) > 1 && s[1] < utf8.RuneSelf && unicode.In(rune(s[1]), unicode.P, unicode.S):
				word.WriteByte(s[1])
				s = s[2:]
				continue
			case s[0] == '`':
				ticks := s[:len(s)-len(strings.TrimLeft(s, "`"))]
				if inside, rest, ok := strings.Cut(s[len(ticks):], ticks); ok && !strings.HasPrefix(rest, "`") {
					flush()
					code := look
					code.Code = true
					put(strings.TrimSpace(inside), code)
					s = rest
					continue
				}
				word.WriteString(ticks)
				s = s[len(ticks):]
				continue
			case strings.HasPrefix(s, "**") && !look.Bold:
				if inside, rest, ok := strings.Cut(s[2:], "**"); ok && strings.TrimSpace(inside) != "" {
					flush()
					bold := look
					bold.Bold = true
					read(inside, bold)
					s = rest
					continue
				}
			case (s[0] == '[' || strings.HasPrefix(s, "![")) && look.Link == "":
				if m := noteLink.FindStringSubmatch(s); m != nil {
					flush()
					link := look
					if s[0] == '[' && ownLink.MatchString(m[2]) && !dotsOnly.MatchString(m[2]) {
						link.Link = m[2]
					}
					read(m[1], link)
					s = s[len(m[0]):]
					continue
				}
			}
			word.WriteByte(s[0])
			s = s[1:]
		}
		flush()
	}
	read(text, servercare.Span{})
	return spans, cut
}

// visible leaves out what cannot be seen, or what turns the text around it.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == utf8.RuneError || !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)
}
