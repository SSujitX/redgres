# Pictures of the console

They show the console with invented data (`data.ts`), a fixed clock and no animation, so the same console gives the same pictures. From `web/`:

```bash
bun run screenshots
```

This builds the console, opens each page in light and dark, on a desktop and on a phone, and writes:

- `site/assets/screens/*.webp`: the pictures of the website
- `docs/images/*.webp`: those of the README, among them `restore`, which the website does not show
- `site/assets/og.png`: the preview of a link to the website, made from `preview.html` and the overview

It stops when the console asks for something that `data.ts` does not answer, or when a picture stays larger than 250 KB. One picture only: `bun run screenshots -g overview`. Look at the pictures before you commit them.

A desktop picture is 1440 by 900. Where the best of a page comes further down, `tall` in `console.shots.ts` sets a greater height, and the `height` of that picture in `site/index.html` follows it. How much of a picture the website shows beside its words stands in `site/assets/site.css`.

| Variable               | For                                                                                       |
| ---------------------- | ----------------------------------------------------------------------------------------- |
| `SCREENSHOTS_CHROMIUM` | The path of a Chromium, when Playwright has not installed its own                         |
| `SCREENSHOTS_URL`      | A build that is served already, for example `http://127.0.0.1:8792`, instead of a new one |
| `SCREENSHOTS_PORT`     | Another port than 8792 for the new build                                                  |

All names, numbers and addresses are invented; the addresses are from the ranges for documentation. Keep it that way: no real server, person or password.
