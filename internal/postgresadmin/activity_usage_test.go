package postgresadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func statement(database, user string, calls int64, total float64, query string) StatementTime {
	return StatementTime{Database: projectRow(database, "app_"+database), User: user, Calls: calls, Rows: 5, TotalMS: total, AllMS: 1000, Query: []byte(query)}
}

func TestSlowQueries(t *testing.T) {
	since := time.Unix(1_700_000_000, 0)
	foreign := statement("other", "app_shop", 1, 300, "SELECT 1")
	foreign.Database.Owner = "postgres"
	catalog := &MemoryCatalog{MemoryActivity: MemoryActivity{Times: StatementTimes{State: CountersOn, Since: &since, SeesAll: true, Rows: []StatementTime{
		statement("shop", "app_shop", 4, 500, "SELECT  *\nFROM orders WHERE mail = $1"),
		foreign,
		statement("shop", "kept_role", 1, 90, "SELECT 1"),
		statement("shop", "redgres_admin", 1, 80, "SELECT 1"),
		statement("shop", "app_shop", 0, 70, "SELECT 1"),
		statement("shop", "app_shop", 1, 60, "<insufficient privilege>"),
		statement("shop", "app_shop", 1, 50, "ALTER ROLE x PASSWORD 'canary'"),
	}}}}
	got, err := activityService(catalog).SlowQueries(context.Background())
	if err != nil || got.State != CountersOn || !got.Since.Equal(since) || !got.SeesAll || len(got.Queries) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	want := SlowQuery{Database: "shop", User: "app_shop", Calls: 4, MeanMS: 125, TotalMS: 500, SharePercent: 50, Rows: 5, Query: "SELECT * FROM orders WHERE mail = $1"}
	if got.Queries[0] != want || got.Queries[1].Query != "" || got.Queries[2].Query != "ALTER ROLE x PASSWORD '…'" {
		t.Fatalf("%+v", got.Queries)
	}

	catalog.Times.Rows = nil
	for range slowQueries + 5 {
		catalog.Times.Rows = append(catalog.Times.Rows, statement("shop", "app_shop", 1, 1, "SELECT 1"))
	}
	if got, err = activityService(catalog).SlowQueries(context.Background()); err != nil || len(got.Queries) != slowQueries {
		t.Fatalf("%d %v", len(got.Queries), err)
	}
	catalog.Times = StatementTimes{State: CountersOff}
	got, err = activityService(catalog).SlowQueries(context.Background())
	if raw, _ := json.Marshal(got); err != nil || string(raw) != `{"state":"off","since":null,"sees_all":false,"queries":[]}` {
		t.Fatalf("%s %v", raw, err)
	}
	catalog.TimesErr = errors.New("canary")
	if _, err = activityService(catalog).SlowQueries(context.Background()); err != ErrUnavailable {
		t.Fatal(err)
	}
}

func sized(name string, bytes int64) DatabaseSize {
	return DatabaseSize{CatalogRow: projectRow(name, "app_"+name), Bytes: &bytes}
}

func tablesOf(prefix string, sizes ...int64) []TableUse {
	out := make([]TableUse, 0, len(sizes))
	for i, size := range sizes {
		out = append(out, TableUse{Schema: "public", Name: fmt.Sprintf("%s_%d", prefix, i), SizeBytes: size, IndexBytes: size / 4})
	}
	return out
}

