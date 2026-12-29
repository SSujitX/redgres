/** Programs read the same URL in different ways. */
export type UrlForm = "most" | "node" | "go" | "php";

/**
 * "node": the package "pg" takes `sslmode=require` for a full check of the certificate, which fails while the server has
 * made its own. `uselibpqcompat` gives the word the meaning that it has everywhere else: encrypt.
 *
 * "go": the package "lib/pq" sends a statement without a name first and its values afterwards. Behind PgBouncer the two can
 * reach different connections, so answers get mixed up and rows land in the wrong table. With `binary_parameters` it sends
 * both at once.
 *
 * "php": the URL is the same. The setting that it needs stands in the program (UrlFormChoice.tsx).
 *
 * Other programs send a parameter that they do not know to PostgreSQL, which refuses it, so each form is for its package only.
 */
export function inForm(url: string, form: UrlForm): string {
  switch (form) {
    case "node":
      return url.replace("?sslmode=require", "?uselibpqcompat=true&sslmode=require");
    case "go":
      return url.replace("?sslmode=require", "?sslmode=require&binary_parameters=yes");
    default:
      return url;
  }
}
