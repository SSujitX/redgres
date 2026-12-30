# Pictures of the console

They show the console with invented data (`data.ts`), a fixed clock and no animation, so the same console gives the same pictures. From `web/`:

```bash
bun run screenshots
```

This builds the console, opens each page in light and dark, on a desktop and on a phone, and writes:

- `site/assets/screens/*.webp`: the pictures of the website
- `docs/images/*.webp`: those of the README. Subjects with `readmeOnly` in `console.shots.ts` are not on the website, and there is no picture of them on a phone
- `docs/images/phones-*.webp`: three phones side by side, made from `phones.html` and the pictures of the website
- `site/assets/og.png`: the preview of a link to the website, made from `preview.html` and the overview

It stops when the console asks for something that `data.ts` does not answer, or when a picture is larger than 220 KB. One picture only: `bun run screenshots -g overview`. Look at the pictures before you commit them.

A picture has 256 colours and is saved without loss (`webp.ts`): the letters stay sharp, and the file is about half as large as one with loss.

A desktop picture is 1440 by 900. Where the best of a page comes further down, `tall` in `console.shots.ts` sets a greater height, and the `height` of that picture in the page of `site/` that shows it follows it, which `deploy/tests/links_test.py` checks. How much of a picture the website shows beside its words stands in `site/assets/site.css`.

| Variable               | For                                                                                       |
| ---------------------- | ----------------------------------------------------------------------------------------- |
| `SCREENSHOTS_CHROMIUM` | The path of a Chromium, when Playwright has not installed its own                         |
| `SCREENSHOTS_URL`      | A build that is served already, for example `http://127.0.0.1:8792`, instead of a new one |
| `SCREENSHOTS_PORT`     | Another port than 8792 for the new build                                                  |

All names, numbers and addresses are invented; the addresses are from the ranges for documentation. Keep it that way: no real server, person or password.
