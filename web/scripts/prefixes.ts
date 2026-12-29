import type { BunPlugin } from "bun";

/**
 * Safari knows user-select, and text-decoration with more than one word, only with the prefix, and Chrome before 120
 * knows mask only with it. Bun does not add it, also not for `cssTarget`, so this writes each of them twice.
 */
const once = /(?<![\w-])(user-select|text-decoration|mask|mask-image):((?:"[^"]*"|[^";}])+)/g;

const plugin: BunPlugin = {
  name: "prefixes",
  setup(build) {
    build.onLoad({ filter: /\.css$/ }, async ({ path }) => ({
      contents: (await Bun.file(path).text()).replace(once, "-webkit-$1:$2; $1:$2"),
      loader: "css",
    }));
  },
};
export default plugin;
