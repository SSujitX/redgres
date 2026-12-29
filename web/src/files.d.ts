// What Bun can import besides code, and TypeScript does not know.
declare module "*.css" {}

/** The text of a file. Only tests ask for it. */
declare module "*?raw" {
  const text: string;
  export default text;
}

interface ImportMeta {
  /** The texts of all files that match, by their paths. Only tests ask for them. */
  glob<T extends string>(pattern: string | string[], options: { query: "?raw"; import: "default"; eager: true }): Record<string, T>;
}
