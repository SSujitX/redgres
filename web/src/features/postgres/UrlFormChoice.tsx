import { useId, type ReactNode } from "react";
import CopyCommand from "../../components/CopyCommand";
import { headingPlace } from "../docs/places";
import type { UrlForm } from "./urlForm";

const forms: readonly { value: UrlForm; label: string; pooled?: true }[] = [
  { value: "most", label: "Most programs" },
  { value: "node", label: "Node.js with pg" },
  { value: "go", label: "Go with lib/pq", pooled: true },
  { value: "php", label: "PHP, Laravel", pooled: true },
];

/**
 * Not PDO::ATTR_EMULATE_PREPARES, which saves the rows as well: Laravel 12 and older then write true and false as 1 and 0
 * into the SQL, and a boolean column refuses a number.
 */
const laravelLine = "'options' => [PDO::PGSQL_ATTR_DISABLE_PREPARES => true],";

/** For which kind of program the connection URLs above it are written, and what that program needs besides. */
export default function UrlFormChoice({
  value,
  pooled,
  onChange,
  onSelectArticle,
}: {
  value: UrlForm;
  /** One of the URLs goes through PgBouncer, where some programs lose rows without a setting. */
  pooled: boolean;
  onChange: (form: UrlForm) => void;
  onSelectArticle: (id: string, place?: string) => void;
}) {
  const id = useId();
  const more = (heading: string, words: string) => (
    <button type="button" className="doc-link" onClick={() => onSelectArticle("postgres-connect", headingPlace(heading))}>
      {words}
    </button>
  );
  const about: Record<UrlForm, ReactNode> = {
    most: pooled ? (
      <>
        <b>PHP, Laravel, or Go with lib/pq?</b> Choose yours before you copy. They need one more setting for the pooled URL,
        or rows get lost without an error.
      </>
    ) : (
      "The copied URL contains the real password."
    ),
    node: (
      <>
        For the package pg from version 8.16 on, also below Drizzle, Sequelize, TypeORM and Prisma 7. The package postgres
        and Bun take Most programs. {more("Node.js and Prisma", "Which one do I need?")}
      </>
    ),
    go: (
      <>
        For programs in Go with the package lib/pq, such as Gitea. Without <code>binary_parameters=yes</code>{" "}
        <b>rows land in the wrong table</b> at the pooled URL, and no error says so. The package pgx takes Most programs.{" "}
        {more("PHP, Laravel and Go with lib/pq", "Where Gitea takes it")}
      </>
    ),
    php: (
      <>
        The URL stays the same, but PHP needs one more line for the pooled one, or <b>rows get lost</b> without an error.
        Laravel takes it in <code>config/database.php</code>, in the connection <code>pgsql</code>.{" "}
        {more("PHP, Laravel and Go with lib/pq", "Other PHP, and lost rows")}
      </>
    ),
  };
  return (
    <div className="url-form">
      <fieldset className="segmented" aria-describedby={`${id}-about`}>
        <legend className="visually-hidden">Copy the URL for</legend>
        {forms
          .filter((form) => pooled || !form.pooled)
          .map((form) => (
            <label key={form.value}>
              <input type="radio" name={`${id}-form`} checked={value === form.value} onChange={() => onChange(form.value)} />
              {form.label}
            </label>
          ))}
      </fieldset>
      <p id={`${id}-about`} className="muted-copy">
        {about[value]}
      </p>
      {value === "php" ? <CopyCommand text={laravelLine} label="Copy the line for Laravel" /> : null}
    </div>
  );
}
