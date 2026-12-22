import type { ReactNode } from "react";
import { RedgresMark } from "./BrandLogo";
import Icon, { EngineMark, type IconName } from "./icons";

export type ServiceMark = "redgres" | "postgres" | "redis" | IconName;

export function ServiceMarkIcon({ mark }: { mark: ServiceMark }) {
  if (mark === "redgres") {
    return <RedgresMark />;
  }
  return mark === "postgres" || mark === "redis" ? (
    <EngineMark service={mark} size={20} />
  ) : (
    <Icon name={mark} size={20} />
  );
}

/** The start of a `.service-row`: a mark on the line of the title, and what it is below. */
export default function ServiceLead({ mark, children }: { mark: ServiceMark; children: ReactNode }) {
  return (
    <div className="service-lead">
      <span className="service-mark">
        <ServiceMarkIcon mark={mark} />
      </span>
      <div className="service-name">{children}</div>
    </div>
  );
}
