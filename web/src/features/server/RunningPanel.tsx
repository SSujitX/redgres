import { useEffect, useState, type ReactNode } from "react";
import Icon from "../../components/icons";
import { stopwatch } from "./words";

/** After this the owner should not only wait. */
const longSilence = 300_000;

type RunningPanelProps = {
  title: ReactNode;
  /** What happens at this moment. Screen readers hear every new one. */
  step: string;
  /** Null as long as the server has not said when it began. */
  startedAt: string | null;
  /** Since when the server has not answered, or 0. */
  silentSince: number;
  /** In place of the usual words, when the silence is part of what was asked for. */
  silentStep?: string;
  children?: ReactNode;
};

/** What the server does right now. Nobody knows how long it takes, so the time runs and no bar pretends to know. */
export default function RunningPanel({ title, step, startedAt, silentSince, silentStep, children }: RunningPanelProps) {
  const [now, setNow] = useState(Date.now);
  /** Known here from the start. After a reload it is what the server wrote down. */
  const [seenAt] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const words =
    silentSince === 0
      ? step
      : now - silentSince > longSilence
        ? "The server has been silent for five minutes. If it stays away, look at it over SSH or in the panel of your hosting company."
        : (silentStep ?? "The server does not answer right now. This page keeps asking.");
  return (
    <section className="care-run care-run-on" aria-label="What the server does now">
      <p className="care-run-title">
        <Icon name="spinner" size={18} className="spinner" />
        <span>{title}</span>
        {/* Changes every second, so it is for the eyes only. */}
        <span className="care-run-time" aria-hidden="true">
          {stopwatch(now - (startedAt ? Date.parse(startedAt) : seenAt))}
        </span>
      </p>
      <p className="care-run-step" role="status">
        <span className="visually-hidden">{title}. </span>
        {words}
      </p>
      {children}
    </section>
  );
}
