package main

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// The fields of CycloneDX 1.6 that Redgres fills (https://cyclonedx.org/docs/1.6/json/).
type (
	bom struct {
		Schema       string       `json:"$schema"`
		Format       string       `json:"bomFormat"`
		Spec         string       `json:"specVersion"`
		Serial       string       `json:"serialNumber"`
		Version      int          `json:"version"`
		Metadata     metadata     `json:"metadata"`
		Components   []component  `json:"components"`
		Dependencies []dependency `json:"dependencies"`
	}
	metadata struct {
		Timestamp string    `json:"timestamp,omitempty"`
		Component component `json:"component"`
	}
	component struct {
		Type       string     `json:"type"`
		Ref        string     `json:"bom-ref"`
		Name       string     `json:"name"`
		Version    string     `json:"version"`
		Hashes     []hash     `json:"hashes,omitempty"`
		Licences   []licensed `json:"licenses"`
		URL        string     `json:"purl"`
		Properties []property `json:"properties,omitempty"`
	}
	hash struct {
		Alg     string `json:"alg"`
		Content string `json:"content"`
	}
	licensed struct {
		License license `json:"license"`
	}
	license struct {
		ID   string `json:"id,omitempty"`
		Name string `json:"name,omitempty"`
	}
	property struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	dependency struct {
		Ref  string   `json:"ref"`
		Uses []string `json:"dependsOn,omitempty"`
	}
)

func licensedAs(licences []string) []licensed {
	var out []licensed
	for _, licence := range licences {
		if licence == sqlite { // no name in the list of SPDX
			out = append(out, licensed{license{Name: licence}})
		} else {
			out = append(out, licensed{license{ID: licence}})
		}
	}
	return out
}

// cycloneDX is the same text for the same program, so everybody can make it again.
func cycloneDX(program, version string, info *buildinfo.BuildInfo, parts []part) ([]byte, error) {
	raw, err := os.ReadFile(program)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	id := slices.Clone(sum[:16])
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80 // a UUID of version 8, which may come from anything
	list := bom{Schema: "http://cyclonedx.org/schema/bom-1.6.schema.json", Format: "CycloneDX", Spec: "1.6", Version: 1,
		Serial: fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]),
		Metadata: metadata{Component: component{Type: "application", Ref: "redgres", Name: "redgres", Version: version,
			URL: "pkg:github/ssujitx/redgres@v" + version, Hashes: []hash{{"SHA-256", hex.EncodeToString(sum[:])}}, Licences: licensedAs([]string{"Apache-2.0"})}},
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.time" {
			list.Metadata.Timestamp = setting.Value
		}
	}
	uses := dependency{Ref: "redgres"}
	for _, p := range parts {
		c := component{Type: "library", Ref: p.purl, Name: p.name, Version: p.version, URL: p.purl, Licences: licensedAs(p.licences)}
		if p.sha512 != "" {
			sum, err := base64.StdEncoding.DecodeString(p.sha512)
			if err != nil {
				return nil, fmt.Errorf("the sum of %s in web/bun.lock: %w", p.name, err)
			}
			c.Hashes = []hash{{"SHA-512", hex.EncodeToString(sum)}}
		}
		if p.sum != "" {
			c.Properties = []property{{"redgres:go.sum", p.sum}}
		}
		list.Components = append(list.Components, c)
		uses.Uses = append(uses.Uses, p.purl)
	}
	list.Dependencies = []dependency{uses}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err = encoder.Encode(list)
	return out.Bytes(), err
}

// noticesOf has each text once, under the names of all parts that have it.
func noticesOf(version string, parts []part) []byte {
	var out strings.Builder
	fmt.Fprintf(&out, `Redgres %s is under the Apache License 2.0, which is in the file LICENSE beside this one.
Below is what others wrote and what is in the program, with their licences.
`, version)
	names := map[string][]string{}
	var order []string
	for _, p := range parts {
		fmt.Fprintf(&out, "\n%s %s: %s", p.name, p.version, strings.Join(p.licences, ", "))
		for _, t := range p.texts {
			content := strings.TrimSpace(t.content)
			if names[content] == nil {
				order = append(order, content)
			}
			names[content] = append(names[content], p.name)
		}
	}
	for _, content := range order {
		fmt.Fprintf(&out, "\n\n%[1]s\n%[2]s\n%[1]s\n\n%[3]s", strings.Repeat("-", 80), strings.Join(slices.Compact(names[content]), "\n"), content)
	}
	out.WriteString("\n")
	return []byte(out.String())
}
