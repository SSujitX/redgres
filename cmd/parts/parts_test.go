package main

import (
	"bytes"
	"debug/buildinfo"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	two   = "Redistribution and use in source and binary\nforms, with or without modification, are permitted"
	three = two + "\n * Neither the name of X may be used to\n * endorse or promote products derived from this software"
	mit   = "Permission is hereby granted, free of charge, to any person obtaining\na copy of this software and more"
)

func TestKnown(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"Redgres":            {read(t, "../../LICENSE"), []string{"Apache-2.0"}},
		"the fonts":          {read(t, "../../web/src/fonts/OFL.txt"), []string{"OFL-1.1"}},
		"the icons":          {read(t, "../../web/src/components/icons-LICENSE.txt"), []string{"MIT"}},
		"two conditions":     {two, []string{"BSD-2-Clause"}},
		"three conditions":   {three, []string{"BSD-3-Clause"}},
		"one of each":        {two + "\n\n" + three, []string{"BSD-3-Clause", "BSD-2-Clause"}},
		"several in a file":  {"SQLite\n" + mit + "\n" + three, []string{"MIT", "BSD-3-Clause"}},
		"copyleft":           {"GNU GENERAL PUBLIC LICENSE\n  Version 3", []string{"GPL"}},
		"copyleft of a part": {mit + "\nlib/x is under the Mozilla Public License 2.0", []string{"MIT", "MPL"}},
		"not free":           {"Business Source License 1.1", []string{"BUSL"}},
		"nothing to know":    {"All rights reserved.", nil},
	} {
		if got := known(c.text); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestJudge(t *testing.T) {
	good := []part{
		{name: "a", texts: []text{{"LICENSE", mit}, {"PATENTS", "a grant"}}},
		{name: "github.com/modelcontextprotocol/go-sdk", texts: []text{{"LICENSE", mit + " Creative Commons Attribution 4.0 International"}}},
		{name: "copied", licences: []string{"CC0-1.0"}},
	}
	if err := judge(good); err != nil {
		t.Fatal(err)
	}
	if want := []string{"MIT"}; !slices.Equal(good[0].licences, want) || !slices.Equal(good[1].licences, want) {
		t.Fatalf("licences = %q and %q, want %q", good[0].licences, good[1].licences, want)
	}
	for want, p := range map[string]part{
		"a v1 has no licence":                               {},
		"a v1: nobody knows the licence in COPYING":         {texts: []text{{"LICENSE", mit}, {"COPYING", "ask me"}}},
		"a v1: GPL is not one of the allowed licences":      {texts: []text{{"LICENSE", mit + "\n or the GNU General Public License"}}},
		"a v1: CC-BY-4.0 is not one of the allowed licence": {texts: []text{{"LICENSE", "Creative Commons Attribution 4.0 International"}}},
	} {
		p.name, p.version = "a", "v1"
		if err := judge([]part{p, good[0]}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

// Both the names and the licences are those of the real program. What is in the page is looked
// at where it is built, because only there are its packages.
func TestModulesOfRedgres(t *testing.T) {
	program := "github.com/SSujitX/redgres/cmd/redgres"
	dirs, versions, err := listed(t.Context(), "../..", program, "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	if err != nil {
		t.Fatal(err)
	}
	info := &buildinfo.BuildInfo{Path: program, GoVersion: "go1.27.5", Settings: []debug.BuildSetting{
		{Key: "GOOS", Value: "linux"}, {Key: "GOARCH", Value: "amd64"}, {Key: "CGO_ENABLED", Value: "0"},
	}}
	for path, version := range versions {
		info.Deps = append(info.Deps, &debug.Module{Path: path, Version: version})
	}
	if len(dirs["github.com/jackc/pgx/v5"]) < 2 || len(info.Deps) < 20 {
		t.Fatalf("%d modules, pgx in %q", len(info.Deps), dirs["github.com/jackc/pgx/v5"])
	}
	parts, err := modulesOf(t.Context(), "../..", info)
	if err != nil {
		t.Fatal(err)
	}
	if err := judge(parts); err != nil {
		t.Fatal(err)
	}
	if last := parts[len(parts)-1]; last.purl != "pkg:golang/std@1.27.5" || !slices.Equal(last.licences, []string{"BSD-3-Clause"}) {
		t.Fatalf("Go itself = %s %q", last.purl, last.licences)
	}

	info.Deps[0].Version = "v0.0.1"
	if _, err := modulesOf(t.Context(), "../..", info); err == nil || !strings.Contains(err.Error(), "build it from this source") {
		t.Fatalf("a program from another source: %v", err)
	}
}

func TestPackagesOfThePage(t *testing.T) {
	web := t.TempDir()
	page := func(path, content string) {
		t.Helper()
		write(t, filepath.Join(web, filepath.FromSlash(path)), content)
	}
	page("package.json", `{"dependencies": {"react-dom": "2.0.0"}, "devDependencies": {"jsdom": "9.0.0"}}`)
	page("bun.lock", `"react-dom": ["react-dom@2.0.0", "", {}, "sha512-cmQ="],
"scheduler": ["scheduler@0.1.0", "", {}, "sha512-c2M="],
`)
	page("node_modules/react-dom/package.json", `{"name": "react-dom", "version": "2.0.0", "license": "MIT", "dependencies": {"scheduler": "^0.1.0"}}`)
	page("node_modules/react-dom/LICENSE", mit)
	page("node_modules/scheduler/package.json", `{"name": "scheduler", "version": "0.1.0", "license": "MIT"}`)
	page("node_modules/scheduler/LICENSE", mit)
	page("src/main.tsx", `/** The "start". */
import { a } from "./a"; // not "jsdom"
import {
  createRoot,
} from "react-dom/client";
export type Kind = "jsdom" | "other";
const example = `+"`"+`
import { JSDOM } from "jsdom";`+"`"+`;`)
	page("src/a.test.tsx", `import "jsdom";`)
	page("src/test/help.ts", `import "jsdom";`)

	parts, err := packagesOf(web)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0].purl != "pkg:npm/react-dom@2.0.0" || parts[0].sha512 != "cmQ=" || parts[1].purl != "pkg:npm/scheduler@0.1.0" || parts[1].sha512 != "c2M=" {
		t.Fatalf("parts = %+v", parts)
	}

	for _, c := range []struct{ path, content, want string }{
		{"src/b.ts", `import "react-dom"; import x from "jsdom/lib";`, "uses jsdom, which is not under dependencies"},
		{"src/b.ts", "const x = 1;\nawait import(\"jsdom\");", "uses jsdom, which is not under dependencies"},
		{"src/b.css", "/* ours */\n@import \"@other/theme/a.css\";", "uses @other/theme, which is not under dependencies"},
		{"node_modules/scheduler/package.json", `{"name": "scheduler", "version": "0.1.0", "license": "GPL-3.0"}`, `scheduler says GPL-3.0, and its texts say ["MIT"]`},
		{"node_modules/scheduler/package.json", `{"name": "scheduler", "version": "0.2.0", "license": "MIT"}`, "web/bun.lock does not have scheduler 0.2.0"},
	} {
		path := filepath.Join(web, filepath.FromSlash(c.path))
		before, missing := os.ReadFile(path)
		page(c.path, c.content)
		if _, err := packagesOf(web); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.path, err, c.want)
		}
		if missing != nil {
			_ = os.Remove(path)
		} else {
			page(c.path, string(before))
		}
	}
}

func TestCopiesAreNamedForReaders(t *testing.T) {
	notices := read(t, "../../THIRD_PARTY_NOTICES.md")
	parts, err := copiesIn("../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := judge(parts); err != nil {
		t.Fatal(err)
	}
	for _, c := range copied {
		_, short, _ := strings.Cut(c.name, "/")
		if line := lineWith(notices, "`"+c.name+"`"); line == "" {
			line = lineWith(notices, "`"+short+"`")
			if short == "" || !strings.Contains(line, c.version) {
				t.Errorf("THIRD_PARTY_NOTICES.md does not name %s %s", c.name, c.version)
			}
		} else if !strings.Contains(line, c.version) {
			t.Errorf("THIRD_PARTY_NOTICES.md has another version of %s than %s", c.name, c.version)
		}
	}
}

func lineWith(content, words string) string {
	for line := range strings.Lines(content) {
		if strings.Contains(line, words) {
			return line
		}
	}
	return ""
}

func TestWhatIsWritten(t *testing.T) {
	program := filepath.Join(t.TempDir(), "redgres")
	write(t, program, "a program")
	parts := []part{
		{name: "a", version: "v1", purl: "pkg:golang/a@v1", sum: "h1:x", texts: []text{{"LICENSE", mit + "\n"}}},
		{name: "b", version: "2", purl: "pkg:npm/b@2", sha512: base64.StdEncoding.EncodeToString([]byte("sum")), texts: []text{{"LICENSE", mit}, {"NOTICE", "Written by <B>\n" + three}}},
	}
	if err := judge(parts); err != nil {
		t.Fatal(err)
	}

	notices := string(noticesOf("1.2.3", parts))
	line := strings.Repeat("-", 80)
	for _, want := range []string{"Redgres 1.2.3 is under", "\na v1: MIT\n", "\nb 2: BSD-3-Clause, MIT\n", line + "\na\nb\n" + line + "\n\n" + mit, line + "\nb\n" + line + "\n\nWritten by <B>\n" + three + "\n"} {
		if !strings.Contains(notices, want) {
			t.Errorf("the notices do not have %q:\n%s", want, notices)
		}
	}
	if strings.Count(notices, mit) != 1 {
		t.Errorf("the notices repeat a text:\n%s", notices)
	}

	info := &buildinfo.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.time", Value: "2026-12-30T00:00:00Z"}}}
	raw, err := cycloneDX(program, "1.2.3", info, parts)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := cycloneDX(program, "1.2.3", info, parts); !bytes.Equal(raw, again) {
		t.Fatal("the same program gives two lists")
	}
	var list bom
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if list.Format != "CycloneDX" || list.Spec != "1.6" || list.Metadata.Timestamp != "2026-12-30T00:00:00Z" || list.Metadata.Component.Version != "1.2.3" || len(list.Components) != 2 {
		t.Fatalf("list = %+v", list)
	}
	if b := list.Components[1]; b.URL != "pkg:npm/b@2" || b.Hashes[0] != (hash{"SHA-512", "73756d"}) || len(b.Licences) != 2 || b.Licences[0].License.ID != "BSD-3-Clause" {
		t.Fatalf("component = %+v", b)
	}
	if uses := list.Dependencies[0]; !slices.Equal(uses.Uses, []string{"pkg:golang/a@v1", "pkg:npm/b@2"}) {
		t.Fatalf("dependencies = %+v", uses)
	}
}
