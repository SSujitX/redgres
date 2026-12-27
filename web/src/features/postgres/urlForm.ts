/** Programs read the same URL in different ways. */
export type UrlForm = "most" | "node";

/**
 * The driver "pg" of Node.js takes `sslmode=require` for a full check of the certificate, which fails while the server
 * has made its own. `uselibpqcompat` gives the word the meaning that it has everywhere else: encrypt. Other programs send
 * a parameter that they do not know to PostgreSQL, which refuses it, so this form is for "pg" only.
 */
export function inForm(url: string, form: UrlForm): string {
  return form === "node" ? url.replace("?sslmode=require", "?uselibpqcompat=true&sslmode=require") : url;
}
