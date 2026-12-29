/** `bun run dev:full`: Redgres itself at http://127.0.0.1:8989, with the page of this checkout, built again after each change. */
import { existsSync, watch } from "node:fs";
import { join, resolve } from "node:path";
import { build, page, web } from "./build";

const run = (...command: string[]) => {
  const { exitCode } = Bun.spawnSync(command, { cwd: web, stdio: ["inherit", "inherit", "inherit"] });
  if (exitCode !== 0) process.exit(exitCode);
};
if (!existsSync(join(web, "node_modules/react"))) run("bun", "install", "--frozen-lockfile");
run("bun", "run", "build");

let soon: Timer | undefined;
let last = Promise.resolve();
const again = () => {
  clearTimeout(soon);
  soon = setTimeout(() => {
    last = last.then(() => build()).then(() => console.log("The page is built again. Reload it in the browser."), console.error);
  }, 100);
};
for (const part of ["src", "public", "index.html"]) watch(join(web, part), { recursive: true }, again);

// Not "go run", which leaves Redgres behind when something ends it. For the rest package.json has --no-orphans: what this
// started ends with it.
const program = resolve(web, "../dist/dev/redgres.exe");
run("go", "build", "-o", program, "../cmd/redgres");
const address = "127.0.0.1:8989";
const redgres = Bun.spawn([program, "serve"], {
  cwd: resolve(web, ".."),
  stdio: ["inherit", "inherit", "inherit"],
  env: {
    ...process.env,
    REDGRES_ENVIRONMENT: "development",
    REDGRES_ADDRESS: address,
    REDGRES_BASE_URL: `http://${address}`,
    REDGRES_COOKIE_SECURE: "false",
    REDGRES_DEV_ASSET_DIR: page,
  },
});
process.exit(await redgres.exited);
