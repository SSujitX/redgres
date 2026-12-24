package servercare

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Release is what is known about Redgres itself.
type Release struct {
	Installed string `json:"installed"`
	Latest    string `json:"latest,omitempty"` // empty when GitHub did not say
	Newer     bool   `json:"newer"`            // Latest is newer than Installed
	Failed    string `json:"failed,omitempty"` // a Failed constant
	// From is the version that ran before Installed, as far as somebody saw the change.
	From string `json:"from,omitempty"`
	// Notes has the installed release, what came with it since From, and all that are
	// newer, the newest first. One that is missing here could not be read. Nil only when
	// nobody ever asked for them.
	Notes []ReleaseNotes `json:"notes,omitzero"`
	// NotesCut says that there are older releases between that are not in Notes.
	NotesCut bool `json:"notes_cut,omitempty"`
}

// ReleaseNotes is what a release says about itself. Without sections the console has
// only its version and date: its text is not in the form that the job reads.
type ReleaseNotes struct {
	Version  string        `json:"version"`
	At       time.Time     `json:"at,omitzero"`
	Summary  []Span        `json:"summary,omitempty"`
	Sections []NoteSection `json:"sections,omitempty"`
	Cut      bool          `json:"cut,omitempty"` // there is more on the page of the release
}

type NoteSection struct {
	Kind  NoteKind `json:"kind"`
	Items [][]Span `json:"items"`
}

type NoteKind string

const (
	NoteUpgrade  NoteKind = "upgrade" // what the owner has to know or do
	NoteAdded    NoteKind = "added"
	NoteChanged  NoteKind = "changed"
	NoteFixed    NoteKind = "fixed"
	NoteSecurity NoteKind = "security"
	NoteRemoved  NoteKind = "removed"
)

// Span is a piece of text with one look. It never holds markup, and Link leads only to
// the repository or the website of Redgres.
type Span struct {
	Text string `json:"text"`
	Bold bool   `json:"bold,omitempty"`
	Code bool   `json:"code,omitempty"`
	Link string `json:"link,omitempty"`
}

// Settle goes by the version that runs now. An update by hand, or a way back, can have
// changed it since the last look.
func (r *Release) Settle(installed string) {
	if Newer(installed, r.Installed) {
		r.From = r.Installed
	} else if !Newer(installed, r.From) {
		r.From = ""
	}
	r.Installed = installed
	r.Newer = Newer(r.Latest, installed)
	r.Notes = slices.DeleteFunc(slices.Clone(r.Notes), func(n ReleaseNotes) bool { return !r.Wants(n.Version) })
}

// Wants reports whether the notes of this version are for the owner of this server.
func (r *Release) Wants(version string) bool {
	if Newer(version, r.Latest) && Newer(version, r.Installed) {
		return false
	}
	return version == r.Installed || Newer(version, cmp.Or(r.From, r.Installed))
}

var releaseVersion = regexp.MustCompile(`^([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})(?:[.+-][0-9A-Za-z.+-]{1,64})?$`)

func numbers(version string) ([]int, bool) {
	m := releaseVersion.FindStringSubmatch(version)
	if m == nil {
		return nil, false
	}
	parts := make([]int, 3)
	for i := range parts {
		parts[i], _ = strconv.Atoi(m[i+1])
	}
	return parts, true
}

// IsVersion reports whether this is a version such as 1.10.2 or 1.10.2-3-gabc.
func IsVersion(version string) bool {
	_, ok := numbers(version)
	return ok
}

// CompareVersions is for sorting versions that IsVersion knows.
func CompareVersions(a, b string) int {
	x, _ := numbers(a)
	y, _ := numbers(b)
	return slices.Compare(x, y)
}

// Newer compares versions such as 1.10.2. What is not one is never newer.
func Newer(latest, installed string) bool {
	return IsVersion(latest) && IsVersion(installed) && CompareVersions(latest, installed) > 0
}
