# Third-party notices

## Matt Pocock — Skills for Real Engineers

Files under `.agents/skills/` are copied from:

- Project: https://github.com/mattpocock/skills
- Commit: `5b15a47f2d7150f545fbcacbfe381787fc0230dc`
- License: MIT

```text
MIT License

Copyright (c) 2026 Matt Pocock

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

Before updating these files, verify the upstream license and copyright notice have not changed.

## Red Hat Display, Red Hat Text, Red Hat Mono

`web/src/fonts/*.woff2` are the Latin subsets from `@fontsource-variable/red-hat-display`, `red-hat-text` and `red-hat-mono` 5.3.1.

- Project: https://github.com/RedHatOfficial/RedHatFont
- License: SIL Open Font License 1.1 (`web/src/fonts/OFL.txt`)

## Phosphor Icons

Icon paths in `web/src/components/icons.tsx` are copied from `@phosphor-icons/core` 2.1.1.

- Project: https://github.com/phosphor-icons/core
- License: MIT (`web/src/components/icons-LICENSE.txt`)

## Simple Icons

The PostgreSQL and Redis marks in `web/src/components/icons.tsx` are copied from `simple-icons` 16.41.0 (CC0-1.0). They identify the software this console manages; the marks belong to their owners, who do not endorse Redgres.

## What the program is built from

The Go modules and the packages of the page are not in this repository. Each release brings their licences: `installer/THIRD_PARTY_NOTICES.txt` in the archive has the texts, and `redgres_<version>_sbom.cdx.json` beside it is the list. `cmd/parts` makes both and refuses a licence that nobody allowed.
