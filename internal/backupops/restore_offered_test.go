package backupops

import (
	"reflect"
	"slices"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/pgextensions"
)

func TestTheConsoleOffersWhatIsOnItsListAndNothingElse(t *testing.T) {
	for _, x := range pgextensions.All() {
		if !offered(x.Name) {
			t.Errorf("%s is on the list and not offered", x.Name)
		}
	}
	// What ADR-028 leaves out, and names that only look like one of the list.
	for _, name := range []string{"pg_cron", "timescaledb", "http", "dblink", "postgres_fdw", "file_fdw", "plpython3u", "pageinspect", "postgis_topology",
		"", "Vector", "vector ", "vector\x00", `vector"; ALTER ROLE app_shop SUPERUSER; --`} {
		if offered(name) {
			t.Errorf("%q is offered", name)
		}
	}
}

func TestARestoreMayMakeWhatTheConsoleOffers(t *testing.T) {
	rights := []backupwork.ObjectGrant{{Kind: "FUNCTION", Name: "public.l2_distance(vector,vector)", Grant: backupwork.Grant{To: "somebody", Right: "EXECUTE"}}}
	// As the inventory of a backup has them: the trusted ones as well, and one that the
	// console does not offer.
	known := &backupwork.Database{Name: "shop", Extensions: []backupwork.Extension{
		{Name: "vector", Schema: "public", Version: "0.8.0", Grants: rights},
		{Name: "pageinspect", Schema: "ext", Version: "1.12"},
		{Name: "citext", Schema: "public", Version: "1.6", Trusted: true},
		{Name: "postgis", Schema: "geo", Version: "3.7.1", Trusted: true},
	}}
	// The file does not choose the version either.
	vector := backupwork.Extension{Name: "vector", Schema: "public"}
	citext := backupwork.Extension{Name: "citext", Schema: "public"}
	postgis := backupwork.Extension{Name: "postgis", Schema: "geo"}
	pageinspect := backupwork.Extension{Name: "pageinspect", Schema: "ext", Version: "1.12", Grants: rights}
	here := backupwork.Extension{Name: "vector", Schema: "search", Version: "0.7.4", Grants: rights}
	for name, tc := range map[string]struct {
		approved []backupwork.Extension
		known    *backupwork.Database
		want     []backupwork.Extension
	}{
		// What a file says about trusted, versions and rights counts for nothing.
		"a database that was deleted":          {nil, known, []backupwork.Extension{vector, citext, postgis}},
		"one that root said yes to":            {[]backupwork.Extension{pageinspect}, known, []backupwork.Extension{pageinspect, vector, citext, postgis}},
		"a present database that has it":       {[]backupwork.Extension{here}, known, []backupwork.Extension{here, citext, postgis}},
		"a present database that has it not":   {[]backupwork.Extension{}, known, []backupwork.Extension{vector, citext, postgis}},
		"a backup without an inventory":        {[]backupwork.Extension{here}, nil, []backupwork.Extension{here}},
		"a backup of a database without any":   {nil, &backupwork.Database{Name: "shop"}, nil},
		"a backup that has only foreign ones":  {nil, &backupwork.Database{Extensions: []backupwork.Extension{pageinspect, {Name: "pg_cron", Schema: "pg_catalog", Version: "1.6"}}}, nil},
		"a name that stands twice in the file": {nil, &backupwork.Database{Extensions: []backupwork.Extension{vector, vector}}, []backupwork.Extension{vector}},
		"a name that only looks like one":      {nil, &backupwork.Database{Extensions: []backupwork.Extension{{Name: "Vector", Schema: "public", Version: "1"}}}, nil},
	} {
		got := withOffered(tc.approved, tc.known)
		if !slices.EqualFunc(got, tc.want, func(a, b backupwork.Extension) bool { return reflect.DeepEqual(a, b) }) {
			t.Errorf("%s: the superuser may make %+v, want %+v", name, got, tc.want)
		}
	}

	// A database is tried again with the same list of root, which must stay as it was.
	asked := make([]backupwork.Extension, 1, 8)
	asked[0] = pageinspect
	withOffered(asked, known)
	if rest := asked[:cap(asked)]; len(asked) != 1 || !reflect.DeepEqual(rest[1], backupwork.Extension{}) {
		t.Errorf("the list of root was changed: %+v", rest)
	}
}

func TestRootIsAskedOnlyAboutWhatTheConsoleDoesNotOffer(t *testing.T) {
	// True for those that only a superuser can make on this server.
	can := abilities{extensions: map[string]bool{"vector": true, "postgis": true, "pg_stat_statements": true, "bloom": true, "pageinspect": true,
		"postgres_fdw": true, "plpython3u": true, "citext": false, "hstore": false}}
	named := func(names ...string) (list []backupwork.Extension) {
		for _, name := range names {
			list = append(list, backupwork.Extension{Name: name, Schema: "public", Version: "1.0"})
		}
		return list
	}
	for name, tc := range map[string]struct {
		has  []string
		want []string
	}{
		"nothing":                        {nil, nil},
		"what a project can make itself": {[]string{"citext", "hstore"}, nil},
		"what the console offers":        {[]string{"vector", "postgis", "pg_stat_statements", "bloom"}, nil},
		"what it does not offer":         {[]string{"pageinspect", "postgres_fdw", "plpython3u"}, []string{"pageinspect", "postgres_fdw", "plpython3u"}},
		"both, in the order of the file": {[]string{"vector", "plpython3u", "citext", "pg_stat_statements", "pageinspect"}, []string{"plpython3u", "pageinspect"}},
	} {
		got, err := can.approve(named(tc.has...))
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: root is asked about %v, want %v (%v)", name, got, tc.want, err)
		}
	}
	// What is not installed here cannot come back, on the list or not, and it is named.
	for _, missing := range []string{"h3", "timescaledb"} {
		got, err := can.approve(named("vector", missing, "pageinspect"))
		if why := reasonOf(err); err == nil || got != nil || why.code != backupwork.FailedExtension || why.detail != missing {
			t.Errorf("without %s: %v, %v", missing, got, err)
		}
	}
	// All that are missing are named, so that nobody installs one only to hear of the next.
	got, err := can.approve(named("h3", "vector", "timescaledb", "pageinspect", "postgis_topology"))
	if why := reasonOf(err); got != nil || why.detail != "h3" || !slices.Equal(why.extensions, []string{"h3", "timescaledb", "postgis_topology"}) {
		t.Errorf("without three: %v, %v", got, err)
	}
}
