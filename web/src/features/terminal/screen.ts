import { FitAddon } from "@xterm/addon-fit";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { isMac, leaveHint } from "./keys";

export type ScreenEvents = {
  /** What was typed, or what the terminal answers to a program. */
  onInput: (data: string) => void;
  onBinary: (data: string) => void;
  onPaste: (text: string) => void;
  onResize: (cols: number, rows: number) => void;
  /** The keys that lead out of the terminal, which otherwise takes every key. */
  onLeave: () => void;
};

const colorNames = [
  "black",
  "red",
  "green",
  "yellow",
  "blue",
  "magenta",
  "cyan",
  "white",
  "brightBlack",
  "brightRed",
  "brightGreen",
  "brightYellow",
  "brightBlue",
  "brightMagenta",
  "brightCyan",
  "brightWhite",
] as const;

function themeFromTokens(): ITheme {
  const styles = getComputedStyle(document.documentElement);
  const token = (name: string) => styles.getPropertyValue(`--${name}`).trim();
  const theme: ITheme = {
    background: token("terminal-ground"),
    foreground: token("ink"),
    cursor: token("ink"),
    cursorAccent: token("terminal-ground"),
    selectionBackground: token("terminal-selection"),
    selectionInactiveBackground: token("terminal-selection"),
    scrollbarSliderBackground: token("terminal-slider"),
    scrollbarSliderHoverBackground: token("terminal-slider-hover"),
    scrollbarSliderActiveBackground: token("terminal-slider-hover"),
  };
  colorNames.forEach((name, index) => {
    theme[name] = token(`terminal-${index}`);
  });
  return theme;
}

/*
 * xterm writes its rules into <style> elements and some colors into style attributes. The content
 * policy of the console refuses both, and stays that way. What a script sets on a style sheet or
 * on `element.style` is allowed, so both go there.
 */

/** Takes the place of a <style> element: its text becomes a style sheet of the page. */
function styleStandIn(make: typeof document.createElement): HTMLElement {
  const sheet = new CSSStyleSheet();
  const element = make("template");
  let text = "";
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
  Object.defineProperty(element, "textContent", {
    get: () => text,
    set(value: string) {
      text = value;
      sheet.replaceSync(value);
    },
  });
  element.remove = () => {
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter((other) => other !== sheet);
    Element.prototype.remove.call(element);
  };
  return element;
}

function setAttribute(this: HTMLElement, name: string, value: string) {
  if (name === "style") {
    this.style.cssText = value;
  } else {
    Element.prototype.setAttribute.call(this, name, value);
  }
}

const makeElement = document.createElement.bind(document) as typeof document.createElement;

function createElement(name: string, options?: ElementCreationOptions): HTMLElement {
  if (name === "style") {
    return styleStandIn(makeElement);
  }
  const element = makeElement(name, options);
  if (name === "span") {
    element.setAttribute = setAttribute;
  }
  return element;
}

const documentForXterm = new Proxy(document, {
  get(target, name) {
    if (name === "createElement") {
      return createElement;
    }
    const value: unknown = Reflect.get(target, name, target);
    return typeof value === "function" ? value.bind(target) : value;
  },
});

/** One part of xterm asks the page's own document, but only while it opens. */
function withStandIns(open: () => void) {
  document.createElement = createElement as typeof document.createElement;
  try {
    open();
  } finally {
    delete (document as { createElement?: unknown }).createElement;
  }
}

function fontSettings(size: number) {
  const family = getComputedStyle(document.documentElement).getPropertyValue("--font-mono").trim();
  return { fontFamily: family || "monospace", fontSize: size };
}

/** The part of the terminal that draws. It keeps its content while no page shows it. */
export class Screen {
  readonly element = document.createElement("div");
  private readonly term: Terminal;
  private readonly fitter = new FitAddon();
  private readonly themeWatch: MutationObserver;
  private sizeWatch: ResizeObserver | null = null;
  private opened = false;

  static async load(events: ScreenEvents, size: number): Promise<Screen> {
    // The width of a cell is measured once, so the font has to be there first.
    const { fontFamily } = fontSettings(size);
    await Promise.allSettled([
      document.fonts.load(`400 ${size}px ${fontFamily}`),
      document.fonts.load(`700 ${size}px ${fontFamily}`),
    ]);
    return new Screen(events, size);
  }

