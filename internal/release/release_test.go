package release

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCompatibilityPolicyRevision(t *testing.T) {
	if CompatibilityPolicyRevision != "2" {
		t.Fatalf("CompatibilityPolicyRevision = %q", CompatibilityPolicyRevision)
	}
}

func TestParseExpectedPostgreSQLMajor(t *testing.T) {
	t.Parallel()
	ok := []struct {
		in   string
		want int
	}{
		{in: "17", want: 17},
		{in: "18", want: 18},
		{in: "19", want: 19},
	}
	for _, tc := range ok {
		got, err := ParseExpectedPostgreSQLMajor(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q: got %d want %d", tc.in, got, tc.want)
		}
		if !SupportedPostgreSQLMajor(got) {
			t.Fatalf("%q: parsed major is not supported", tc.in)
		}
	}

	denied := []string{
		"", "latest", "latest-tested", "18.7", "17.12", "19.0", "16", "20", "8.8",
		"18.0", "017", "+19", "19-rc1", "19rc1", "v19", " 19",
	}
	for _, in := range denied {
		got, err := ParseExpectedPostgreSQLMajor(in)
		if err == nil {
			t.Fatalf("%q: accepted as %d", in, got)
		}
		if got != 0 {
			t.Fatalf("%q: got %d on error", in, got)
		}
	}
}

