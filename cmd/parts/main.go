// Command parts says what a release of Redgres is made of (NFR-007). It asks the built program
// for its Go modules and web/ for the packages of the page, looks at their licences, and writes
//
//   - the list of all parts as CycloneDX, which is published beside the package, and
//   - the texts of the licences, which have to go along with the program.
//
// It ends with 1 when a licence is not known or not allowed.
//
//	go run ./cmd/parts -program redgres -version 1.6.3 -sbom parts.cdx.json -notices notices.txt
//
// Without -sbom and -notices it only looks.
package main

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// part is something of others that a server gets with Redgres.
type part struct {
	name, version string
	purl          string
	sum           string // of a module, from go.sum
	sha512        string // of a package, from bun.lock
	texts         []text
	licences      []string
}

// text is one file of a licence.
type text struct{ file, content string }

// copied is what stands in this repository as a copy. THIRD_PARTY_NOTICES.md says the same to
// people who read the source.
var copied = []struct{ name, version, licence, file string }{
	{"@fontsource-variable/red-hat-display", "5.3.1", "OFL-1.1", "web/src/fonts/OFL.txt"},
	{"@fontsource-variable/red-hat-text", "5.3.1", "OFL-1.1", "web/src/fonts/OFL.txt"},
	{"@fontsource-variable/red-hat-mono", "5.3.1", "OFL-1.1", "web/src/fonts/OFL.txt"},
	{"@phosphor-icons/core", "2.1.1", "MIT", "web/src/components/icons-LICENSE.txt"},
	// Its makers ask for nothing, so no text goes along.
	{"simple-icons", "16.41.0", "CC0-1.0", ""},
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("parts", flag.ContinueOnError)
	program := flags.String("program", "", "the built program")
	version := flags.String("version", "0.0.0", "its version")
	root := flags.String("root", ".", "the repository")
	sbom := flags.String("sbom", "", "file for the list of parts")
	notices := flags.String("notices", "", "file for the texts of the licences")
	if err := flags.Parse(args); err != nil {
		return err
	}
	info, err := buildinfo.ReadFile(*program)
	if err != nil {
		return err
	}
	modules, err := modulesOf(ctx, *root, info)
	if err != nil {
		return err
	}
	packages, err := packagesOf(filepath.Join(*root, "web"))
	if err != nil {
		return err
	}
	copies, err := copiesIn(*root)
	if err != nil {
		return err
	}
	parts := slices.Concat(modules, packages, copies)
	if err := judge(parts); err != nil {
		return err
	}
	if *sbom != "" {
		raw, err := cycloneDX(*program, *version, info, parts)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*sbom, raw, 0o644); err != nil {
			return err
		}
	}
	if *notices != "" {
		if err := os.WriteFile(*notices, noticesOf(*version, parts), 0o644); err != nil {
			return err
		}
	}
	count := map[string]int{}
	for _, p := range parts {
		for _, licence := range p.licences {
			count[licence]++
		}
	}
	var counted []string
	for _, licence := range slices.Sorted(maps.Keys(count)) {
		counted = append(counted, fmt.Sprintf("%d with %s", count[licence], licence))
	}
	_, err = fmt.Fprintf(out, "%d parts, all with a licence that is allowed: %s\n", len(parts), strings.Join(counted, ", "))
	return err
}

// modulesOf are the Go modules in a program, and Go itself. The program knows their names, and
// "go list" where their files are. Both have to say the same, or the list is of another program.
func modulesOf(ctx context.Context, root string, info *buildinfo.BuildInfo) ([]part, error) {
	setting := map[string]string{}
	for _, s := range info.Settings {
		setting[s.Key] = s.Value
	}
	dirs, versions, err := listed(ctx, root, info.Path, "GOOS="+setting["GOOS"], "GOARCH="+setting["GOARCH"], "CGO_ENABLED="+setting["CGO_ENABLED"])
	if err != nil {
		return nil, err
	}
	var parts []part
	for _, module := range info.Deps {
		if module.Replace != nil {
			module = module.Replace
		}
		if versions[module.Path] != module.Version {
			return nil, fmt.Errorf("the program has %s %s, and the source has %q: build it from this source", module.Path, module.Version, versions[module.Path])
		}
		texts, err := textsIn(dirs[module.Path]...)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part{name: module.Path, version: module.Version, sum: module.Sum, texts: texts,
			purl: "pkg:golang/" + strings.ToLower(module.Path) + "@" + module.Version})
	}
	goroot, err := goCommand(ctx, root, nil, "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	texts, err := textsIn(strings.TrimSpace(string(goroot)))
	if err != nil {
		return nil, err
	}
	version := strings.TrimPrefix(info.GoVersion, "go")
	return append(parts, part{name: "std", version: version, texts: texts, purl: "pkg:golang/std@" + version}), nil
}