func TestLargestTablesLooksOnlyWhereALargerOneCanBe(t *testing.T) {
	small := make([]int64, largestTables)
	for i := range small {
		small[i] = int64(100 - i)
	}
	unknown := sized("unknown", 0)
	unknown.Bytes = nil
	foreign := sized("foreign", 9000)
	foreign.Owner = "postgres"
	catalog := &MemoryCatalog{MemoryActivity: MemoryActivity{
		Sizes:   []DatabaseSize{sized("tiny", 81), sized("shop", 5000), sized("broken", 700), foreign, unknown, sized("blog", 900), sized("kept", 8000)},
		Uses:    map[string][]TableUse{"shop": tablesOf("shop", small...), "blog": tablesOf("blog", 700, 95), "unknown": tablesOf("unknown", 4)},
		UsesErr: map[string]error{"broken": ErrUnavailable},
	}}
	got, err := activityService(catalog).LargestTables(context.Background())
	if err != nil || !reflect.DeepEqual(catalog.Measured, []string{"unknown", "shop", "blog", "broken"}) {
		t.Fatalf("measured %v %v", catalog.Measured, err)
	}
	if len(got.Tables) != largestTables || got.Tables[0].Name != "blog_0" || got.Tables[0].Database != "blog" || got.Tables[0].IndexBytes != 175 || !slices.Equal(got.Unknown, []string{"broken"}) || got.More || got.At.IsZero() {
		t.Fatalf("%+v", got)
	}
	if !slices.IsSortedFunc(got.Tables, func(a, b LargeOne) int { return int(b.SizeBytes - a.SizeBytes) }) {
		t.Fatalf("not sorted: %+v", got.Tables)
	}
}

func TestLargestTablesIsBounded(t *testing.T) {
	catalog := &MemoryCatalog{}
	for i := range tableDatabases + 1 {
		catalog.Sizes = append(catalog.Sizes, sized(fmt.Sprintf("db_%03d", i), 10))
	}
	got, err := activityService(catalog).LargestTables(context.Background())
	if raw, _ := json.Marshal(got); err != nil || !got.More || len(catalog.Measured) != tableDatabases || !strings.Contains(string(raw), `"tables":[],"unknown":[]`) {
		t.Fatalf("%d measured, more %v, %v", len(catalog.Measured), got.More, err)
	}

	// When the databases that are left out are smaller than the tables found, nothing is missing.
	catalog.Uses = map[string][]TableUse{"db_000": tablesOf("large", slices.Repeat([]int64{11}, largestTables)...)}
	if got, err = activityService(catalog).LargestTables(context.Background()); err != nil || got.More || len(got.Tables) != largestTables {
		t.Fatalf("more %v, %d tables, %v", got.More, len(got.Tables), err)
	}

	// Whoever closes the page ends the look.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	catalog.Measured = nil
	if got, err = activityService(catalog).LargestTables(ctx); err != nil || len(catalog.Measured) != 0 || len(got.Unknown) != tableDatabases {
		t.Fatalf("%v %v", catalog.Measured, err)
	}
}

func TestLargestTablesWithoutAConnection(t *testing.T) {
	full := NoConnectionLeft{Message: noConnectionsMessage}
	want := NoConnectionLeft{Message: noRoomToMeasureMessage}
	catalog := &MemoryCatalog{MemoryActivity: MemoryActivity{SizesErr: full}}
	if _, err := activityService(catalog).LargestTables(context.Background()); err != want {
		t.Fatal(err)
	}
	catalog = &MemoryCatalog{MemoryActivity: MemoryActivity{
		Sizes: []DatabaseSize{sized("shop", 50), sized("blog", 40)}, UsesErr: map[string]error{"shop": full},
	}}
	if _, err := activityService(catalog).LargestTables(context.Background()); err != want {
		t.Fatal(err)
	}
	// What was measured before is shown.
	catalog.UsesErr = map[string]error{"blog": full}
	catalog.Uses = map[string][]TableUse{"shop": tablesOf("shop", 20)}
	got, err := activityService(catalog).LargestTables(context.Background())
	if err != nil || len(got.Tables) != 1 || !slices.Equal(got.Unknown, []string{"blog"}) {
		t.Fatalf("%+v %v", got, err)
	}
	catalog.SizesErr = errors.New("canary")
	if _, err := activityService(catalog).LargestTables(context.Background()); err != ErrUnavailable {
		t.Fatal(err)
	}
}
