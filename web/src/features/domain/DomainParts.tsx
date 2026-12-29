import { useId, type ReactNode } from "react";
import Icon from "../../components/icons";
import ServiceLead from "../../components/ServiceRow";
import type { DomainEndpointDef } from "./endpoints";

export type StepState = "done" | "current" | "todo";

const spokenState: Record<StepState, string> = { done: "Done", current: "Now", todo: "Later" };

/**
 * One node on the wire. Finished steps shrink to a line; later ones wait without content. `heading` is one level below
 * the title of the page.
 */
export function Step({
  number,
  title,
  state,
  summary,
  heading: Heading = "h2",
  children,
}: {
  number: number;
  title: string;
  state: StepState;
  summary?: string;
  heading?: "h2" | "h3";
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
          <Heading id={headingId}>{title}</Heading>
          <span className="visually-hidden">{spokenState[state]}</span>
          {summary ? <p className="muted-copy">{summary}</p> : null}
        </div>
        {children}
      </div>
    </section>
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
    <li className="service-row address-row">
      <ServiceLead mark={endpoint.service ?? "redgres"}>
        <label htmlFor={inputId}>{endpoint.title}</label>
        <p id={`${inputId}-about`} className="muted-copy">
          {endpoint.description}
        </p>
      </ServiceLead>
      <input
        id={inputId}
        name={`endpoint_${endpoint.key}`}
        autoComplete="off"
        autoCapitalize="none"
        spellCheck={false}
        autoCorrect="off"
        value={value}
        readOnly={readOnly}
        aria-describedby={`${inputId}-about`}
        onChange={(event) => onChange(event.target.value)}
      />
    </li>
  );
}
