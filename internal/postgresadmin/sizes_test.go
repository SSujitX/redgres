package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func manyProjects(n int) *MemoryCatalog {
	catalog := &MemoryCatalog{RoomOf: map[string]DatabaseRoom{}}
	for i := range n {
		name := fmt.Sprintf("shop_%03d", i)
		catalog.Rows = append(catalog.Rows, projectRow(name, name))
		catalog.RoomOf[name] = DatabaseRoom{Bytes: int64(i), Pretty: fmt.Sprintf("%d bytes", i)}
	}
	return catalog
}

func measured(list ListResult) (n int) {
	for _, item := range list.Databases {
		if item.SizeBytes != nil {
			n++
		}
	}
	return n
}

func TestListReadyDoesNotWaitForAllSizes(t *testing.T) {
	catalog := manyProjects(500)
	delete(catalog.RoomOf, "shop_007") // closed to the console
	catalog.RoomsHold = make(chan struct{})
	svc := NewService(catalog, Policy{})
	began := time.Now()
	first, err := svc.ListReady(t.Context())
	if err != nil || len(first.Databases) != 500 || !first.SizesPending || measured(first) != 0 {
		t.Fatalf("%d databases, pending %t, %v", len(first.Databases), first.SizesPending, err)
	}
	if took := time.Since(began); took > sizesWait+500*time.Millisecond {
		t.Fatalf("it took %s", took)
	}
	close(catalog.RoomsHold)
	list, deadline := first, time.Now().Add(5*time.Second)
	for ; list.SizesPending && time.Now().Before(deadline); list, err = svc.ListReady(t.Context()) {
	}
	if err != nil || list.SizesPending || measured(list) != 499 || list.Databases[7].SizeBytes != nil || *list.Databases[42].SizeBytes != 42 || list.Databases[42].Size != "42 bytes" {
		t.Fatalf("%d of 499 measured, pending %t, %v", measured(list), list.SizesPending, err)
	}

	// What was measured before is shown until the next look is done.
	catalog.RoomsHold = make(chan struct{})
	defer close(catalog.RoomsHold)
	svc.rooms.ended = time.Time{}
	if list, err = svc.ListReady(t.Context()); err != nil || !list.SizesPending || measured(list) != 499 {
		t.Fatalf("%d of 499 measured, pending %t, %v", measured(list), list.SizesPending, err)
	}
}

// A page that asks all the time must not keep the disk busy.
func TestALookAtTheSizesCountsForAWhile(t *testing.T) {
	catalog := manyProjects(3)
	svc := NewService(catalog, Policy{})
	if _, err := svc.ListReady(t.Context()); err != nil {
		t.Fatal(err)
	}
	catalog.RoomOf["shop_001"] = DatabaseRoom{Bytes: 99}
	svc.rooms.took = time.Minute
	if list, err := svc.ListReady(t.Context()); err != nil || *list.Databases[1].SizeBytes != 1 {
		t.Fatalf("it measured again: %v", err)
	}
	// A new database is not known yet.
	catalog.Rows = append(catalog.Rows, projectRow("shop_new", "shop_new"))
	if list, err := svc.ListReady(t.Context()); err != nil || *list.Databases[1].SizeBytes != 99 {
		t.Fatalf("a new database did not start a look: %v", err)
	}
	if _, known := svc.rooms.rooms["shop_new"]; !known {
		t.Fatal("a size that nobody may know starts a look each time")
	}
}

func TestSizesThatCannotBeRead(t *testing.T) {
	catalog := manyProjects(2)
	catalog.RoomsErr = errors.New("refused")
	svc := NewService(catalog, Policy{})
	if _, err := svc.List(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("the whole list: %v", err)
	}
	if list, err := svc.ListReady(t.Context()); err != nil || list.SizesPending || len(list.Databases) != 2 || measured(list) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
}

// dropping is a PostgreSQL that refuses the questions about some databases for a while, as it
// does when one of them is dropped in this moment.
type dropping struct {
	*MemoryCatalog
	refused string
	times   int
}

func (d *dropping) Rooms(ctx context.Context, names []string) (map[string]DatabaseRoom, error) {
	if d.times > 0 && slices.Contains(names, d.refused) {
		d.times--
		return nil, ErrUnavailable
	}
	return d.MemoryCatalog.Rooms(ctx, names)
}

func TestADroppedDatabaseTakesNoSizeAway(t *testing.T) {
	catalog := &dropping{MemoryCatalog: manyProjects(100), refused: "shop_030", times: 1}
	if list, err := NewService(catalog, Policy{}).List(t.Context()); err != nil || measured(list) != 100 {
		t.Fatalf("the whole list: %d of 100 measured, %v", measured(list), err)
	}
	// One that PostgreSQL can never measure costs only those that are asked with it their size.
	catalog.times = 1000
	if list, err := NewService(catalog, Policy{}).ListReady(t.Context()); err != nil || list.SizesPending || measured(list) != 100-sizesAtOnce {
		t.Fatalf("%d of 100 measured, pending %t, %v", measured(list), list.SizesPending, err)
	}
}

func TestSearchFindsADatabaseBeyondTheList(t *testing.T) {
	svc := NewService(manyProjects(620), Policy{})
	if got, err := svc.Search(t.Context(), "shop_619", 20); err != nil || len(got.Hits) != 1 || got.Truncated {
		t.Fatalf("%+v %v", got, err)
	}
	if list, err := svc.List(t.Context()); err != nil || len(list.Databases) != 500 || !list.Truncated || measured(list) != 500 {
		t.Fatalf("%d databases, %v", len(list.Databases), err)
	}
}
