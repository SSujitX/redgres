import { useRef, useState } from "react";
import type { Stats } from "../../api/server";
import { displayText } from "../../text/displayText";
import { arrange, type ProcessOrder } from "./arrange";
import { fineShare, notMeasured, serviceName, size } from "./words";

const orders: { value: ProcessOrder; label: string }[] = [
  { value: "cpu", label: "Processor" },
  { value: "memory", label: "Memory" },
];

/** The busiest programs. While the pointer or the focus is on the list its order stays, only the numbers go on. */
export default function Processes({ stats }: { stats: Stats | null }) {
  const [order, setOrder] = useState<ProcessOrder>("cpu");
  const [still, setStill] = useState(false);
  const before = useRef<{ order: ProcessOrder; pids: number[] }>({ order, pids: [] });
  const processes = stats?.processes ?? [];
  if (stats && processes.length === 0) {
    return (
      <section className="processes">
        <h2>Busiest processes</h2>
        <p className="muted-copy">This server does not let Redgres see its processes.</p>
      </section>
    );
  }
  const same = before.current.order === order;
  const shown = arrange(processes, order, same ? before.current.pids : [], still && same);
  before.current = { order, pids: shown.map((process) => process.pid) };
  const none = (
    <span className="muted-copy" aria-label={notMeasured} title={notMeasured}>
      –
    </span>
  );
  return (
    <section className="processes" aria-labelledby="processes-title">
      <div className="processes-head">
        <h2 id="processes-title">Busiest processes</h2>
        <fieldset className="segmented">
          <legend className="visually-hidden">Busiest by</legend>
          {orders.map(({ value, label }) => (
            <label key={value}>
              <input type="radio" name="process-order" checked={order === value} onChange={() => setOrder(value)} />
              {label}
            </label>
          ))}
        </fieldset>
      </div>
      <table onPointerEnter={() => setStill(true)} onPointerLeave={() => setStill(false)} aria-busy={stats === null}>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Account</th>
            <th scope="col">Part of</th>
            <th scope="col">Process ID</th>
            <th scope="col">Processor</th>
            <th scope="col">Memory</th>
          </tr>
        </thead>
        <tbody>
          {stats
            ? shown.map(({ pid, name, account, service, cpu_percent, memory_bytes }) => (
                <tr key={pid}>
                  <th scope="row">
                    <span className="identifier bidi-isolate">{displayText(name)}</span>
                  </th>
                  <td className="bidi-isolate">{displayText(account)}</td>
                  <td>{service && service !== "other" ? serviceName(service) : ""}</td>
                  <td>{pid}</td>
                  <td>{cpu_percent === null ? none : fineShare(cpu_percent)}</td>
                  <td>{memory_bytes === null ? none : size(memory_bytes)}</td>
                </tr>
              ))
            : Array.from({ length: 10 }, (_, index) => (
                <tr key={index}>
                  <td colSpan={6}>
                    <span className="loading-line" />
                  </td>
                </tr>
              ))}
        </tbody>
      </table>
    </section>
  );
}