// listed are the folders of each module that the program is built from, the one of the module
// itself first: a package that somebody took over can have a licence of its own.
func listed(ctx context.Context, root, program string, env ...string) (map[string][]string, map[string]string, error) {
	raw, err := goCommand(ctx, root, env, "list", "-deps", "-json=Dir,Module", program)
	if err != nil {
		return nil, nil, err
	}
	dirs, versions := map[string][]string{}, map[string]string{}
	for decoder := json.NewDecoder(bytes.NewReader(raw)); ; {
		var found struct {
			Dir    string
			Module *struct {
				Path, Version, Dir string
				Main               bool
				Replace            *struct{ Path, Version string }
			}
		}
		if err := decoder.Decode(&found); errors.Is(err, io.EOF) {
			return dirs, versions, nil
		} else if err != nil {
			return nil, nil, err
		}
		module := found.Module
		if module == nil || module.Main {
			continue
		}
		if module.Replace != nil {
			module.Path, module.Version = module.Replace.Path, module.Replace.Version
		}
		versions[module.Path] = module.Version
		if len(dirs[module.Path]) == 0 {
			dirs[module.Path] = []string{module.Dir}
		}
		for dir := found.Dir; len(dir) > len(module.Dir); dir = filepath.Dir(dir) {
			if !slices.Contains(dirs[module.Path], dir) {
				dirs[module.Path] = append(dirs[module.Path], dir)
			}
		}
	}
}

func goCommand(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir, cmd.Stderr, cmd.Env = dir, os.Stderr, append(os.Environ(), env...)
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w", strings.Join(args, " "), err)
	}
	return raw, nil
}

type manifest struct {
	Name, Version, License string
	Dependencies           map[string]string
}

func readManifest(dir string) (m manifest, err error) {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

// packagesOf are the packages that "bun run build" puts into the page: the dependencies of
// web/package.json and what they need. Those for development stay out, so the page may not use one.
func packagesOf(web string) ([]part, error) {
	page, err := readManifest(web)
	if err != nil {
		return nil, err
	}
	lock, err := os.ReadFile(filepath.Join(web, "bun.lock"))
	if err != nil {
		return nil, err
	}
	var parts []part
	seen := map[string]bool{}
	var add func(from, name string) error
	add = func(from, name string) error {
		dir := filepath.Join(from, "node_modules", name)
		if _, err := os.Stat(dir); err != nil && from != web {
			dir = filepath.Join(web, "node_modules", name)
		}
		if seen[dir] {
			return nil
		}
		seen[dir] = true
		m, err := readManifest(dir)
		if err != nil {
			return fmt.Errorf("%w (\"bun ci\" in web/ brings the packages)", err)
		}
		texts, err := textsIn(dir)
		if err != nil {
			return err
		}
		p := part{name: m.Name, version: m.Version, texts: texts, purl: npmURL(m.Name, m.Version)}
		if found := regexp.MustCompile(regexp.QuoteMeta(`"`+m.Name+"@"+m.Version+`"`) + `.*"sha512-([^"]+)"`).FindSubmatch(lock); found != nil {
			p.sha512 = string(found[1])
		} else {
			return fmt.Errorf("web/bun.lock does not have %s %s", m.Name, m.Version)
		}
		if m.License != "" && !slices.Contains(knownIn(texts), m.License) {
			return fmt.Errorf("%s says %s, and its texts say %q", m.Name, m.License, knownIn(texts))
		}
		parts = append(parts, p)
		for _, needs := range slices.Sorted(maps.Keys(m.Dependencies)) {
			if err := add(dir, needs); err != nil {
				return err
			}
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(page.Dependencies)) {
		if err := add(web, name); err != nil {
			return nil, err
		}
	}
	return parts, onlyImports(filepath.Join(web, "src"), page.Dependencies)
}

// The statements at the top of a file, and what it brings later. Further down can be examples
// for the reader of the documentation.
var (
	head    = regexp.MustCompile(`^(?:\s+|//[^\n]*|/\*[\s\S]*?\*/|(?:@?import\b[^"'` + "`" + `;=]*|export\b[^"'` + "`" + `;=]*\bfrom\s*)["'][^"']+["'][^\n;]*;?)+`)
	imports = regexp.MustCompile(`["']((?:@[a-z0-9-]+/)?[a-z0-9][a-z0-9._-]*)(?:/[^"']*)?["']`)
	later   = regexp.MustCompile(`\b(?:import|require)\(\s*["'][^"']+["']`)
	remarks = regexp.MustCompile(`//[^\n]*|/\*[\s\S]*?\*/`)
)

func onlyImports(source string, allowed map[string]string) error {
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "test" { // helpers of the tests
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(entry.Name(), ".test.") || !slices.Contains([]string{".ts", ".tsx", ".css"}, filepath.Ext(path)) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		statements := remarks.ReplaceAll(head.Find(raw), nil)
		for _, call := range later.FindAll(raw, -1) {
			statements = append(statements, call...)
		}
		for _, found := range imports.FindAllSubmatch(statements, -1) {
			if name := string(found[1]); allowed[name] == "" {
				return fmt.Errorf("%s uses %s, which is not under dependencies in web/package.json", path, name)
			}
		}
		return nil
	})
}

func copiesIn(root string) ([]part, error) {
	var parts []part
	for _, c := range copied {
		p := part{name: c.name, version: c.version, purl: npmURL(c.name, c.version), licences: []string{c.licence}}
		if c.file != "" {
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(c.file)))
			if err != nil {
				return nil, err
			}
			p.texts = []text{{filepath.Base(c.file), string(raw)}}
		}
		parts = append(parts, p)
	}
	return parts, nil
}

func npmURL(name, version string) string {
	return "pkg:npm/" + strings.Replace(name, "@", "%40", 1) + "@" + version
}
