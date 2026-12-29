package backupops

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// What pg_restore --list prints of the databases that the design was tried out with.
const shopList = `;
; Archive created at 2026-12-25 02:41:00 UTC
;     dbname: shop
;     Dumped from database version: 18.6 (Debian 18.6-1.pgdg13+2)
;     Dumped by pg_dump version: 19.0 (Debian 19.0-2.pgdg13+1)
; Selected TOC Entries:
;
6; 2615 16400 SCHEMA - ext app_shop
7; 2615 16401 SCHEMA - sales app_shop
3; 3079 16402 EXTENSION - pageinspect 
4100; 0 0 COMMENT - EXTENSION pageinspect 
245; 1255 16783 FUNCTION public cfun(text) postgres
220; 1259 16500 TABLE sales orders app_shop
3701; 0 16500 TABLE DATA sales orders app_shop
3880; 0 0 ACL sales TABLE orders app_shop
3500; 6104 16900 PUBLICATION - pub schema app_shop
3501; 6106 16901 PUBLICATION TABLE public pub schema customers app_shop
3502; 6237 16902 PUBLICATION TABLES IN SCHEMA sales pub schema sales postgres
3503; 6104 16903 PUBLICATION - pub_some app_shop
3895; 3466 16904 EVENT TRIGGER - et postgres
2200; 826 16905 DEFAULT ACL public DEFAULT PRIVILEGES FOR TABLES app_shop
2201; 826 16906 DEFAULT ACL public DEFAULT PRIVILEGES FOR TABLES postgres
3700; 0 16907 MATERIALIZED VIEW DATA public totals app_shop
`

func TestListIsRead(t *testing.T) {
	list, from, err := readList(strings.NewReader(shopList))
	if err != nil {
		t.Fatal(err)
	}
	if from != "18.6" {
		t.Errorf("it comes from %q", from)
	}
	got := map[int]string{}
	for _, e := range list {
		got[e.id] = e.kind + ": " + e.name()
	}
	for id, want := range map[int]string{
		3: "EXTENSION: pageinspect", 4100: "COMMENT: EXTENSION pageinspect", 245: "FUNCTION: cfun(text)", 220: "TABLE: orders in sales",
		3701: "TABLE DATA: orders in sales", 3880: "ACL: TABLE orders in sales", 3895: "EVENT TRIGGER: et", 3700: "MATERIALIZED VIEW DATA: totals",
	} {
		if got[id] != want {
			t.Errorf("entry %d is %q, want %q", id, got[id], want)
		}
	}
	// PostgreSQL 19 has these.
	statistics, _, err := readList(strings.NewReader("3476; 0 0 STATISTICS DATA public v \n3479; 0 0 EXTENDED STATISTICS DATA public st app_shop\n"))
	if err != nil || len(statistics) != 2 || statistics[0].kind != "STATISTICS DATA" || statistics[1].kind != "EXTENDED STATISTICS DATA" || statistics[1].name() != "st" {
		t.Errorf("statistics: %+v, %v", statistics, err)
	}
	if names := extensionsIn(list); len(names) != 1 || !names["pageinspect"] {
		t.Errorf("extensions %v", names)
	}
	if list, from, err := readList(strings.NewReader(";\n; nothing\n")); err != nil || len(list) != 0 || from != "" {
		t.Errorf("an empty database: %v from %q, %v", list, from, err)
	}
}

func ids(list ...int) map[int]bool {
	out := map[int]bool{}
	for _, id := range list {
		out[id] = true
	}
	return out
}

