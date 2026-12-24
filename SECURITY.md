# Security policy

Please do not report a vulnerability in a public issue. [Report it privately on GitHub](https://github.com/SSujitX/redgres/security/advisories/new): only you and the maintainer see the report. You need a GitHub account for it.

Say which version of Redgres you use (`/opt/redgres/current/redgres version`), what somebody could do with the fault, and the steps that show it. Leave out real passwords, tokens and customer data.

Fixes go into the newest release only. [CHANGELOG.md](CHANGELOG.md) lists them under **Security**.

Redgres is young, and few production servers have run it so far. [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md) says which versions of PostgreSQL, Redis and Linux it is tested with, and [docs/SECURITY.md](docs/SECURITY.md) how it is protected and against whom.
