Propose the next Redgres release and, only after the owner said yes to it in this conversation, publish it.

1. Follow the `AGENTS.md` bootstrap. Work on the newest `master`. Unfinished work or a red check stops here: say what is missing.
2. Read every commit since the last release, not only the subjects: `python3 scripts/changelog.py commits`, then `git show` where a subject does not say what changed for the owner of a server.
3. Write "Unreleased" in `CHANGELOG.md` from them. It becomes the GitHub release, the page <https://redgres.com/changelog/> and the update page of the console, so it is written for somebody who runs Redgres, not for somebody who builds it.
   - One to three sentences first: what this release is about.
   - Then the sections that are needed, in this order: Upgrade notes, Added, Changed, Fixed, Security, Removed. One line for each point, plain words, no commit language. Several commits for one thing are one point; what nobody notices is left out, every commit is in the release anyway.
   - "Upgrade notes" is what somebody has to know or do before the upgrade: what behaves differently, what stops for a moment, what may break, and the command where one is needed. If PostgreSQL, Redis, their data or a setting is touched, it stands there first. If there is nothing, leave the section out.
   - Points that are there already stay when they are still true.
4. Choose the bump: `patch` for corrections, `minor` for something new, `major` when an owner has to change something by hand to keep working.
5. Check: `python3 scripts/changelog.py check`, `python3 scripts/check-versions.py` ([what it finds](../../docs/TESTING.md#newest-versions)), the gates in `docs/TESTING.md` for a release candidate, and `systems.yml` on the commit that will be released.
6. Show the owner the version, the notes as they will appear, what was tested and what was not, and every newer major or series that `check-versions.py` names. Wait for their yes. A yes to an earlier release is none for this one.
7. After the yes: commit, push `master`, then `gh workflow run release.yml -f bump=<bump>`. Everything else is automatic: tests, date and version in `CHANGELOG.md`, tag, archive, the GitHub release with every commit folded away, and the website.
   Until 2.0.0 the release is called "Redgres Alpha vX.Y.Z". With 2.0.0 the warning in `README.md`, its badge and the line on `site/index.html` go, too.
8. Look at the result as a visitor: the GitHub release, <https://redgres.com/changelog/>, the installation and the upgrade with the public commands. Report what you saw.