func TestOnlySomeThingsMayBeMissing(t *testing.T) {
	list, _, _ := readList(strings.NewReader(shopList))
	use, left, err := choose(list, ids(6, 4100, 245, 3880, 3502, 3895, 2200, 2201, 3700), map[string]bool{"ext": true}, "app_shop")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{7, 3, 220, 3701, 3503}; !slices.Equal(use, want) {
		t.Errorf("restores %v, want %v", use, want)
	}
	var names []string
	for _, l := range left {
		names = append(names, l.Kind+": "+l.Name)
	}
	want := []string{"FUNCTION: cfun(text)", "ACL: TABLE orders in sales", "PUBLICATION: pub schema", "PUBLICATION TABLE: pub schema customers",
		"PUBLICATION TABLES IN SCHEMA: pub schema sales", "EVENT TRIGGER: et", "DEFAULT ACL: DEFAULT PRIVILEGES FOR TABLES", "MATERIALIZED VIEW DATA: totals"}
	if !slices.Equal(names, want) {
		t.Errorf("left out %q, want %q", names, want)
	}
	for name, tc := range map[string]struct {
		refused      map[int]bool
		code, detail string
	}{
		"a table":                           {ids(220, 3895), backupwork.FailedRefused, "TABLE orders in sales"},
		"an extension":                      {ids(3), backupwork.FailedExtension, "pageinspect"},
		"a schema of the project":           {ids(7), backupwork.FailedRefused, "SCHEMA sales"},
		"something that is not in the list": {ids(9999), backupwork.FailedRefused, ""},
	} {
		_, _, err := choose(list, tc.refused, map[string]bool{"ext": true}, "app_shop")
		var failed *restoreError
		if !errors.As(err, &failed) || failed.code != tc.code || failed.detail != tc.detail {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A database can have nothing else in it.
	if use, left, err := choose(list[4:5], ids(245), nil, "app_shop"); err != nil || len(use) != 0 || len(left) != 1 {
		t.Errorf("restores %v without %v: %v", use, left, err)
	}
}

// What the dump of a database with several extensions lists. A table needs one of them.
const mapsList = `10; 3079 17000 EXTENSION - vector 
11; 0 0 COMMENT - EXTENSION vector 
12; 3079 17001 EXTENSION - postgis 
13; 3079 17002 EXTENSION - uuid-ossp 
14; 3079 17003 EXTENSION - pageinspect 
15; 3079 17004 EXTENSION - postgis_topology 
220; 1259 17100 TABLE public places app_maps
`

func TestAllExtensionsThatADumpNeedsAreNamedAtOnce(t *testing.T) {
	list, _, err := readList(strings.NewReader(mapsList))
	if err != nil {
		t.Fatal(err)
	}
	approved := []backupwork.Extension{{Name: "vector"}, {Name: "postgis"}}
	for name, tc := range map[string]struct {
		here     map[string]bool // true for those that only a superuser can make
		approved []backupwork.Extension
		missing  []string
		says     string
	}{
		"all are here": {map[string]bool{"vector": true, "postgis": true, "uuid-ossp": false, "pageinspect": true, "postgis_topology": false},
			append(approved, backupwork.Extension{Name: "pageinspect"}), nil, ""},
		"two packages are not": {map[string]bool{"uuid-ossp": false, "pageinspect": true}, append(approved, backupwork.Extension{Name: "pageinspect"}),
			[]string{"vector", "postgis", "postgis_topology"}, `extensions "vector", "postgis", "postgis_topology": not installed on this server`},
		"one is not": {map[string]bool{"vector": true, "uuid-ossp": false, "pageinspect": true, "postgis": true}, append(approved, backupwork.Extension{Name: "pageinspect"}),
			[]string{"postgis_topology"}, `extension "postgis_topology": not installed on this server`},
		"nobody said yes": {map[string]bool{"vector": true, "postgis": true, "uuid-ossp": false, "pageinspect": true, "postgis_topology": true}, approved,
			[]string{"pageinspect", "postgis_topology"}, `extensions "pageinspect", "postgis_topology": only a superuser can make it, and nobody said yes to it`},
		"both": {map[string]bool{"postgis": true, "uuid-ossp": false, "pageinspect": true, "postgis_topology": false}, approved,
			[]string{"vector", "pageinspect"}, `extensions "vector", "pageinspect": the first 1 are not installed on this server, and only a superuser can make the others`},
	} {
		err := lacking(list, tc.here, tc.approved)
		if tc.missing == nil {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: nothing is missing", name)
			continue
		}
		why := reasonOf(err)
		if why.code != backupwork.FailedExtension || why.detail != tc.missing[0] || !slices.Equal(why.extensions, tc.missing) || why.Error() != tc.says {
			t.Errorf("%s: %q, %q: %v", name, why.detail, why.extensions, why)
		}
	}

	// The rehearsal finds the same, and what fails after the first may only need it.
	_, _, err = choose(list, ids(10, 12, 220), nil, "app_maps")
	if why := reasonOf(err); why.code != backupwork.FailedExtension || !slices.Equal(why.extensions, []string{"vector", "postgis"}) {
		t.Errorf("the rehearsal: %v", err)
	}
}

// A file can name very many, and the record of the job has to stay one that it can read.
func TestTheNamesOfMissingExtensionsHaveALimit(t *testing.T) {
	var usual, odd []string
	for i := range 1000 {
		usual, odd = append(usual, fmt.Sprintf("extension%03d", i)), append(odd, fmt.Sprintf("%s%03d", strings.Repeat("<", backupwork.MaxName-3), i))
	}
	for _, names := range [][]string{usual, odd, {strings.Repeat("<", 5000)}, {""}} {
		why := reasonOf(noExtensions(names, errNotInstalled))
		raw, _ := json.Marshal(why.extensions)
		if len(why.extensions) == 0 || why.detail != why.extensions[0] || len(raw) > maxMissing+2 {
			t.Errorf("%d names in %d bytes", len(why.extensions), len(raw))
		}
	}
	if why := reasonOf(noExtensions(usual, errNotInstalled)); len(why.extensions) < 100 {
		t.Errorf("only %d usual names", len(why.extensions))
	}
	if why := reasonOf(noExtensions([]string{"vector", "vector", "post\ngis"}, errNotInstalled)); !slices.Equal(why.extensions, []string{"vector", "post gis"}) {
		t.Errorf("%q", why.extensions)
	}
}

func TestRowsOfAnExtensionAreFound(t *testing.T) {
	list, _, err := readList(strings.NewReader(`4000; 0 17000 TABLE DATA public spatial_ref_sys postgres
4001; 0 17001 TABLE DATA public spatial_ref_sys old app_shop
4002; 0 17002 TABLE DATA public spatial_ref_sysx app_shop
4003; 0 17003 TABLE DATA topology layer the superuser
4004; 0 0 SEQUENCE SET topology layer_id postgres
4005; 1259 17000 TABLE public spatial_ref_sys postgres
`))
	if err != nil {
		t.Fatal(err)
	}
	var found []int
	for _, e := range rowsOf(list, map[string]bool{"public spatial_ref_sys ": true, "public spatial_ref_sys old ": false, "topology layer ": true, "topology layer_id ": true}) {
		found = append(found, e.id)
	}
	if want := []int{4000, 4003, 4004}; !slices.Equal(found, want) {
		t.Errorf("found %v, want %v", found, want)
	}
	if rows := rowsOf(list, nil); len(rows) != 0 {
		t.Errorf("without such tables: %v", rows)
	}
}

func TestRowsInADumpAreSeen(t *testing.T) {
	const head = "--\n-- Data for Name: spatial_ref_sys; Type: TABLE DATA; Schema: public; Owner: postgres\n--\n\nCOPY public.spatial_ref_sys (srid, srtext) FROM stdin;\n"
	for text, want := range map[string]bool{
		head + "\\.\n\n\n":                false,
		head + "990001\tmine\n\\.\n\n":    true,
		head + "\\N\t\\N\n\\.\n":          true,
		head + "":                         true,
		"INSERT INTO t VALUES (1);\n":     true,
		head + strings.Repeat("x", 3<<20): true,
		"SELECT pg_catalog.setval('topology.layer_id_seq', 1, false);\n\n\n--\n-- end\n--\n": false,
		"SELECT pg_catalog.setval('topology.layer_id_seq', 1, true);\n":                      true,
		"SELECT pg_catalog.setval('topology.layer_id_seq', 21, false);\n":                    true,
	} {
		for _, size := range []int{1, 7, 4096, len(text)} {
			if size < 7 && len(text) > 1<<20 {
				continue
			}
			var b beginning
			for rest := text; rest != ""; {
				n := min(size, len(rest))
				if wrote, err := io.WriteString(&b, rest[:n]); wrote != n || err != nil {
					t.Fatal(wrote, err)
				}
				rest = rest[n:]
			}
			if b.hasRows() != want || len(b.data) > maxLine {
				t.Errorf("%.200q in pieces of %d: %t", text, size, !want)
			}
		}
	}
}

func TestRefusalsAreReadInAnyPieces(t *testing.T) {
	const said = "pg_restore: creating FUNCTION \"public.cfun(text)\"\npg_restore: while PROCESSING TOC:\n" +
		"pg_restore: from TOC entry 245; 1255 16783 FUNCTION cfun(text) postgres\npg_restore: error: could not execute query: ERROR:  permission denied\n" +
		"pg_restore: from TOC entry x; nonsense\npg_restore: from TOC entry 3880; 0 0 ACL TABLE orders app_shop\n  pg_restore: from TOC entry 1; no\n"
	for size := 1; size < len(said); size += 7 {
		var r refusals
		for rest := said; rest != ""; {
			n := min(size, len(rest))
			_, _ = io.WriteString(&r, rest[:n])
			rest = rest[n:]
		}
		if len(r.ids) != 2 || !r.ids[245] || !r.ids[3880] {
			t.Fatalf("in pieces of %d: %v", size, r.ids)
		}
	}
}

func TestTheEndOfASessionIsNoRefusal(t *testing.T) {
	const entry, next = "pg_restore: from TOC entry 245; 1255 16783 FUNCTION f() x\n", "pg_restore: from TOC entry 246; 1255 16784 FUNCTION g() x\npg_restore: error: could not execute query: no connection to the server\n"
	for name, tc := range map[string]struct {
		said string
		cut  bool
	}{
		"PostgreSQL crashed":       {entry + "pg_restore: error: could not execute query: server closed the connection unexpectedly\n\tThis probably means the server terminated abnormally\n" + next, true},
		"somebody ended it":        {entry + "pg_restore: error: could not execute query: FATAL:  terminating connection due to administrator command\nserver closed the connection unexpectedly\n", true},
		"in the middle of rows":    {"pg_restore: error: error returned by PQputCopyData: server closed the connection unexpectedly\n", true},
		"after a very long name":   {"pg_restore: error: COPY failed for table \"" + strings.Repeat("x", 63) + "\": server closed the connection unexpectedly\n", true},
		"a right is missing":       {entry + "pg_restore: error: could not execute query: ERROR:  permission denied\n", false},
		"a function that names it": {entry + "pg_restore: error: could not execute query: ERROR:  permission denied\nCommand was: CREATE FUNCTION f() AS 'say no connection to the server\n  no connection to the server\n no more';\n", false},
	} {
		for size := 1; size < len(tc.said); size += 7 {
			var r refusals
			for rest := tc.said; rest != ""; {
				n := min(size, len(rest))
				_, _ = io.WriteString(&r, rest[:n])
				rest = rest[n:]
			}
			if r.cut != tc.cut {
				t.Fatalf("%s, in pieces of %d: %t", name, size, r.cut)
			}
		}
	}
}

// PostgreSQL 19 refuses the first statement of the dump of a database that has
// standard_conforming_strings = off. These are the words of pg_restore 19.0.
func TestADumpWithOldStringsIsRecognised(t *testing.T) {
	const refused = "pg_restore: error: could not execute query: ERROR:  non-standard string literals are not supported\nCommand was: SET standard_conforming_strings = off;\n"
	for name, tc := range map[string]struct {
		said string
		old  bool
	}{
		"the rehearsal goes on":    {"pg_restore: while INITIALIZING:\n" + refused + "pg_restore: creating EXTENSION \"citext\"\npg_restore: from TOC entry 2; 3079 16402 EXTENSION citext \npg_restore: error: could not execute query: ERROR:  extension \"citext\" already exists\nCommand was: CREATE EXTENSION citext;\n", true},
		"the restore ends there":   {"pg_restore: connecting to database for restore\n" + refused, true},
		"in another language":      {"pg_restore: error: could not execute query: FEHLER:  etwas anderes\nCommand was: SET standard_conforming_strings = off;\n", true},
		"another setting":          {"pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter \"transaction_timeout\"\nCommand was: SET transaction_timeout = 0;\n", false},
		"a function that names it": {"pg_restore: error: could not execute query: ERROR:  permission denied\nCommand was: CREATE FUNCTION f() AS 'SET standard_conforming_strings = off;';\n", false},
	} {
		for size := 1; size < len(tc.said); size += 7 {
			var r refusals
			for part := range slices.Chunk([]byte(tc.said), size) {
				_, _ = r.Write(part)
			}
			if r.old != tc.old {
				t.Fatalf("%s, in pieces of %d: %t", name, size, r.old)
			}
		}
	}
}

func TestForeignTextIsMadePlain(t *testing.T) {
	if got := plain("a\x1b[2Jb\nc\xff\u202e"); got != "a [2Jb c?" {
		t.Errorf("got %q", got)
	}
	if got := plain(strings.Repeat("ü", 300)); got != strings.Repeat("ü", 200) {
		t.Errorf("%d bytes", len(got))
	}
}
