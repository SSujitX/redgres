import { useId, useState } from "react";
import NameText from "../../components/NameText";
import { isBooleanType, isLongType, shortType } from "../../text/shortType";

type ValueFieldProps = {
  name: string;
  /** The console's own word for it. Without one, `name` is a column of the data. */
  label?: string;
  /** Empty when there is nothing to tell apart. */
  type: string;
  nullable: boolean;
  /** `undefined`: nothing entered. A new row then gets its default, an existing one keeps its value. */
  value: string | null | undefined;
  /** The stored value; `undefined` for a new row. */
  stored?: string | null;
  /** What an empty field of a new row stands for. */
  placeholder?: string;
  hint?: string;
  problem?: string;
  readOnly?: boolean;
  onChange: (value: string | null | undefined) => void;
};

/** One column of a row, with room for long text. */
export default function ValueField({
  name,
  label = "",
  type,
  nullable,
  value,
  stored,
  placeholder = "",
  hint = "",
  problem = "",
  readOnly = false,
  onChange,
}: ValueFieldProps) {
  const id = useId();
  const shown = value === undefined ? stored : value;
  const text = shown ?? "";
  const changed = value !== undefined;
  const canBeNull = shown !== null && !(shown === undefined && placeholder === "NULL");
  // Enter was meant to send, more often than not.
  const lastBreak = changed && text.endsWith("\n") && !(stored ?? "").endsWith("\n");
  const note = hint || (lastBreak ? "Ends with an empty line, which is saved too." : "");
  const about = [problem ? `${id}-problem` : "", note ? `${id}-hint` : ""].filter(Boolean).join(" ") || undefined;
  const lines = text.split("\n").length;
  // Decided once: another kind of field would lose the cursor while someone types.
  const [tall] = useState(() => isLongType(type) || /^(text|character varying)$/.test(type) || lines > 1 || text.length > 60);
  const shared = {
    id,
    readOnly,
    "aria-invalid": problem ? true : undefined,
    "aria-describedby": about,
  };
  return (
    <div className={changed ? "value-field is-changed" : "value-field"}>
      <div className="value-field-head">
        <label htmlFor={id}>
          {label ? (
            <span>{label}</span>
          ) : (
            <span className="identifier">
              <NameText value={name} />
            </span>
          )}
          {type && !label ? (
            <>
              {" "}
              <span className="value-field-type" title={type}>
                {shortType(type)}
              </span>
            </>
          ) : null}
        </label>
        {readOnly ? null : (
          // Both keep their place while they are of no use, so nothing moves with the first letter.
          <span className="value-field-acts">
            <button type="button" style={{ visibility: changed ? undefined : "hidden" }} onClick={() => onChange(undefined)}>
              {stored === undefined ? "Clear" : "Undo"}
            </button>
            {nullable ? (
              <button type="button" style={{ visibility: canBeNull ? undefined : "hidden" }} onClick={() => onChange(null)}>
                Set to NULL
              </button>
            ) : null}
          </span>
        )}
      </div>
      {isBooleanType(type) && !readOnly ? (
        <select
          {...shared}
          value={shown === undefined ? "default" : shown === null ? "null" : text}
          onChange={(event) => onChange(event.target.value === "default" ? undefined : event.target.value === "null" ? null : event.target.value)}
        >
          {stored === undefined ? <option value="default">{placeholder || "Choose"}</option> : null}
          {nullable ? <option value="null">NULL</option> : null}
          <option value="true">true</option>
          <option value="false">false</option>
        </select>
      ) : tall ? (
        <textarea
          {...shared}
          className="identifier-input"
          rows={Math.min(12, Math.max(1, lines, Math.ceil(text.length / 64)))}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoCorrect="off"
          placeholder={shown === null ? "NULL" : placeholder}
          value={text}
          onChange={(event) => onChange(event.target.value)}
        />
      ) : (
        <input
          {...shared}
          className="identifier-input"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoCorrect="off"
          placeholder={shown === null ? "NULL" : placeholder}
          value={text}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
      {note ? (
        <p id={`${id}-hint`} className="field-hint">
          {note}
        </p>
      ) : null}
      {problem ? (
        <p id={`${id}-problem`} className="field-problem">
          {problem}
        </p>
      ) : null}
    </div>
  );
}
