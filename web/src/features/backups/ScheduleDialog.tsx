import { useId, useState, type RefObject } from "react";
import { setSchedule, type ChosenSchedule, type Day, type Schedule } from "../../api/backups";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import BackupDialog from "./BackupDialog";
import { listOf, plainSize } from "../server/words";
import { daysText, halfHours, hereText, often, timesOf, week } from "./scheduleText";

type ScheduleDialogProps = {
  schedule: Schedule;
  /** For how many days backups are kept now. */
  keepDays: number;
  /** How large the last backup is, or 0. */
  size: number;
  csrf: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  onSaved: (chosen: ChosenSchedule) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

const keepChoices = [3, 7, 14, 30, 60, 90, 365];

/**
 * When backups are made by themselves, and for how long they stay. It begins with what is in force and then belongs to
 * the owner: what the server says meanwhile changes nothing here. Who turns them on finds "on" chosen already.
 */
export default function ScheduleDialog({ schedule, keepDays, size, csrf, onSaved, ...rest }: ScheduleDialogProps) {
  const id = useId();
  const [enabled, setEnabled] = useState(true);
  const [days, setDays] = useState<readonly Day[]>(schedule.days);
  const [time, setTime] = useState(schedule.time);
  const [every, setEvery] = useState(schedule.every);
  const [keep, setKeep] = useState(keepDays);
  /** So that the present value stays in the list. */
  const [before] = useState(keepDays);
  const { zone, offset_minutes: offset } = schedule;
  const here = hereText(time, offset);
  const none = enabled && days.length === 0;
  const fewer = keep < keepDays;
  const times = timesOf(time, every);

  function choose(day: Day, chosen: boolean) {
    setDays(week.map((one) => one.day).filter((one) => (one === day ? chosen : days.includes(one))));
  }

  return (
    <BackupDialog<ChosenSchedule>
      {...rest}
      title="Automatic backups"
      confirm={enabled === schedule.enabled ? "Save" : enabled ? "Turn on" : "Turn off"}
      incomplete={none}
      // Turned off without a day it keeps those that it had, because the server takes no schedule without one.
      send={(password) => setSchedule({ enabled, days: days.length > 0 ? [...days] : schedule.days, time, every, keep_days: keep }, password, csrf)}
      onDone={onSaved}
    >
      {(submitting) => (
        <>
          <fieldset className="segmented backup-switch" disabled={submitting}>
            <legend className="visually-hidden">Automatic backups</legend>
            {[true, false].map((on) => (
              <label key={String(on)}>
                <input type="radio" name={`${id}-on`} checked={enabled === on} onChange={() => setEnabled(on)} />
                {on ? "On" : "Off"}
              </label>
            ))}
          </fieldset>
          <fieldset className="backup-days" disabled={submitting || !enabled} aria-describedby={`${id}-days`}>
            <legend>Days</legend>
            <div>
              {week.map(({ day, short, name }) => (
                <label key={day}>
                  <input type="checkbox" aria-label={name} checked={days.includes(day)} onChange={(event) => choose(day, event.target.checked)} />
                  {short}
                </label>
              ))}
            </div>
            <p id={`${id}-days`} className={none ? "field-problem" : "field-hint"} role="status">
              {none ? "Choose at least one day." : enabled ? daysText(days) : `Nothing is backed up by itself.${fewer ? "" : " What is there stays."}`}
            </p>
          </fieldset>
          <div className="field-stack">
            <label htmlFor={`${id}-often`}>How often on such a day</label>
            <select
              id={`${id}-often`}
              value={every}
              disabled={submitting || !enabled}
              aria-describedby={every > 0 ? `${id}-times` : undefined}
              onChange={(event) => setEvery(Number(event.target.value))}
            >
              {often.map(({ every: one, words }) => (
                <option key={one} value={one}>
                  {words}
                </option>
              ))}
            </select>
            {every > 0 ? (
              <p id={`${id}-times`} className="field-hint" role="status">
                {times.length > 6 ? `${times.length} a day, the first at ${times[0]}` : `At ${listOf(times)}`}. The one at {time} is also restored as a test.
                Those of the last 2 days all stay, so there are about {times.length * 2}
                {size > 0 ? ` of ${plainSize(size)} each` : ""}.
              </p>
            ) : null}
            <label htmlFor={`${id}-time`}>{every > 0 ? "Counted from" : "Time"}</label>
            <select
              id={`${id}-time`}
              value={time}
              disabled={submitting || !enabled}
              aria-describedby={`${id}-zone`}
              onChange={(event) => setTime(event.target.value)}
            >
              {halfHours.map((one) => (
                <option key={one}>{one}</option>
              ))}
            </select>
            <p id={`${id}-zone`} className="field-hint">
              In the server’s time zone{zone ? `, ${displayText(zone.replaceAll("_", " "))}` : ""}.{here ? ` For you that is now ${here}.` : ""}
            </p>
            <label htmlFor={`${id}-keep`}>Keep backups for</label>
            <select
              id={`${id}-keep`}
              value={keep}
              disabled={submitting}
              aria-describedby={`${id}-kept`}
              onChange={(event) => setKeep(Number(event.target.value))}
            >
              {[...new Set([...keepChoices, before])]
                .sort((a, b) => a - b)
                .map((one) => (
                  <option key={one} value={one}>
                    {countOf(one, "day")}
                  </option>
                ))}
            </select>
            <p id={`${id}-kept`} className={fewer ? "field-hint backup-lacks" : "field-hint"} role="status">
              {fewer
                ? "Older backups are deleted with the next one."
                : `${every > 0 ? "After 2 days one of each day stays. " : ""}Days without a backup do not count.`}
            </p>
          </div>
        </>
      )}
    </BackupDialog>
  );
}
