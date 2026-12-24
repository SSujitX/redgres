## Redgres v1.2.3

Release **1.2.3** (`patch`: 1.2.2 → 1.2.3).

Changes since `v1.2.2`.

## Fixes

- fix(deploy): allow missing redgres.service on first Application apply ([03a3937](https://github.com/SSujitX/redgres/commit/03a3937c629decd59cb5bdb147875f4845b75cef))
- fix(deploy): wipe Postgres leftovers only after package purge ([7a42486](https://github.com/SSujitX/redgres/commit/7a424866282d59e349a3c63a39883f8e5ddbc869))
- fix(deploy): repair interrupted dpkg during uninstall purge ([aca9dd0](https://github.com/SSujitX/redgres/commit/aca9dd0684485c1ba147e56f2816eb8c5afe8202))
- fix(deploy): continue uninstall when Cloudflare cleanup fails ([c298861](https://github.com/SSujitX/redgres/commit/c298861935b97af57f78e0d3101d10f8abf04c32))
- fix(deploy): keep Firewall UFW notes indented ([7e59156](https://github.com/SSujitX/redgres/commit/7e59156961a8de0e8cfffa87361671a2631757a8))

---

### Install

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash -s -- v=1.2.3
```

Assets: `redgres_1.2.3_linux_amd64.tar.gz` + `SHA256SUMS`.


**Full Changelog**: https://github.com/SSujitX/redgres/compare/v1.2.2...v1.2.3