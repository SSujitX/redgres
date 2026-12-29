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
- License: MIT, Copyright (c) 2023 Phosphor Icons (the MIT text above applies)

## Simple Icons

The PostgreSQL and Redis marks in `web/src/components/icons.tsx` are copied from `simple-icons` 16.41.0 (CC0-1.0). They identify the software this console manages; the marks belong to their owners, who do not endorse Redgres.

## React

`react`, `react-dom` 19.2.8 and `scheduler`, which they bring, are built into the console.

- Project: https://github.com/facebook/react
- License: MIT, Copyright (c) Meta Platforms, Inc. and affiliates (the MIT text above applies)

## xterm.js

`@xterm/xterm` 6.0.0 and `@xterm/addon-fit` 0.11.0 are built into the console for the terminal page.

- Project: https://github.com/xtermjs/xterm.js
- License: MIT, Copyright (c) 2017-2019 The xterm.js authors, 2014-2016 SourceLair Private Company, 2012-2013 Christopher Jeffrey (the MIT text above applies)

## coder/websocket

`github.com/coder/websocket` 1.8.17 is part of the Redgres binary.

- Project: https://github.com/coder/websocket
- License: ISC

```text
Copyright (c) 2025 Coder

Permission to use, copy, modify, and distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
```

## Model Context Protocol Go SDK

`github.com/modelcontextprotocol/go-sdk` 1.9.1 is compiled into the binary for the MCP server, with the modules it needs.

- Project: https://github.com/modelcontextprotocol/go-sdk
- License: Apache-2.0 for new parts, MIT for older ones, Copyright (c) 2024-2025 Model Context Protocol a Series of LF Projects, LLC
- `github.com/google/jsonschema-go` 0.4.3: MIT, Copyright (c) 2025 JSON Schema Go Project Authors
- `github.com/segmentio/encoding` 0.5.4 and `github.com/segmentio/asm` 1.1.3: MIT, Copyright (c) 2019 Segment.io, Inc. and (c) 2021 Segment
- `github.com/yosida95/uritemplate/v3` 3.0.2: BSD-3-Clause, Copyright (C) 2016 Kohei YOSHIDA
- `golang.org/x/oauth2` 0.35.0 and `golang.org/x/time` 0.15.0: BSD-3-Clause, Copyright 2009 The Go Authors

## rsc.io/qr

`rsc.io/qr` 0.2.0 is compiled into the binary and makes the QR code of the second step at sign-in.

- Project: https://github.com/rsc/qr
- License: BSD-3-Clause, Copyright (c) 2009 The Go Authors. All rights reserved. The text is the one below, with "Google Inc." instead of "the age project".

## pkg/sftp

`github.com/pkg/sftp` 1.13.13 is compiled into the binary. It sends backups to a server with SFTP.

- Project: https://github.com/pkg/sftp
- License: BSD-2-Clause
- `github.com/kr/fs` 0.1.0, which it needs: BSD-3-Clause, Copyright (c) 2012 The Go Authors, with the text below for the Go Authors in place of the age project

```text
Copyright (c) 2013, Dave Cheney
All rights reserved.

Redistribution and use in source and binary forms, with or without modification, are permitted provided that the following conditions are met:

 * Redistributions of source code must retain the above copyright notice, this list of conditions and the following disclaimer.
 * Redistributions in binary form must reproduce the above copyright notice, this list of conditions and the following disclaimer in the documentation and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## age

`filippo.io/age` 1.4.0 is compiled into the binary and locks the files of downloaded backups.

- Project: https://github.com/FiloSottile/age
- License: BSD-3-Clause
- `filippo.io/hpke` 0.4.0: the same text with "Google LLC" instead of "the age project", Copyright 2009 The Go Authors

```text
Copyright 2019 The age Authors
Copyright 2019 Google LLC
Copyright 2022 Filippo Valsorda

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of the age project nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```
