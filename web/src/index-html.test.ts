import { describe, expect, it } from "vitest";
import indexHtml from "../index.html?raw";
import brandLogo from "./components/BrandLogo.tsx?raw";
import themeHook from "./hooks/useTheme.ts?raw";
import fonts from "./styles/fonts.css?raw";
import tokens from "./styles/tokens.css?raw";

const bootScripts = import.meta.glob<string>("../public/assets/theme-boot.*.js", {
  query: "?raw",
  import: "default",
  eager: true,
});

async function shortHash(content: string): Promise<string> {
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(content));
  return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, "0"))
    .join("")
    .slice(0, 8);
}

describe("index.html", () => {
  it("has no inline script, because the server's Content-Security-Policy blocks them", () => {
    const page = new DOMParser().parseFromString(indexHtml, "text/html");
    const scripts = Array.from(page.querySelectorAll("script"));
    expect(scripts.length).toBeGreaterThan(0);
    for (const script of scripts) {
      expect(script.getAttribute("src")).toBeTruthy();
      expect(script.textContent?.trim()).toBe("");
    }
  });

  it("loads the theme script by a name that matches its content", async () => {
    const files = Object.entries(bootScripts);
    expect(files).toHaveLength(1);
    const [path, content] = files[0];
    const name = `theme-boot.${await shortHash(content.replace(/\r\n/g, "\n"))}.js`;
    expect(path).toBe(`../public/assets/${name}`);
    expect(indexHtml).toContain(`<script src="/assets/${name}"></script>`);
  });

  it("asks early only for fonts and pictures the page really uses", () => {
    const page = new DOMParser().parseFromString(indexHtml, "text/html");
    const early = Array.from(page.querySelectorAll('link[rel="preload"]'), (link) => link.getAttribute("href") ?? "");
    expect(early.length).toBeGreaterThan(0);
    for (const href of early) {
      const used = href.endsWith(".woff2") ? fonts.includes(href.replace("/src/", "../")) : brandLogo.includes(`"${href}"`);
      expect(used, href).toBe(true);
    }
  });

  it("gives the browser bar the colour of the page behind it", () => {
    const [light, dark] = Array.from(tokens.matchAll(/--canvas: (#[0-9a-f]{6})/g), (match) => match[1]);
    const [script] = Object.values(bootScripts);
    expect(script).toContain(`"${dark}" : "${light}"`);
    expect(themeHook).toContain(`THEME_COLOR_LIGHT = "${light}"`);
    expect(themeHook).toContain(`THEME_COLOR_DARK = "${dark}"`);
    expect(indexHtml).toContain(`content="${light}"`);
  });
});
