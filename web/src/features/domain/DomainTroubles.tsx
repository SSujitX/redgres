import type { ReactNode } from "react";
import type { Trouble } from "./health";

/** What the last look at the domain found, the worst first. Each message has what to press beside it. */
export default function DomainTroubles({
  troubles,
  actionOf,
}: {
  troubles: Trouble[];
  actionOf: (trouble: Trouble) => ReactNode;
}) {
  return (
    <div className="domain-troubles" role="status">
      {troubles.map((trouble) => (
        <div key={trouble.id} className={trouble.now ? "form-error domain-trouble" : "form-warning domain-trouble"}>
          <p>
            <b>{trouble.what}</b> {trouble.todo}
          </p>
          {actionOf(trouble)}
        </div>
      ))}
    </div>
  );
}
