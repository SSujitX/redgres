import type { BunPlugin } from "bun";

/** Of scripts/dev.ts. */
const address = "http://127.0.0.1:5173";

/**
 * For `bun run dev`: Bun looks for every address of index.html on the disk, and only one with http:// stays as it is.
 * So the files of public/ get the whole address of this server.
 */
const plugin: BunPlugin = {
  name: "public files",
  setup(build) {
    build.onLoad({ filter: /index\.html$/ }, async ({ path }) => ({
      contents: (await Bun.file(path).text()).replaceAll('="/assets/', `="${address}/assets/`),
      loader: "html",
    }));
  },
};
export default plugin;
