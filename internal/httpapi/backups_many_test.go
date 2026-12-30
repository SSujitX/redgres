package httpapi

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// Two weeks of backups with as many databases as Redgres promises to manage (NFR-003). The page
// asks for this list every two seconds while a backup or a restore runs.
func TestBackupsOf500Databases(t *testing.T) {
	f := newBackupsFixture(t)
	databases := map[string]string{}
	for i := range 500 {
		name := fmt.Sprintf("shop_%03d", i)
		databases[name] = "the dump of " + name
		f.cat.Rows = append(f.cat.Rows, postgresadmin.CatalogRow{Name: name, Owner: "app", AllowConn: true})
	}
	tables := map[string]int64{}
	for i := range 40 {
		tables[fmt.Sprintf("public.table_%02d", i)] = int64(i) * 1000
	}
	const backups = 14
	for day := range backups {
		f.add(testSet{id: fmt.Sprintf("%032x", day+1), at: daysAgo(day), databases: databases, change: func(in *backupwork.Inventory) {
			for i := range in.Databases {
				in.Databases[i].Tables = tables
			}
		}})
	}
	var took []time.Duration
	size := 0
	for range 20 {
		began := time.Now()
		rec := f.call(http.MethodGet, backupsPath, "")
		took = append(took, time.Since(began))
		size = rec.Body.Len()
	}
	body := f.list()
	if len(body.Backups) != backups || len(body.Backups[0].Databases) != 500 || body.Backups[0].Databases[499].Restore != "" {
		t.Fatalf("%d backups, %+v", len(body.Backups), body.Backups[0].Databases[len(body.Backups[0].Databases)-1])
	}
	most := slices.Max(took[1:])
	t.Logf("the first answer after %s, the others after %s at most, %d bytes", took[0], most, size)
	// Only the first one reads the files. 30 ms are usual, and a busy computer gets some air.
	if most > 2*time.Second {
		t.Errorf("the list took %s", most)
	}
}
