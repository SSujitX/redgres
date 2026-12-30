package httpapi

import (
	"encoding"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	documentedRoute = regexp.MustCompile("(GET|POST|PUT|PATCH|DELETE)[ |*`]{1,6}(/api/v1/[A-Za-z0-9/{}_.-]*)")
	placeholder     = regexp.MustCompile(`\{[^}]*\}`)
)

// noRoutes are those of which the document says that they do not exist.
var noRoutes = []string{
	"POST /api/v1/auth/reauth", "POST /api/v1/postgres/databases/{}", "POST /api/v1/postgres/databases/{}/rotate",
	"POST /api/v1/redis/users/{}", "POST /api/v1/redis/users/{}/rotate", "DELETE /api/v1/redis/users",
}

func apiDocument(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTheDocumentHasEveryRouteAndNoOther(t *testing.T) {
	document := apiDocument(t)
	documented := map[string]bool{}
	for _, found := range documentedRoute.FindAllStringSubmatch(document, -1) {
		documented[found[1]+" "+placeholder.ReplaceAllString(found[2], "{}")] = true
	}
	srv, _ := testServer(t, nil)
	routes := map[string]bool{}
	for _, e := range srv.endpoints() {
		route := e.method + " " + placeholder.ReplaceAllString(e.path, "{}")
		routes[route] = true
		if !documented[route] {
			t.Errorf("docs/API.md does not have %s %s", e.method, e.path)
		}
		for _, name := range arguments(e) {
			if !strings.Contains(e.path, "{"+name+"}") && !regexp.MustCompile("[`\"?&, ]"+name+"[`\"=,: ]").MatchString(document) {
				t.Errorf("docs/API.md does not have %q of %s %s", name, e.method, e.path)
			}
		}
	}
	for _, route := range noRoutes {
		if routes[route] {
			t.Errorf("%s exists by now", route)
		}
		routes[route] = true
	}
	for route := range documented {
		if !routes[route] {
			t.Errorf("docs/API.md has %s, which is no route", route)
		}
	}
}

// bodies are what the routes take and answer.
func bodies(t *testing.T) []reflect.Type {
	srv, _ := testServer(t, nil)
	types := []reflect.Type{
		reflect.TypeFor[backupsBody](), reflect.TypeFor[apiKeysBody](), reflect.TypeFor[alertsBody](),
		reflect.TypeFor[struct {
			domainLook
			RequestID string `json:"request_id"`
		}](),
	}
	for _, e := range srv.endpoints() {
		for _, of := range []reflect.Type{e.body, e.answer} {
			if of != nil {
				types = append(types, of)
			}
		}
	}
	return types
}

func TestTheDocumentHasEveryNameOfABody(t *testing.T) {
	document, seen := apiDocument(t), map[reflect.Type]bool{}
	var look func(of reflect.Type)
	look = func(of reflect.Type) {
		for of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice || of.Kind() == reflect.Map {
			of = of.Elem()
		}
		if of.Kind() != reflect.Struct || seen[of] || ownJSON(of) {
			return
		}
		seen[of] = true
		for field := range jsonFields(of) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name != "-" && !regexp.MustCompile("[`\".]"+name+"[`\".:]").MatchString(document) {
				t.Errorf("docs/API.md does not have %q of %s", name, of)
			}
			look(field.Type)
		}
	}
	for _, of := range bodies(t) {
		look(of)
	}
	if len(seen) < 100 {
		t.Fatalf("%d bodies", len(seen))
	}
}

// ownJSON says that a type writes itself, as a time does.
func ownJSON(of reflect.Type) bool {
	for _, own := range []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[json.Unmarshaler](), reflect.TypeFor[encoding.TextMarshaler]()} {
		if of.Implements(own) || reflect.PointerTo(of).Implements(own) {
			return true
		}
	}
	return false
}

// written are the examples whose answer the handler writes as a map, by their first names.
// The tests of these handlers have their names.
var written = []string{
	"csrf_token owner request_id",
	"capabilities csrf_token expert_tools owner request_id sign_in system tool_links version",
	"request_id terminal",
	"tool_links",
	"in_progress operation steps",
	"launch_url request_id",
	"email master_password password request_id",
	"hostnames origin_ip replace_existing zone",
	"bootstrap_closed bootstrap_still_open bootstrap_ufw_attempted bootstrap_ufw_removed ok request_id",
	"access bootstrap_still_open ok request_id",
	"error request_id",
	"at findings from kind serious server text title",
}

// Every example has exactly the names that the server writes or reads.
func TestTheExamplesOfTheDocumentAreTrue(t *testing.T) {
	types := bodies(t)
	lines, seen := strings.Split(apiDocument(t), "\n"), 0
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "```json" {
			continue
		}
		start := i + 1
		for i++; strings.TrimSpace(lines[i]) != "```"; i++ {
		}
		text := strings.Join(lines[start:i], "\n")
		if strings.HasPrefix(text, `"`) { // a part of an answer
			text = "{" + text + "}"
		}
		var example map[string]any
		if err := json.Unmarshal([]byte(text), &example); err != nil {
			t.Errorf("docs/API.md:%d is no JSON: %v", start+1, err)
			continue
		}
		seen++
		if slices.Contains(written, strings.Join(slices.Sorted(maps.Keys(example)), " ")) {
			continue
		}
		var best []string
		for n, of := range types {
			if differs := differences(of, example, ""); n == 0 || len(differs) < len(best) {
				best = differs
			}
		}
		if len(best) > 0 {
			t.Errorf("docs/API.md:%d: %s", start+1, strings.Join(best, ", "))
		}
	}
	if seen < 40 {
		t.Fatalf("%d examples", seen)
	}
}

// differences are the names that an example has and the server does not know, and those that
// it always writes and the example does not have.
func differences(of reflect.Type, value any, at string) (out []string) {
	for of.Kind() == reflect.Pointer {
		of = of.Elem()
	}
	if ownJSON(of) {
		return nil
	}
	switch value := value.(type) {
	case []any:
		if of.Kind() != reflect.Slice {
			return []string{at + " is no list"}
		}
		for i, one := range value {
			out = append(out, differences(of.Elem(), one, fmt.Sprintf("%s[%d]", at, i))...)
		}
	case map[string]any:
		if _, shortened := value["…"]; shortened || of.Kind() == reflect.Interface {
			return nil
		}
		if of.Kind() == reflect.Map {
			for name, one := range value {
				out = append(out, differences(of.Elem(), one, at+"."+name)...)
			}
			return out
		}
		if of.Kind() != reflect.Struct {
			return []string{at + " is no object"}
		}
		known := map[string]bool{}
		for field := range jsonFields(of) {
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			known[name] = true
			if one, there := value[name]; there {
				out = append(out, differences(field.Type, one, at+"."+name)...)
			} else if !strings.Contains(options, "omit") && name != "-" {
				out = append(out, "without "+at+"."+name)
			}
		}
		for name := range value {
			if !known[name] {
				out = append(out, "the server has no "+at+"."+name)
			}
		}
	}
	return out
}

// jsonFields are the fields of a struct with those of the ones it embeds.
func jsonFields(of reflect.Type) func(yield func(reflect.StructField) bool) {
	return func(yield func(reflect.StructField) bool) {
		for field := range of.Fields() {
			if field.Anonymous && field.Tag.Get("json") == "" {
				inner := field.Type
				if inner.Kind() == reflect.Pointer {
					inner = inner.Elem()
				}
				for one := range jsonFields(inner) {
					if !yield(one) {
						return
					}
				}
				continue
			}
			if field.IsExported() && !yield(field) {
				return
			}
		}
	}
}
