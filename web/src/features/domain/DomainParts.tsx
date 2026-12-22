import { useId, type ReactNode } from "react";
import Icon, { EngineMark } from "../../components/icons";
import type { DomainEndpointDef } from "./endpoints";

export type StepState = "done" | "current" | "todo";

const spokenState: Record<StepState, string> = { done: "Done", current: "Now", todo: "Later" };

/** One node on the wire. Finished steps shrink to a line; later ones wait without content. */
export function Step({
  number,
  title,
  state,
  summary,
  children,
}: {
  number: number;
  title: string;
  state: StepState;
  summary?: string;
  children?: ReactNode;
}) {
  const headingId = useId();
  return (
    <section className={`step step-${state}`} aria-labelledby={headingId}>
      <span className="step-node" aria-hidden="true">
        {state === "done" ? <Icon name="check" size={14} /> : number}
      </span>
      <div className="step-body">
        <div className="step-head">
          <h2 id={headingId}>{title}</h2>
          <span className="visually-hidden">{spokenState[state]}</span>
          {summary ? <p className="muted-copy">{summary}</p> : null}
        </div>
        {children}
      </div>
    </section>
  );
}

export function Choice({
  name,
  value,
  title,
  about,
  checked,
  onChange,
}: {
  name: string;
  value: string;
  title: string;
  about: string;
  checked: boolean;
  onChange: () => void;
}) {
  const aboutId = useId();
  return (
    <label className="choice">
      <input type="radio" name={name} value={value} checked={checked} onChange={onChange} aria-describedby={aboutId} />
      <span>
        <span className="choice-title">{title}</span>
        <span id={aboutId} className="choice-about" aria-hidden="true">
          {about}
        </span>
      </span>
    </label>
  );
}

export function EndpointMark({ endpoint }: { endpoint: DomainEndpointDef }) {
  return (
    <span className="address-mark">
      {endpoint.service ? <EngineMark service={endpoint.service} size={18} /> : <Icon name="overview" size={18} />}
    </span>
  );
}

export function DomainEndpointField({
  endpoint,
  value,
  readOnly,
  onChange,
}: {
  endpoint: DomainEndpointDef;
  value: string;
  readOnly: boolean;
  onChange: (value: string) => void;
}) {
  const inputId = `domain-endpoint-${endpoint.key}`;
  return (
    <li>
      <EndpointMark endpoint={endpoint} />
      <div className="address-name">
        <label htmlFor={inputId}>{endpoint.title}</label>
        <p id={`${inputId}-about`} className="muted-copy">
          {endpoint.description}
        </p>
      </div>
      <input
        id={inputId}
        name={`endpoint_${endpoint.key}`}
        autoComplete="off"
        value={value}
        readOnly={readOnly}
        placeholder={endpoint.placeholder}
        aria-describedby={`${inputId}-about`}
        onChange={(event) => onChange(event.target.value)}
      />
    </li>
  );
}
