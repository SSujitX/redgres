package carejob

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/SSujitX/redgres/internal/servercare"
)

func versions(r servercare.Release) string {
	var list []string
	for _, n := range r.Notes {
		list = append(list, n.Version)
	}
	return strings.Join(list, " ")
}

// said writes an item the way it was marked, so that a test can read it.
func asMarked(spans []servercare.Span) string {
	var b strings.Builder
	for _, s := range spans {
		text := s.Text
		if s.Code {
			text = "`" + text + "`"
		}
		if s.Bold {
			text = "**" + text + "**"
		}
		if s.Link != "" {
			text = "[" + text + "](" + s.Link + ")"
		}
		b.WriteString(text)
	}
	return b.String()
}

func section(n servercare.ReleaseNotes, kind servercare.NoteKind) (items []string) {
	for _, s := range n.Sections {
		if s.Kind == kind {
			for _, item := range s.Items {
				items = append(items, asMarked(item))
			}
		}
	}
	return items
}

func releaseText(t *testing.T, version string) string {
	t.Helper()
	body, err := os.ReadFile("testdata/release-" + version + ".md")
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// The text of 1.3.0 as GitHub sends it.
func TestNotesOfARealRelease(t *testing.T) {
	n := readNotes(releaseText(t, "1.3.0"))
	if n.Cut || n.Summary != nil {
		t.Errorf("cut %v, summary %+v", n.Cut, n.Summary)
	}
	for kind, want := range map[servercare.NoteKind]int{
		servercare.NoteUpgrade: 12, servercare.NoteAdded: 23, servercare.NoteSecurity: 6, servercare.NoteFixed: 23, servercare.NoteChanged: 0,
	} {
		if got := len(section(n, kind)); got != want {
			t.Errorf("%s: %d items, want %d", kind, got, want)
		}
	}
	notes := section(n, servercare.NoteUpgrade)
	if want := "run the `redis-acl-persist` command that the update prints. Redis restarts for a few seconds."; !strings.HasSuffix(notes[0], want) {
		t.Errorf("%s", notes[0])
	}
	if want := "([BACKUP_RECOVERY.md](https://github.com/SSujitX/redgres/blob/v1.3.0/docs/BACKUP_RECOVERY.md))."; !strings.HasSuffix(notes[2], want) {
		t.Errorf("%s", notes[2])
	}
	if want := "only after **Rotate**."; !strings.HasSuffix(notes[4], want) {
		t.Errorf("%s", notes[4])
	}
	if all := fmt.Sprint(n); strings.Contains(all, "GitHub Actions are pinned") || strings.Contains(all, "umask") {
		t.Error("a section that nobody asked for is in it")
	}
	if size := jsonSize(n); size > maxNotesOfOne {
		t.Errorf("%d bytes", size)
	}
}

// The same release in the form of scripts/changelog.py, with a summary and all its commits:
//
//	changelog.py notes 1.3.0 v1.3.0 v1.2.3
func TestNotesOfTheReleaseScript(t *testing.T) {
	body := releaseText(t, "1.3.0-script")
	n := readNotes(body)
	if len(body) <= maxNoteBody || n.Cut {
		t.Errorf("%d bytes, cut %v: only commits are missing", len(body), n.Cut)
	}
	if got := asMarked(n.Summary); !strings.HasPrefix(got, "A new console for PostgreSQL, Redis and the server") || !strings.HasSuffix(got, "It runs on seven Linux systems.") {
		t.Errorf("%s", got)
	}
	// Every item of the text is there, and nothing of what follows.
	text, _, _ := strings.Cut(body, "<details>")
	wanted, got := strings.Count(text, "\n- "), 0
	for _, s := range n.Sections {
		got += len(s.Items)
	}
	if got != wanted || got < 60 {
		t.Errorf("%d items, want %d", got, wanted)
	}
	for kind, title := range map[servercare.NoteKind]string{
		servercare.NoteUpgrade: "Upgrade notes", servercare.NoteAdded: "Added", servercare.NoteChanged: "Changed", servercare.NoteFixed: "Fixed", servercare.NoteSecurity: "Security", servercare.NoteRemoved: "Removed",
	} {
		_, part, _ := strings.Cut(text, "\n### "+title+"\n")
		part, _, _ = strings.Cut(part, "\n### ")
		if got, want := len(section(n, kind)), strings.Count(part, "\n- "); got != want {
			t.Errorf("%s: %d items, want %d", title, got, want)
		}
	}
	for _, s := range n.Sections {
		for _, item := range s.Items {
			if raw := asMarked(item); !strings.Contains(text, "\n- "+raw+"\n") {
				t.Errorf("not what the release says: %s", raw)
			}
		}
	}

	// When a section itself does not fit, the page has to say so.
	if n := readNotes("### Added\n" + strings.Repeat("- one of very many changes\n", maxNoteBody/20)); !n.Cut {
		t.Error("half a list is taken for the whole one")
	}
}

func TestNotesInAnOlderForm(t *testing.T) {
	for _, body := range []string{releaseText(t, "1.2.3"), "", "Only a sentence.", "## What's Changed\n* All of it by @somebody"} {
		if n := readNotes(body); n.Sections != nil || n.Summary != nil || n.Cut {
			t.Errorf("%.40q: %+v", body, n)
		}
	}
}

func TestNotesInTheAgreedForm(t *testing.T) {
	n := readNotes(strings.ReplaceAll(`Redgres says before an upgrade
what changes. It is **quiet**.

Not the summary any more.

### Upgrade notes
- Run `+"`redgres terminal on`"+` once,
  and again after that.

  Its second paragraph.
- Then:
  `+"```bash"+`
  sudo systemctl restart redgres
  ### not a heading
  `+"```"+`

A paragraph that nobody put into the list.
### Added
* One
- Two
  - Nested
### Fixed
- Three

[All commits](https://github.com/SSujitX/redgres/compare/v1.3.0...v1.4.0)

### added
- Late

<details>
<summary><b>All 134 commits since 1.3.0</b></summary>

### Removed
- never
</details>

### Install
`, "\n", "\r\n"))
	if got := asMarked(n.Summary); got != "Redgres says before an upgrade what changes. It is **quiet**." {
		t.Errorf("summary: %s", got)
	}
	for kind, want := range map[servercare.NoteKind]string{
		servercare.NoteUpgrade: "Run `redgres terminal on` once, and again after that. Its second paragraph.|Then: `sudo systemctl restart redgres` `### not a heading`|A paragraph that nobody put into the list.",
		servercare.NoteAdded:   "One|Two|Nested|Late",
		servercare.NoteFixed:   "Three",
		servercare.NoteRemoved: "",
	} {
		if got := strings.Join(section(n, kind), "|"); got != want {
			t.Errorf("%s: %s", kind, got)
		}
	}
	if n.Cut {
		t.Error("nothing is missing")
	}
	for _, end := range []string{"---", "- - -", "<DETAILS open>", "### Install", "## Anything"} {
		n := readNotes("### Fixed\n- One\n\n" + end + "\n- Two\n### Added\n- Three")
		if got := strings.Join(section(n, servercare.NoteFixed), "|"); got != "One" || len(n.Sections) != 1 {
			t.Errorf("%s: %+v", end, n)
		}
	}
}

func TestMarked(t *testing.T) {
	repo := "https://github.com/SSujitX/redgres"
	for in, want := range map[string]string{
		"**Open to others**: `a ** b` and ``c`d``":          "**Open to others**: `a ** b` and `c`d`",
		"[Docs](" + repo + "/blob/v1/docs/API.md#care)":     "[Docs](" + repo + "/blob/v1/docs/API.md#care)",
		"**[Notes](https://redgres.com/changelog/)**":       "[**Notes**](https://redgres.com/changelog/)",
		"[`code`](" + repo + "/compare/v1.3.0...v1.4.0)":    "[`code`](" + repo + "/compare/v1.3.0...v1.4.0)",
		"[CI](" + repo + "/blob/master/.github/workflows)":  "[CI](" + repo + "/blob/master/.github/workflows)",
		`\*\*not bold\*\* \[x](y)`:                          "**not bold** [x](y)",
		"half **bold and `half code":                        "half **bold and `half code",
		"a snake_case __name__ and *this*":                  "a snake_case __name__ and *this*",
		"<b onclick=alert(1)>x</b> &lt;img&gt;":             "<b onclick=alert(1)>x</b> &lt;img&gt;",
		"![a picture](https://evil.example/p.png) after":    "a picture after",
		"a\u202eb\u200bc\x1b[31md\x00\u00a0e\ufefff\u2028g": "abc[31md ef g",
		"broken \xff\xfe text":                              "broken  text",
		"****":                                              "****",
		"[](" + repo + ")":                                  "[](" + repo + ")",
	} {
		if spans, cut := marked(in); asMarked(spans) != want || cut {
			t.Errorf("%q: %q", in, asMarked(spans))
		}
	}
	// The text stays, the way out does not.
	for _, link := range []string{
		"javascript:alert(1)", "http://github.com/SSujitX/redgres", "https://evil.example/", "//evil.example", "/logout",
		"https://github.com/SSujitX/redgres-evil", "https://github.com/SSujitX/redgres.evil", "https://github.com/evil/redgres",
		"https://github.com/SSujitX/redgres/../../evil/x", "https://github.com/SSujitX/redgres/a/./b", "https://github.com/SSujitX/redgres/..",
		"https://github.com/SSujitX/redgres/%2e%2e/%2e%2e/evil", `https://github.com/SSujitX/redgres\..\..\evil`,
		"https://redgres.com.evil.example/", "https://redgres.com@evil.example/", "https://redgres.com:8443/", "https://evil.redgres.com/",
		"https://redgres.com/?next=https://evil.example/", "HTTPS://REDGRES.COM/", "https://redgres.com/#\u202e",
	} {
		spans, _ := marked("go [there](" + link + ") now")
		for _, s := range spans {
			if s.Link != "" {
				t.Errorf("%q leads to %s", link, s.Link)
			}
		}
		if !strings.HasPrefix(asMarked(spans), "go ") {
			t.Errorf("%q: %q", link, asMarked(spans))
		}
	}
}

func TestHostileNotesStaySmall(t *testing.T) {
	long := strings.Repeat("a", 3000)
	for name, body := range map[string]string{
		"one item":        "### Fixed\n- " + long,
		"one line":        "### Fixed\n- " + strings.Repeat("ab ", 1<<20),
		"many items":      "### Fixed\n" + strings.Repeat("- a\n", 1<<18),
		"many marks":      "### Fixed\n" + strings.Repeat("- "+strings.Repeat("**a**b", 500)+"\n", 60),
		"many brackets":   "### Fixed\n- " + strings.Repeat("[", 1<<16) + strings.Repeat("](x)", 1<<14),
		"many ticks":      "### Fixed\n- " + strings.Repeat("` `` ", 1<<14),
		"escaped by JSON": "### Fixed\n" + strings.Repeat("- "+strings.Repeat("<", 1000)+"\n", 60),
		"long summary":    strings.Repeat(long+"\n", 30) + "\n### Fixed\n- a",
		"an open fence":   "### Upgrade notes\n```\n" + strings.Repeat(long+"\n", 40),
	} {
		n := readNotes(body)
		if size := jsonSize(n); size > maxNotesOfOne+12<<10 || !n.Cut && n.Sections != nil {
			t.Errorf("%s: %d bytes, cut %v", name, size, n.Cut)
		}
		for _, s := range n.Sections {
			for _, item := range s.Items {
				if text := asMarked(item); strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) {
					t.Errorf("%s: %q", name, text)
				}
			}
		}
	}
	// A line that is cut in the middle of a letter.
	if n := readNotes("### Fixed\n- " + strings.Repeat("ä", 3000)); !strings.HasPrefix(section(n, servercare.NoteFixed)[0], "ää") {
		t.Error("nothing is left of a long line")
	}
}

