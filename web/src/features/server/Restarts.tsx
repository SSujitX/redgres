import type { CareService, CareState } from "../../api/server";
import ServiceLead, { type ServiceMark } from "../../components/ServiceRow";
import { displayText } from "../../text/displayText";
import { downWith, losesUsers } from "./careText";
import type { CareQuestion } from "./CareDialog";
import type { Ask } from "./UpdatesPage";
import { serviceNames, someOf } from "./words";

const about: Record<CareService, string> = {
  postgresql: "All databases are away for some seconds",
  pgbouncer: "Pooled connections are away for some seconds",
  redis: "Redis is away while it loads its data, its keys stay",
  tunnel: "Your domain is away for some seconds",
  redgres: "This console is away for some seconds",
};

const order = Object.keys(about) as CareService[];

/** Restarting one service or the whole server, each with what is away meanwhile. */
export default function Restarts({ state, busy, onAsk }: { state: CareState | null; busy: boolean; onAsk: Ask }) {
  // Before the first look only this console is known to be here.
  const here = state ? order.filter((service) => state.services.includes(service)) : (["redgres"] as const);
  const waitsFor = state?.reboot_for.map(displayText) ?? [];
  const forgets = state?.redis_users_in_memory ?? false;
  return (
    <section className="care-section" aria-labelledby="care-restart">
      <div className="care-head">
        <h2 id="care-restart" tabIndex={-1}>
          Restart
        </h2>
      </div>
      <ul className="service-list">
        {here.map((service) => (
          <Row
            key={service}
            mark={serviceNames[service].mark}
            name={serviceNames[service].name}
            about={forgets && service === "redis" ? "Redis loses its users" : about[service]}
            needed={
              state?.restart_needed.includes(service)
                ? "It still runs the version from before an update."
                : state?.settings_wait && service === "postgresql"
                  ? "Some of its settings wait for a restart."
                  : ""
            }
            busy={busy}
            question={{
              title: `Restart ${serviceNames[service].name}?`,
              intro: forgets && service === "redis" ? losesUsers.warning : downWith[service],
              agree: forgets && service === "redis" ? losesUsers.agree : undefined,
              confirm: `Restart ${serviceNames[service].name}`,
              request: { action: "restart", service },
            }}
            onAsk={onAsk}
          />
        ))}
        <Row
          mark="power"
          name="The server"
          about="Everything on it is away for a minute or two"
          needed={
            state?.reboot_needed
              ? `An update waits for a restart${waitsFor.length > 0 ? `: ${someOf(waitsFor)}` : ""}.`
              : ""
          }
          busy={busy}
          question={{
            title: "Restart the server?",
            intro: `Everything on this server is away for a minute or two: databases, Redis, this console and whatever else runs here. All of it starts again by itself. This page waits and comes back.${
              forgets ? ` ${losesUsers.warning}` : ""
            }`,
            agree: forgets ? losesUsers.agree : undefined,
            confirm: "Restart the server",
            request: { action: "reboot" },
          }}
          onAsk={onAsk}
        />
      </ul>
    </section>
  );
}

type RowProps = {
  mark: ServiceMark;
  name: string;
  about: string;
  /** Why it should be restarted, or empty. */
  needed: string;
  busy: boolean;
  question: CareQuestion;
  onAsk: Ask;
};

function Row({ mark, name, about: text, needed, busy, question, onAsk }: RowProps) {
  return (
    <li className="service-row">
      <ServiceLead mark={mark}>
        <h3>{name}</h3>
        <p className="muted-copy">{text}</p>
        {needed ? <p className="care-needed">{needed}</p> : null}
      </ServiceLead>
      <button
        type="button"
        className="text-button"
        aria-label={question.confirm}
        disabled={busy}
        onClick={(event) => onAsk(question, event.currentTarget)}
      >
        Restart
      </button>
    </li>
  );
}
