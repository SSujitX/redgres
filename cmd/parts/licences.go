package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const sqlite = "SQLite public domain"

// allowed are the licences that go together with the Apache License 2.0 of Redgres and ask for
// no more than their text beside the program. Another one is a decision of the owner: it goes
// in here together with whatever it asks for.
var allowed = []string{"Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "CC0-1.0", "ISC", "MIT", "OFL-1.1", "Zlib", sqlite}

// besides are texts that lie beside a part and are about something that a server does not get.
var besides = map[string]string{
	"github.com/modelcontextprotocol/go-sdk CC-BY-4.0": "its documentation",
	"modernc.org/memory LICENSE-LOGO":                  "a picture in its description",
}

// phrases are how the licences are told apart: the words that only they have, in small letters
// and with single spaces.
var phrases = []struct{ licence, words string }{
	{"Apache-2.0", "apache license version 2.0, january 2004"},
	{"MIT", "permission is hereby granted, free of charge, to any person obtaining a copy of this software"},
	{"ISC", "distribute this software for any purpose with or without fee is hereby granted"},
	{"OFL-1.1", "sil open font license version 1.1"},
	{"CC0-1.0", "cc0 1.0 universal"},
	{"Zlib", "this software is provided 'as-is', without any express or implied warranty"},
	{sqlite, "all of the code and documentation in sqlite has been dedicated to the public domain"},
	// What Redgres could not simply take along.
	{"GPL", "gnu general public license"},
	{"LGPL", "gnu lesser general public license"},
	{"LGPL", "gnu library general public license"},
	{"AGPL", "gnu affero general public license"},
	{"MPL", "mozilla public license"},
	{"EPL", "eclipse public license"},
	{"CDDL", "common development and distribution license"},
	{"SSPL", "server side public license"},
	{"BUSL", "business source license"},
	{"Commons Clause", "commons clause"},
	{"Elastic License", "elastic license"},
	{"CC-BY-4.0", "creative commons attribution 4.0 international"},
	{"CC-BY-NC", "attribution-noncommercial"},
	{"CC-BY-SA", "attribution-sharealike"},
}

var (
	licenceFile = regexp.MustCompile(`(?i)^(un)?(licen[cs]e|copying|copyright|notice|patents)([-._].*)?$`)
	sourceFile  = regexp.MustCompile(`(?i)\.(go|[cm]?[jt]sx?|json)$`)
	// Some write a list with stars, and each breaks the lines elsewhere.
	spaces = regexp.MustCompile(`[\s*#>"“”]+`)
)

func textsIn(dirs ...string) ([]text, error) {
	var texts []text
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() || !licenceFile.MatchString(entry.Name()) || sourceFile.MatchString(entry.Name()) {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return nil, err
			}
			texts = append(texts, text{entry.Name(), strings.ReplaceAll(string(raw), "\r\n", "\n")})
		}
	}
	return texts, nil
}

// known are the licences in one text, which can be several.
func known(content string) []string {
	plain := strings.TrimSpace(spaces.ReplaceAllString(strings.ToLower(content), " "))
	var found []string
	for _, p := range phrases {
		if strings.Contains(plain, p.words) && !slices.Contains(found, p.licence) {
			found = append(found, p.licence)
		}
	}
	// The third condition is what BSD-2-Clause lacks.
	all, third := strings.Count(plain, "redistribution and use in source and binary forms"), strings.Count(plain, "used to endorse or promote products derived from")
	if third > 0 {
		found = append(found, "BSD-3-Clause")
	}
	if all > third {
		found = append(found, "BSD-2-Clause")
	}
	return found
}

func knownIn(texts []text) []string {
	var found []string
	for _, t := range texts {
		found = append(found, known(t.content)...)
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// judge notes the licences of each part, and names every part that has none, an unknown one or
// one that is not allowed.
func judge(parts []part) error {
	var wrong []error
	for i := range parts {
		p := &parts[i]
		for _, t := range p.texts {
			found := known(t.content)
			// Rights on patents that Google gives in addition.
			if len(found) == 0 && besides[p.name+" "+t.file] == "" && !strings.HasPrefix(strings.ToUpper(t.file), "PATENTS") {
				wrong = append(wrong, fmt.Errorf("%s %s: nobody knows the licence in %s", p.name, p.version, t.file))
			}
			for _, licence := range found {
				if besides[p.name+" "+licence] == "" && !slices.Contains(p.licences, licence) {
					p.licences = append(p.licences, licence)
				}
			}
		}
		slices.Sort(p.licences)
		if len(p.licences) == 0 {
			wrong = append(wrong, fmt.Errorf("%s %s has no licence", p.name, p.version))
		}
		for _, licence := range p.licences {
			if !slices.Contains(allowed, licence) {
				wrong = append(wrong, fmt.Errorf("%s %s: %s is not one of the allowed licences (cmd/parts/licences.go)", p.name, p.version, licence))
			}
		}
	}
	return errors.Join(wrong...)
}
