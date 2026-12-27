import { useId } from "react";
import { headingPlace } from "../docs/places";
import type { UrlForm } from "./urlForm";

const forms: readonly { value: UrlForm; label: string }[] = [
  { value: "most", label: "Most programs" },
  { value: "node", label: "Node.js" },
];

/** For which kind of program the connection URLs above it are written. */
export default function UrlFormChoice({
  value,
  onChange,
  onSelectArticle,
}: {
  value: UrlForm;
  onChange: (form: UrlForm) => void;
  onSelectArticle: (id: string, place?: string) => void;
}) {
  const id = useId();
  return (
    <div className="url-form">
      <fieldset className="segmented" aria-describedby={`${id}-about`}>
        <legend className="visually-hidden">Copy the URL for</legend>
        {forms.map((form) => (
          <label key={form.value}>
            <input type="radio" name={`${id}-form`} checked={value === form.value} onChange={() => onChange(form.value)} />
            {form.label}
          </label>
        ))}
      </fieldset>
      <p id={`${id}-about`} className="muted-copy">
        {value === "node" ? (
          <>
            For the package pg from version 8.16 on.{" "}
            <button type="button" className="doc-link" onClick={() => onSelectArticle("postgres-connect", headingPlace("Node.js and Prisma"))}>
              Which one do I need?
            </button>
          </>
        ) : (
          "The copied URL contains the real password."
        )}
      </p>
    </div>
  );
}
