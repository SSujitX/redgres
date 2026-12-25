import type { ReactNode } from "react";
import type { Measured, Stats } from "../../api/server";
import { ServiceMarkIcon } from "../../components/ServiceRow";
import { displayText } from "../../text/displayText";
import { formatDay } from "../../text/auditText";
import { formatLimit } from "../../text/formatBytes";
import { diskName, fineShare, freeShare, lowDisk, notMeasured, plainSize, serviceName, serviceNames, size, sizeOf, type Disk } from "./words";

type Service = Stats["services"][number];

const expected = ["postgresql", "pgbouncer", "redis", "redgres", "other"];

/** What uses the server, and how much of all of it. */
export function ServiceUse({ stats }: { stats: Stats | null }) {
  const total = stats?.memory?.total_bytes ?? 0;
  if (stats && stats.services.length === 0) {
    return (
      <section className="service-use">
        <h2>What uses the server</h2>
        <p className="muted-copy">This server does not let Redgres tell its services apart.</p>
      </section>
    );
  }
  return (
    <section className="service-use">
      <table>
        <caption>
          <h2>What uses the server</h2>
        </caption>
        <thead>
          <tr>
            <th scope="col">
              <span className="visually-hidden">Service</span>
            </th>
            <th scope="col">Processor</th>
            <th scope="col">Memory</th>
          </tr>
        </thead>
        <tbody>
          {stats
            ? stats.services.map((service) => <ServiceRow key={service.id} service={service} total={total} />)
            : expected.map((id) => (
                <tr key={id}>
                  <ServiceHead id={id} />
                  <td colSpan={2}>
                    <span className="loading-line" />
                  </td>
                </tr>
              ))}
        </tbody>
      </table>
    </section>
  );
}

function ServiceHead({ id, children }: { id: string; children?: ReactNode }) {
  return (
    <th scope="row">
      <div className="service-use-lead">
        <span className="service-mark">
          <ServiceMarkIcon mark={serviceNames[id]?.mark ?? "rest"} />
        </span>
        <span>
          {serviceName(id)}
          {children}
        </span>
      </div>
    </th>
  );
}

function ServiceRow({ service, total }: { service: Service; total: number }) {
  const { id, running, cpu_percent, memory_bytes, processes } = service;
  if (!running && id !== "other") {
    return (
      <tr>
        <ServiceHead id={id} />
        <td colSpan={2}>
          <span className="status-unavailable">Not running</span>
        </td>
      </tr>
    );
  }
  return (
    <tr>
      <ServiceHead id={id}>
        {id === "other" ? (
          <small>The system and other programs</small>
        ) : processes === null ? null : (
          <small>{processes === 1 ? "1 process" : `${processes} processes`}</small>
        )}
      </ServiceHead>
      <Amount value={cpu_percent} of={100}>
        {cpu_percent === null ? "" : fineShare(cpu_percent)}
      </Amount>
      <Amount value={memory_bytes} of={total}>
        {memory_bytes === null ? "" : size(memory_bytes)}
      </Amount>
    </tr>
  );
}

/** A number, and how much that is of the whole server. */
function Amount({ value, of, children }: { value: Measured; of: number; children: string }) {
  if (value === null) {
    return (
      <td>
        <span className="muted-copy" aria-label={notMeasured} title={notMeasured}>
          –
        </span>
      </td>
    );
  }
  return (
    <td>
      <span>{children}</span>
      {of > 0 ? (
        <span className="share-bar" aria-hidden="true">
          <span style={{ width: `${Math.min(100, (value / of) * 100)}%` }} />
        </span>
      ) : null}
    </td>
  );
}

type DisksProps = {
  /** Null until they are measured. */
  disks: Pick<Disk, "mount" | "total_bytes" | "free_bytes">[] | null;
  /** How much of it the logs of the server may take, or null when nobody knows. */
  logLimitMb: number | null;
  onChangeLimit: () => void;
};

export function Disks({ disks, logLimitMb, onChangeLimit }: DisksProps) {
  return (
    <section className="disks">
      <h2>Disk space</h2>
      {disks === null ? (
        <span className="loading-line" />
      ) : disks.length === 0 ? (
        <p className="muted-copy">{notMeasured}</p>
      ) : (
        <ul>
          {disks.map((disk) => (
            <li key={disk.mount}>
              {disks.length > 1 ? <h3>{disk.mount === "/" ? "System" : <span className="identifier">{diskName(disk)}</span>}</h3> : null}
              <p>
                <b>{plainSize(disk.free_bytes)} free</b> of {plainSize(disk.total_bytes)}
              </p>
              <span className={freeShare(disk) < lowDisk ? "share-bar share-bar-low" : "share-bar"} aria-hidden="true">
                <span style={{ width: `${(1 - freeShare(disk)) * 100}%` }} />
              </span>
            </li>
          ))}
        </ul>
      )}
      {disks !== null && logLimitMb !== null ? (
        <p className="disks-logs">
          Server logs may take up to {formatLimit(logLimitMb)} of it.{" "}
          <button type="button" className="link-button" onClick={onChangeLimit}>
            Change the limit
          </button>
        </p>
      ) : null}
    </section>
  );
}

/** What this server is. The numbers of the load stand here, because only some owners read them. */
export function ThisServer({ stats }: { stats: Stats | null }) {
  const { system, cpu, memory, network } = stats ?? {};
  const waits = [
    cpu?.waiting_percent != null && `${fineShare(cpu.waiting_percent)} for the disk`,
    // Only on a virtual server that has to share, so 0 is not worth a word.
    Boolean(cpu?.stolen_percent) && `${fineShare(cpu?.stolen_percent ?? 0)} for its host`,
  ];
  const traffic = [
    network?.received_bytes != null && `${plainSize(network.received_bytes)} received`,
    network?.sent_bytes != null && `${plainSize(network.sent_bytes)} sent`,
  ];
  // The third says that it is long and needs the whole width.
  const facts: [string, string | false | undefined | null, true?][] = [
    ["System", system?.os, true],
    ["Kernel", system?.kernel && [system.kernel, system.arch].filter(Boolean).join(", "), true],
    ["Processor", system?.cpu_model, true],
    ["Running since", system?.started_at && formatDay(system.started_at)],
    ["Time zone", system?.timezone],
    // Of the last 1, 5 and 15 minutes. The documentation explains it.
    ["Load", cpu?.load.length === 3 && cpu.load.map((load) => load.toFixed(2)).join(", ")],
    ["Swap", memory && (memory.swap_total_bytes > 0 ? sizeOf(memory.swap_used_bytes, memory.swap_total_bytes) : "None")],
    ["Processor waits", waits.filter(Boolean).join(", "), true],
    ["Traffic since the start", traffic.filter(Boolean).join(", "), true],
  ];
  const known = facts.flatMap(([name, value, long]) => (value ? [{ name, value, long }] : []));
  return (
    <section className="this-server">
      <h2>This server</h2>
      {stats === null ? (
        <span className="loading-line" />
      ) : known.length === 0 ? (
        <p className="muted-copy">It does not say what it is.</p>
      ) : (
        <dl>
          {known.map(({ name, value, long }) => (
            <div key={name} className={long ? "this-server-long" : undefined}>
              <dt>{name}</dt>
              <dd>{displayText(value)}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
}
