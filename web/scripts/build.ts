/** `bun run build`: makes the page that the Go program carries. */
import { cp, mkdir, readdir, rm } from "node:fs/promises";
import { join, resolve } from "node:path";
import prefixes from "./prefixes";

export const web = resolve(import.meta.dir, "..");
export const page = resolve(web, "../internal/web/dist/app");

/**
 * Bun looks for every address of index.html on the disk. What stands in public/ keeps its name and is only copied, so
 * its addresses are hidden from Bun and come back afterwards.
 */
const shown = '="/assets/';
const hidden = '="https://public.invalid/assets/';

/** Empties the folder first. */
export async function build(folder = page) {
  const html = join(web, "index.html");
  const { outputs, logs } = await Bun.build({
    entrypoints: [html],
    files: { [html]: (await Bun.file(html).text()).replaceAll(shown, hidden) },
    // "file" would put the fonts into the CSS as data:, which the Content-Security-Policy refuses.
    loader: { ".woff2": "copy" },
    naming: { entry: "[name].[ext]", chunk: "assets/[name]-[hash].[ext]", asset: "assets/[name]-[hash].[ext]" },
    publicPath: "/",
    splitting: true,
    minify: true,
    cssTarget: ["chrome111", "edge111", "firefox114", "safari16.4", "ios16.4"],
    // React and xterm.js ask that their notice stays with the code.
    legalComments: "eof",
    plugins: [prefixes],
  });
  for (const log of logs) console.warn(log);
  // Only now, so that a mistake in the code leaves the last page where it is. The folder itself stays, because Windows
  // does not remove one that a running Redgres has open.
  await mkdir(folder, { recursive: true });
  for (const name of await readdir(folder)) await rm(join(folder, name), { recursive: true });
  await cp(join(web, "public"), folder, { recursive: true });
  for (const file of outputs) {
    const made = file.path.endsWith(".html") ? (await file.text()).replaceAll(hidden, shown) : file;
    await Bun.write(join(folder, file.path), made);
  }
  return outputs;
}

if (import.meta.main) {
  for (const file of await build()) {
    const small = Bun.gzipSync(await file.arrayBuffer()).length;
    console.log(`${file.path}  ${(file.size / 1000).toFixed(1)} kB, gzip ${(small / 1000).toFixed(1)} kB`);
  }
}
