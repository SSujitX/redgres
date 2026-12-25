package backupwork

import (
	"strings"
	"testing"
	"time"
)

func TestAnOrderSaysOnlyWhatRootCanDecide(t *testing.T) {
	id := strings.Repeat("ab", 16)
	good := Order{ID: id, At: time.Now(), Backup: id}
	owner := &Owner{Name: "admin", Hash: "$argon2id$x"}
	for name, change := range map[string]func(*Order){
		"no number":               func(o *Order) { o.ID = "" },
		"no backup":               func(o *Order) { o.Backup = "../x" },
		"no time":                 func(o *Order) { o.At = time.Time{} },
		"a name that is none":     func(o *Order) { o.Only = []string{"a\x00b"} },
		"a skipped name too long": func(o *Order) { o.Skip = []string{strings.Repeat("a", 64)} },
		"an extension of no name": func(o *Order) { o.Extensions = []string{""} },
		"an owner without a hash": func(o *Order) { o.Owner = &Owner{Name: "admin"} },
		"an owner with one database": func(o *Order) {
			o.Only, o.Owner = []string{"shop"}, owner
		},
	} {
		o := good
		if change(&o); o.Validate() == nil {
			t.Errorf("%s: the order was taken", name)
		}
	}
	good.Owner, good.ReplaceOwner, good.Skip, good.Extensions = owner, "admin", []string{"geo"}, []string{"uuid-ossp"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{`{}`, `{"id":"` + id + `","unknown":1}`, ``} {
		if _, err := ReadOrder(strings.NewReader(text)); err == nil {
			t.Errorf("%q was read as an order", text)
		}
	}
}
