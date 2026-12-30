/** What has to hold on every page for everybody: the rules of WCAG 2.2 A and AA that a program can check, and that all text can be read. */
import type { Page } from "@playwright/test";
import axe from "axe-core";

/** All rules of A and AA, without an exception. Whoever needs one gives the reason here. */
export const rules = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];

/** Runs in the page, after `axe.source`. */
export async function brokenRules(tags: string[]): Promise<string[]> {
  const { axe: checker } = window as unknown as { axe: typeof axe };
  const { violations } = await checker.run(document, { runOnly: tags, resultTypes: ["violations"] });
  return violations.flatMap(({ id, nodes }) =>
    nodes.map(({ html, target, any, all, none }) => {
      const why = [...any, ...all, ...none].map((check) => check.message).join("; ");
      return `${id}: ${target.join(" ")}: ${why}: ${html.slice(0, 160)}`;
    }),
  );
}

/** Runs in the page. How far it can be moved sideways. */
export function sideways(): number {
  return Math.max(0, document.documentElement.scrollWidth - document.documentElement.clientWidth);
}

/** What is cut on purpose, because the whole of it is one press away. */
export const shortened = [
  // A value in a table: the row or the key opens with all of it, and a name is whole in its title.
  ".row-grid :is(td, th)",
  // A line of a log: a press opens it.
  ".log-line[data-cut] > :is(.log-from, .log-text)",
  // The folder of a log, so that there is room for the name of the file. The title has both.
  ".log-origin > span",
  // Where all lines come from one place, its name stands above them.
  ".log-lines-one-origin .log-from",
  // The ID of a request in the table of the audit log: Copy stands beside it, and its title has all of it.
  ".audit-grid .request-id .identifier",
].join();

/**
 * Runs in the page. Text of which a part is out of sight for good: beyond the edge of the page, of a box that hides
 * the rest and does not scroll, or of its field. What `whole` finds is left out.
 */
export function cutText(whole: string): string[] {
  const cut: string[] = [];
  const texts = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  const range = document.createRange();
  words: for (let text = texts.nextNode(); text; text = texts.nextNode()) {
    const parent = text.parentElement!;
    if (!text.textContent?.trim() || !parent.checkVisibility({ visibilityProperty: true, opacityProperty: true }) || parent.closest(`[inert], ${whole}`)) {
      continue;
    }
    range.selectNodeContents(text);
    const { left, right, top, bottom } = range.getBoundingClientRect();
    // Letters of no size: an icon says the same to the eyes, and Safari gives them no place.
    if (left === right) {
      continue;
    }
    let [across, down] = [true, true];
    let where = "";
    let own = true;
    for (let box: Element | null = parent; box && box !== document.documentElement && !where; box = box.parentElement) {
      const { overflowX, overflowY, display, position, clipPath } = getComputedStyle(box);
      // Only for whoever cannot see: a picture or a place says the same to the eyes.
      if (clipPath === "inset(50%)") {
        continue words;
      }
      if (display !== "inline" && display !== "contents") {
        const edge = box.getBoundingClientRect();
        const hides = (value: string) => value === "hidden" || value === "clip";
        // Wider than the box it stands in, it lies over what comes next to it.
        const beside = across && ((own && overflowX === "visible") || hides(overflowX)) && (right > edge.right + 1 || left < edge.left - 1);
        const below = down && hides(overflowY) && (bottom > edge.bottom + 1 || top < edge.top - 1);
        if (beside || below) {
          where = `${box.tagName.toLowerCase()}.${box.className}`;
        }
        across &&= overflowX === "visible" || hides(overflowX);
        down &&= overflowY === "visible" || hides(overflowY);
        own = false;
      }
      if (position === "fixed") {
        break;
      }
    }
    if (!where && across && (right > document.documentElement.clientWidth + 1 || left < -1)) {
      where = "the page";
    }
    if (where) {
      cut.push(`${JSON.stringify(text.textContent.slice(0, 60))} does not fit into ${where}`);
    }
  }
  // What a list has chosen, what an empty field says, and the number in a field are no texts of the page.
  const pen = document.createElement("canvas").getContext("2d")!;
  for (const field of document.querySelectorAll<HTMLSelectElement | HTMLInputElement>("select, input:placeholder-shown, input[inputmode=numeric]")) {
    if (!field.checkVisibility({ visibilityProperty: true, opacityProperty: true }) || field.closest(`[inert], ${whole}`)) {
      continue;
    }
    const words = field instanceof HTMLSelectElement ? (field.selectedOptions[0]?.label ?? "") : field.value || field.placeholder;
    const { font, paddingLeft, paddingRight } = getComputedStyle(field);
    pen.font = font;
    const [needs, has] = [pen.measureText(words).width, field.clientWidth - parseFloat(paddingLeft) - parseFloat(paddingRight)];
    if (needs > has + 1) {
      cut.push(`${JSON.stringify(words)} needs ${Math.ceil(needs)} px and has ${Math.floor(has)}`);
    }
  }
  return cut;
}

/**
 * Runs in the page. What is drawn beyond the right edge of the column that the whole page keeps to, frames that
 * scroll sideways by so little that it looks like a mistake, choices that are squeezed, and notices without room.
 */
