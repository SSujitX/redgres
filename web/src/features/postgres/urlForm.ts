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
 * "php": the URL is the same. The setting that it needs stands in the program (laravelLine).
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

/**
 * What the connection `pgsql` in config/database.php of Laravel needs at the pooled port. PHP 8.5 gave the setting a new
 * name and complains about the old one, and an older PHP does not know the new one. Laravel asks in the same way for the
 * certificate of MySQL.
 *
 * Not PDO::ATTR_EMULATE_PREPARES, which saves the rows as well: Laravel 12 and older then write true and false as 1 and 0
 * into the SQL, and a boolean column refuses a number.
 */
export const laravelLine =
  "'options' => [(PHP_VERSION_ID >= 80500 ? Pdo\\Pgsql::ATTR_DISABLE_PREPARES : PDO::PGSQL_ATTR_DISABLE_PREPARES) => true],";