  private constructor(events: ScreenEvents, size: number) {
    this.element.className = "terminal-screen";
    this.term = new Terminal({
      ...fontSettings(size),
      documentOverride: documentForXterm,
      cols: 100,
      rows: 30,
      cursorBlink: !window.matchMedia("(prefers-reduced-motion: reduce)").matches,
      cursorStyle: "bar",
      cursorWidth: 2,
      cursorInactiveStyle: "outline",
      drawBoldTextInBrightColors: false,
      fontWeight: 400,
      fontWeightBold: 700,
      logLevel: "off",
      // Programs choose colors for a dark screen or a light one. Every text stays readable on both.
      minimumContrastRatio: 4.5,
      scrollback: 10_000,
      theme: themeFromTokens(),
    });
    this.term.loadAddon(this.fitter);
    this.term.onData(events.onInput);
    this.term.onBinary(events.onBinary);
    this.term.onResize(({ cols, rows }) => events.onResize(cols, rows));
    this.term.attachCustomKeyEventHandler((event) => this.takesKey(event, events.onLeave));
    this.element.addEventListener(
      "paste",
      (event) => {
        // xterm would send the text as it is. It is cleaned and, if need be, asked about first.
        event.preventDefault();
        event.stopPropagation();
        events.onPaste(event.clipboardData?.getData("text/plain") ?? "");
      },
      true,
    );
    this.themeWatch = new MutationObserver(() => {
      this.term.options.theme = themeFromTokens();
    });
    this.themeWatch.observe(document.documentElement, { attributeFilter: ["data-theme"] });
  }

  get size(): { cols: number; rows: number } {
    return { cols: this.term.cols, rows: this.term.rows };
  }

  /** False while a program fills the whole screen, such as an editor or `top`. */
  get showsPrompt(): boolean {
    return this.term.buffer.active.type === "normal";
  }

  /** The program takes pasted text as text, so that several lines do not run by themselves. */
  get pastesSafely(): boolean {
    return this.term.modes.bracketedPasteMode;
  }

  /** What arrow keys start with. A program such as an editor can ask for the other form. */
  get arrowPrefix(): string {
    return this.term.modes.applicationCursorKeysMode ? "\u001bO" : "\u001b[";
  }

  mount(parent: HTMLElement) {
    parent.append(this.element);
    if (!this.opened) {
      this.opened = true;
      withStandIns(() => this.term.open(this.element));
      this.term.textarea?.setAttribute("aria-label", `Terminal. ${leaveHint}`);
    }
    this.fit();
    this.sizeWatch = new ResizeObserver(() => this.fit());
    this.sizeWatch.observe(this.element);
  }

  unmount() {
    this.sizeWatch?.disconnect();
    this.sizeWatch = null;
    this.element.remove();
  }

  private fit() {
    const wanted = this.fitter.proposeDimensions();
    if (!wanted || !Number.isFinite(wanted.cols) || !Number.isFinite(wanted.rows)) {
      return;
    }
    const cols = Math.min(500, Math.max(2, wanted.cols));
    const rows = Math.min(300, Math.max(1, wanted.rows));
    if (cols !== this.term.cols || rows !== this.term.rows) {
      this.term.resize(cols, rows);
    }
  }

  setTextSize(size: number) {
    this.term.options.fontSize = size;
    this.fit();
  }

  /** `drawn` runs once the text is on the screen, in the order of the calls. */
  write(data: Uint8Array | string, drawn?: () => void) {
    this.term.write(data, drawn);
  }

  paste(text: string) {
    this.term.paste(text);
    this.term.scrollToBottom();
  }

  /** Reads out what appears, for a screen reader. It costs speed, so it is off at first. */
  readAloud(on: boolean) {
    this.term.options.screenReaderMode = on;
  }

  setWritable(writable: boolean) {
    this.term.options.disableStdin = !writable;
    this.element.classList.toggle("terminal-screen-still", !writable);
  }

  focus() {
    this.term.focus();
  }

  dispose() {
    this.unmount();
    this.themeWatch.disconnect();
    this.term.dispose();
  }

  /** False leaves a key to the browser. */
  private takesKey(event: KeyboardEvent, onLeave: () => void): boolean {
    const command = isMac ? event.metaKey : event.ctrlKey;
    if (command && event.shiftKey && !event.altKey && event.key === "ArrowUp") {
      if (event.type === "keydown") {
        event.preventDefault();
        onLeave();
      }
      return false;
    }
    if (isMac || !event.ctrlKey || event.altKey || event.metaKey) {
      return true;
    }
    const key = event.key.toLowerCase();
    if (key === "v") {
      return false;
    }
    // Ctrl+C copies what is selected, and interrupts when nothing is.
    if (key === "c" && this.term.hasSelection()) {
      if (event.type === "keydown") {
        event.preventDefault();
        document.execCommand("copy");
        this.term.clearSelection();
      }
      return false;
    }
    return true;
  }
}