type published struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Published  any    `json:"published_at"`
	Body       string `json:"body"`
}

func releases(t *testing.T, list ...published) string {
	t.Helper()
	body, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestReleasesBetween(t *testing.T) {
	day := "2027-01-20T08:00:00Z"
	s := newServer(t)
	s.sys.latest = `{"tag_name":"v1.10.0"}`
	s.sys.releases = releases(t,
		published{Tag: "v1.9.0", Published: day, Body: "### Upgrade notes\n- Nine"},
		published{Tag: "v1.11.0", Published: day, Body: "### Upgrade notes\n- Not the newest for GitHub"},
		published{Tag: "v1.10.0", Published: day, Body: "Ten.\n### Added\n- Ten"},
		published{Tag: "v1.10.0-rc1", Published: day, Body: "### Added\n- no"},
		published{Tag: "v1.9.5", Prerelease: true, Published: day, Body: "### Added\n- no"},
		published{Tag: "v1.9.6", Draft: true, Body: "### Added\n- no"},
		published{Tag: "1.9.0", Published: day, Body: "### Added\n- the same version twice"},
		published{Tag: "nightly", Published: day, Body: "### Added\n- no"},
		published{Tag: "v1.4.0", Published: "yesterday", Body: "### Added\n- Four"},
		published{Tag: "v1.2.0", Published: day, Body: "### Added\n- Too old"})
	s.do(servercare.Request{Action: servercare.Check})
	r := s.lastState().Release
	if versions(r) != "1.10.0 1.9.0 1.4.0" || r.NotesCut || r.Latest != "1.10.0" || !r.Newer {
		t.Fatalf("%+v", r)
	}
	if n := r.Notes[0]; asMarked(n.Summary) != "Ten." || n.At.Format("2006-01-02") != "2027-01-20" {
		t.Errorf("%+v", n)
	}
	if n := r.Notes[2]; !n.At.IsZero() || len(section(n, servercare.NoteAdded)) != 1 {
		t.Errorf("%+v", n)
	}
}

func TestMoreReleasesThanAreRead(t *testing.T) {
	var list []published
	for i := range releasesAsked {
		body := "### Upgrade notes\n- Read this.\n### Added\n" + strings.Repeat("- "+strings.Repeat("word ", 200)+"\n", 20)
		list = append(list, published{Tag: fmt.Sprintf("v2.%d.0", releasesAsked-i), Body: body})
	}
	s := newServer(t)
	s.sys.latest, s.sys.releases = `{"tag_name":"v2.30.0"}`, releases(t, list...)
	s.do(servercare.Request{Action: servercare.Check})
	r := s.lastState().Release
	if len(r.Notes) != releasesAsked || !r.NotesCut || jsonSize(r.Notes) > maxNotesOfAll+1024 {
		t.Fatalf("%d releases, cut %v, %d bytes", len(r.Notes), r.NotesCut, jsonSize(r.Notes))
	}
	if first := r.Notes[0]; first.Cut || len(first.Sections) != 2 {
		t.Errorf("the newest is not whole: %+v", first)
	}
	for _, n := range r.Notes {
		if len(section(n, servercare.NoteUpgrade)) != 1 || len(n.Sections) == 1 && !n.Cut {
			t.Fatalf("%s: %+v", n.Version, n)
		}
	}
	// Not even the upgrade notes fit.
	for i := range list {
		list[i].Body = "### Upgrade notes\n" + strings.Repeat("- "+strings.Repeat("word ", 200)+"\n", 20)
	}
	list = append(list, published{Tag: "v1.4.0"})
	s.sys.releases = releases(t, list...)
	s.do(servercare.Request{Action: servercare.Check})
	if r := s.lastState().Release; len(r.Notes) >= releasesAsked || r.Notes[0].Version != "2.30.0" || !r.NotesCut || jsonSize(r.Notes) > maxNotesOfAll {
		t.Errorf("%d releases, cut %v, %d bytes", len(r.Notes), r.NotesCut, jsonSize(r.Notes))
	}
}

func TestNotesWithoutAnAnswer(t *testing.T) {
	for _, answer := range []string{"", "<html>", `{"message":"API rate limit exceeded"}`, `[{"tag_name":7}]`} {
		s := newServer(t)
		s.sys.releases = answer
		run := s.do(servercare.Request{Action: servercare.Check})
		if r := s.lastState().Release; run.Failed != "" || r.Failed != "" || !r.Newer || r.Notes == nil || len(r.Notes) != 0 {
			t.Errorf("%q: %q %+v", answer, run.Failed, r)
		}
		// Asked for once a day, not at every start of the job.
		s.sys.releases = newFakeSystem().releases
		s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServiceRedis})
		if r := s.lastState().Release; len(r.Notes) != 0 {
			t.Errorf("%q: asked again: %+v", answer, r)
		}
	}
	// What was known stays, also when the newest version is not known any more.
	s, _ := looked(t)
	for _, online := range []bool{true, false} {
		s.sys.releases, s.sys.online = "", online
		s.do(servercare.Request{Action: servercare.Check})
		if r := s.lastState().Release; versions(r) != "1.5.0 1.4.0" || r.Newer != online || (r.Failed == "") != online {
			t.Errorf("online %v: %+v", online, r)
		}
	}
}

func TestNotesAfterAnUpgrade(t *testing.T) {
	s, _ := looked(t)
	before := s.sys.files[servercare.StateFile]

	// A state of 1.3.0, whose job knew nothing of notes and did not name itself.
	s.sys.files[servercare.StateFile] = strings.NewReplacer(`"by":"1.4.0",`, "", `"notes":`, `"no_notes":`).Replace(before)
	if s.lastState().Release.Notes != nil {
		t.Fatal("the old state has notes")
	}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r := s.lastState().Release; versions(r) != "1.5.0 1.4.0" {
		t.Errorf("%+v", r)
	}

	// Somebody ran upgrade.sh over SSH.
	s.sys.files[currentDir+"/VERSION"] = "1.5.0\n"
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := s.lastState().Release
	if r.Installed != "1.5.0" || r.From != "1.4.0" || r.Newer || versions(r) != "1.5.0" {
		t.Errorf("%+v", r)
	}
	// Nothing changed since then, so nothing is asked.
	s.sys.online, s.sys.ran = false, nil
	if err := s.Run(t.Context()); err != nil || len(s.sys.ran) > 0 || s.lastState().Release.Failed != "" {
		t.Errorf("%v %q", err, s.sys.ran)
	}
}