export function outOfLine(): string[] {
  const wrong: string[] = [];
  const root = [...document.querySelectorAll<HTMLElement>(".workspace, .login-main, [role=dialog]")].at(-1)!;
  const { paddingLeft, paddingRight } = getComputedStyle(root);
  const start = root.getBoundingClientRect().left + root.clientLeft + parseFloat(paddingLeft);
  const end = root.getBoundingClientRect().left + root.clientLeft + root.clientWidth - parseFloat(paddingRight);
  const drawn = (color: string, width = "1") => parseFloat(width) > 0 && !/^rgba\(.*, 0\)$|\/ 0\)$/.test(color);
  const look = (box: Element) => {
    for (const part of box.children) {
      // The last point of a chart lies on the edge.
      if (!part.checkVisibility({ visibilityProperty: true, opacityProperty: true }) || part.matches("svg, textarea, .track-dot")) {
        continue;
      }
      const style = getComputedStyle(part);
      const { left, right, top } = part.getBoundingClientRect();
      const name = `${part.tagName.toLowerCase()}.${part.className}: ${part.textContent?.slice(0, 40)}`;
      const seen =
        drawn(style.backgroundColor) || drawn(style.borderRightColor, style.borderRightWidth) || drawn(style.borderBottomColor, style.borderBottomWidth);
      // A bar on a phone goes from one side of the screen to the other, so it also begins before the column.
      if (seen && right > end + 1 && left > start - 1) {
        wrong.push(`${Math.round(right - end)} px beyond the edge: ${name}`);
      }
      const more = part.scrollWidth - part.clientWidth;
      if (/auto|scroll/.test(style.overflowX) && more > 1 && more < 40) {
        wrong.push(`scrolls by ${more} px only: ${name}`);
      }
      // A choice that is squeezed: its last word lies on the edge.
      if (part.matches("fieldset") && seen && more > 1) wrong.push(`${more} px stick out of it: ${name}`);
      // A notice needs room above it, also from the button that led to it.
      const above = part.previousElementSibling;
      if (part.matches(".form-warning, .load-problem") && above?.checkVisibility() && top - above.getBoundingClientRect().bottom < 4) {
        wrong.push(`touches what stands above: ${name}`);
      }
      if (style.overflowX === "visible") {
        look(part);
      }
    }
  };
  look(root);
  return wrong;
}

/** What axe-core finds on the page as it is now. */
export async function violations(page: Page): Promise<string[]> {
  if (!(await page.evaluate(() => "axe" in window))) {
    await page.evaluate(axe.source);
  }
  return page.evaluate(brokenRules, rules);
}

/**
 * Runs in the page. What Tab goes to in there, and has not been at yet: controls that can be seen and pressed. Of a
 * group of radio buttons, and of the lines of a log, only one is on the way of Tab. The arrows lead to the others.
 */
export function unreached(within: string): string[] {
  const { walked = new Set() } = window as unknown as { walked?: Set<Element> };
  const root = [...document.querySelectorAll(within)].at(-1)!;
  return [...root.querySelectorAll<HTMLElement>("a[href], button, input, select, textarea, summary, [tabindex]")]
    .filter(
      (one) =>
        !walked.has(one) &&
        one.tabIndex >= 0 &&
        !one.matches(":disabled, [inert] *") &&
        one.checkVisibility({ visibilityProperty: true }) &&
        !(
          one instanceof HTMLInputElement &&
          one.type === "radio" &&
          [...walked].some((other) => other instanceof HTMLInputElement && other.name === one.name && other.form === one.form)
        ) &&
        !(one.matches(".log-more") && [...walked].some((other) => other.matches(".log-more"))),
    )
    .map((one) => one.outerHTML.slice(0, 160));
}

/**
 * Runs in the page. What is wrong with the place where the focus is now, for somebody who has only the keys: no ring
 * around it, or something else lies on top of it. `end` says that Tab has been here before, or left the page.
 */
export function atFocus(): { end: boolean; wrong: string[] } {
  const here = document.activeElement as HTMLElement;
  const kept = window as unknown as { walked?: Set<Element>; strong?: { focus: string; danger: string } };
  const all = (kept.walked ??= new Set());
  if (here === document.body || all.has(here)) {
    return { end: true, wrong: [] };
  }
  all.add(here);
  const wrong: string[] = [];
  // Asked for once: a page with hundreds of buttons gets slow when something is added to it at every step.
  if (!kept.strong) {
    const probe = document.body.appendChild(document.createElement("i"));
    const color = (name: string) => {
      probe.style.color = `var(${name})`;
      return getComputedStyle(probe).color;
    };
    kept.strong = { focus: color("--focus"), danger: color("--danger") };
    probe.remove();
  }
  // A field with a mistake keeps its red, and the line around it gets thicker.
  const strong = kept.strong[here.ariaInvalid === "true" ? "danger" : "focus"];
  let ringed = here.matches("input, select, textarea") && here.ariaInvalid !== "true" && getComputedStyle(here).borderTopColor === strong;
  // Around the control, or around the row or the label that it stands in.
  for (let box: Element | null = here, up = 0; box && up < 4 && !ringed; box = box.parentElement, up += 1) {
    const { outlineStyle, outlineWidth, outlineColor, boxShadow } = getComputedStyle(box);
    ringed = (outlineStyle !== "none" && parseFloat(outlineWidth) >= 2 && outlineColor === strong) || boxShadow.includes(strong);
  }
  const name = here.outerHTML.slice(0, 160);
  if (!ringed) {
    wrong.push(`no ring: ${name}`);
  }
  const { left, right, top, bottom } = here.getBoundingClientRect();
  const seen = [0.1, 0.5, 0.9].some((across) =>
    [0.1, 0.5, 0.9].some((down) => {
      const top_ = document.elementFromPoint(left + (right - left) * across, top + (bottom - top) * down);
      return top_ !== null && (here.contains(top_) || top_.contains(here) || (here as HTMLInputElement).labels?.[0]?.contains(top_));
    }),
  );
  if (!seen) {
    wrong.push(`something is on top of it: ${name}`);
  }
  return { end: false, wrong };
}
