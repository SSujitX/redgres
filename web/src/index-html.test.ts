import { describe, expect, it } from "vitest";
import indexHtml from "../index.html?raw";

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
});