func TestParseExpectedRedisSeries(t *testing.T) {
	t.Parallel()
	ok := []string{"8.2", "8.8", "8.12"}
	for _, in := range ok {
		got, err := ParseExpectedRedisSeries(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got != in {
			t.Fatalf("%q: got %q", in, got)
		}
		if !SupportedRedisSeries(got) {
			t.Fatalf("%q: parsed series is not supported", in)
		}
	}

	denied := []string{
		"", "latest", "latest-tested", "8.8.6", "8.12.2", "8.1", "8.10", "8.10.1", "8.14",
		"8.0", "7.2", "8", "8.8.0", "8.2-rc1", "8.12-pre", "v8.8", "08.8", "8.012",
	}
	for _, in := range denied {
		got, err := ParseExpectedRedisSeries(in)
		if err == nil {
			t.Fatalf("%q: accepted as %q", in, got)
		}
		if got != "" {
			t.Fatalf("%q: got %q on error", in, got)
		}
	}
}

func TestExpectedValuesCannotWidenSupport(t *testing.T) {
	t.Parallel()
	if SupportedPostgreSQLMajor(16) || SupportedPostgreSQLMajor(20) || SupportedPostgreSQLMajor(0) {
		t.Fatal("unsupported PostgreSQL majors must stay unsupported")
	}
	if SupportedRedisSeries("8.10") || SupportedRedisSeries("8.10.1") || SupportedRedisSeries("latest") || SupportedRedisSeries("") {
		t.Fatal("unsupported Redis series must stay unsupported")
	}
	if _, err := ParseExpectedPostgreSQLMajor("20"); err == nil {
		t.Fatal("expected major 20 must not widen support")
	}
	if _, err := ParseExpectedRedisSeries("8.10"); err == nil {
		t.Fatal("expected series 8.10 must not widen support")
	}
}

func TestPostgreSQLMajorFromVersionNum(t *testing.T) {
	t.Parallel()
	cases := []struct {
		num  int
		want int
		ok   bool
	}{
		{num: 170011, want: 17, ok: true},
		{num: 180006, want: 18, ok: true},
		{num: 160000, want: 16, ok: true},
		{num: 0, want: 0, ok: false},
		{num: 90600, want: 9, ok: true},
	}
	for _, tc := range cases {
		got, ok := PostgreSQLMajorFromVersionNum(tc.num)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("version_num %d: got (%d, %v) want (%d, %v)", tc.num, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRedisSeriesFromVersion(t *testing.T) {
	t.Parallel()
	ok := []struct {
		in   string
		want string
	}{
		{in: "8.8.2", want: "8.8"},
		{in: "8.2.9", want: "8.2"},
		{in: "8.10.1", want: "8.10"},
		{in: "8.2.0", want: "8.2"},
		{in: "8.12.2", want: "8.12"},
	}
	for _, tc := range ok {
		got, err := RedisSeriesFromVersion(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q: got %q want %q", tc.in, got, tc.want)
		}
	}

	denied := []string{
		"", "garbage", "8.8", "8.8.2-rc1", "8.8.2-pre", "8.8.2rc1",
		"8.8.2-alpine", "v8.8.2", "8.8.2.1", "latest", "8.10.1-rc1",
	}
	for _, in := range denied {
		got, err := RedisSeriesFromVersion(in)
		if err == nil {
			t.Fatalf("%q: accepted as %q", in, got)
		}
		if got != "" {
			t.Fatalf("%q: got %q on error", in, got)
		}
	}
}

func pins() []string {
	var all []string
	for _, series := range redisSeries {
		all = append(all, RedisImage(series))
	}
	for _, major := range PostgreSQLMajors {
		all = append(all, LiveTestPostgres[major])
	}
	return all
}

func TestPinsAreDigestsOfTheirVersion(t *testing.T) {
	t.Parallel()
	exact := regexp.MustCompile(`^(redis:[0-9]+\.[0-9]+\.[0-9]+|postgres:[0-9]+\.[0-9]+)@sha256:[0-9a-f]{64}$`)
	for _, pin := range pins() {
		if !exact.MatchString(pin) {
			t.Errorf("not an exact version with its digest: %q", pin)
		}
	}
	for _, series := range redisSeries {
		if version := RedisImageVersion(RedisImage(series)); !strings.HasPrefix(version, series+".") {
			t.Errorf("the image of %s has version %q", series, version)
		}
	}
	if NewestRedis != redisSeries[0] || len(redisImages) != len(redisSeries) || len(LiveTestPostgres) != len(PostgreSQLMajors) {
		t.Error("the lists do not fit together")
	}
	if PgBouncerProbeSQL != "SHOW VERSION" {
		t.Errorf("PgBouncerProbeSQL = %q", PgBouncerProbeSQL)
	}
}

func TestRedisImageVersion(t *testing.T) {
	t.Parallel()
	for image, want := range map[string]string{
		"redis:8.2.9": "8.2.9", "redis:8.12.2@sha256:abc": "8.12.2",
		"redis:8.10.5": "", "redis:latest": "", "redis:8.12": "", "redis:8.12.2-alpine": "", "mine/redis:8.12.2": "", "8.12.2": "", "": "",
	} {
		if got := RedisImageVersion(image); got != want {
			t.Errorf("%q: %q", image, got)
		}
	}
}

func TestNewerRedis(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"8.12.0", "8.8.6", true}, {"8.8.6", "8.12.0", false}, {"8.2.13", "8.2.9", true}, {"8.2.9", "8.2.13", false},
		{"8.2.13", "8.2.13", false}, {"latest", "8.2.9", false}, {"8.2.13", "", false}, {"8.12", "8.2.9", false},
	} {
		if NewerRedis(c.a, c.b) != c.want {
			t.Errorf("%q newer than %q: %v", c.a, c.b, !c.want)
		}
	}
}

func TestRedisHasHoles(t *testing.T) {
	t.Parallel()
	for version, want := range map[string]bool{"8.2.9": true, "8.8.2": true, "8.12.1": true, "8.2.13": false, "8.8.6": false, "8.12.2": false, "8.12.10": false, "8.10.1": false, "": false} {
		if RedisHasHoles(version) != want {
			t.Errorf("%q: %v", version, !want)
		}
	}
	for _, series := range redisSeries {
		if RedisHasHoles(RedisImageVersion(RedisImage(series))) {
			t.Errorf("the image of %s has a known hole", series)
		}
	}
}

// The installer, the console and the tests on GitHub have to mean the same images.
func TestPinsAreTheSameEverywhere(t *testing.T) {
	t.Parallel()
	read := func(parts ...string) string {
		raw, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	installer := read("deploy", "lib", "pins.sh")
	for _, series := range redisSeries {
		if !strings.Contains(installer, "    "+series+")\n      printf '%s\\n' '"+RedisImage(series)+"'\n") {
			t.Errorf("pins.sh has another image for Redis %s", series)
		}
	}
	image := regexp.MustCompile(`(?m)_image: "([^"]+)"$`)
	for _, name := range []string{"ci.yml", "release.yml"} {
		found := map[string]bool{}
		for _, m := range image.FindAllStringSubmatch(read(".github", "workflows", name), -1) {
			found[m[1]] = true
		}
		for _, pin := range pins() {
			if !found[pin] {
				t.Errorf("%s does not test %s", name, pin)
			}
			delete(found, pin)
		}
		if len(found) > 0 {
			t.Errorf("%s tests what is not supported: %v", name, found)
		}
	}
	policy := read("docs", "COMPATIBILITY.md")
	for _, pin := range pins() {
		if !strings.Contains(policy, "\n"+pin+"\n") {
			t.Errorf("docs/COMPATIBILITY.md does not name %s", pin)
		}
	}
	for _, m := range regexp.MustCompile(`\bredis:(\d+\.\d+\.\d+)`).FindAllStringSubmatch(read("web", "src", "features", "docs", "commands.ts"), -1) {
		if newest := RedisImageVersion(RedisImage(NewestRedis)); m[1] != newest {
			t.Errorf("a command in the documentation uses Redis %s, and %s is the newest", m[1], newest)
		}
	}
}
