import { useState } from "react";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import { commandText } from "./commandText";

export type CommandGroup = { id: string; commands: string[] };

/** What a group of commands is for, in the words of somebody who does not know Redis by heart. */
const words: Record<string, { name: string; about: string }> = {
  connection: { name: "Connection", about: "Sign in, and choose a database. Every program needs it." },
  server: { name: "Figures of Redis", about: "Version, memory and time. Many job libraries read them at the start." },
  keys: { name: "Keys", about: "Look for keys, rename and delete them, and say when they expire." },
  strings: { name: "Values", about: "Texts and counters: the usual cache." },
  bits: { name: "Flags and estimates", about: "Yes or no for many things, and how many there are." },
  hashes: { name: "Hashes", about: "Records with named fields, such as a session." },
  lists: { name: "Lists", about: "Simple queues, first in, first out." },
  sets: { name: "Sets", about: "Collections in which each entry stands once, such as tags." },
  "sorted-sets": { name: "Sorted sets", about: "Rankings, delayed jobs, and places on a map." },
  streams: { name: "Streams", about: "Lists of events, and queues with groups of workers." },
  transactions: { name: "Transactions", about: "Several commands as one." },
  scripts: { name: "Scripts", about: "Small programs inside Redis. Locks and job libraries need them." },
  messages: { name: "Messages", about: "Publish and subscribe: live messages between programs." },
};

type CommandGroupsProps = {
  groups: CommandGroup[];
  chosen: Set<string>;
  /** These are open from the start, because one of their commands is why the owner is here. */
  open?: string[];
  locked: boolean;
  onChoose: (commands: string[], checked: boolean) => void;
};

/** The tested commands in groups. A whole group is one tick, and each opens to its single commands. */
export default function CommandGroups({ groups, chosen, open = [], locked, onChoose }: CommandGroupsProps) {
  const [shown, setShown] = useState(() => new Set(groups.filter((group) => group.commands.some((command) => open.includes(command))).map(({ id }) => id)));

  return (
    <fieldset className="command-groups">
      <legend>Commands</legend>
      {groups.map(({ id, commands }) => {
        const name = words[id]?.name ?? displayText(id);
        const count = commands.filter((command) => chosen.has(command)).length;
        const isOpen = shown.has(id);
        return (
          <div key={id} className="command-group">
            <label className="command-group-all">
              <input
                ref={(box) => {
                  if (box) {
                    box.indeterminate = count > 0 && count < commands.length;
                  }
                }}
                type="checkbox"
                name="command_group"
                value={id}
                aria-label={`All of ${name}`}
                aria-describedby={words[id] ? `command-group-${id}` : undefined}
                aria-disabled={locked || undefined}
                checked={count === commands.length}
                onChange={() => {
                  if (!locked) {
                    onChoose(commands, count < commands.length);
                  }
                }}
              />
              <span className="command-group-name">{name}</span>
              {words[id] ? (
                <span id={`command-group-${id}`} className="command-group-about">
                  {words[id].about}
                </span>
              ) : null}
            </label>
            <button
              type="button"
              className="command-group-open"
              aria-expanded={isOpen}
              aria-label={`${name}: ${count} of ${commands.length} commands`}
              onClick={() =>
                setShown((current) => {
                  const next = new Set(current);
                  if (!next.delete(id)) {
                    next.add(id);
                  }
                  return next;
                })
              }
            >
              <span className="metric">
                {count} of {commands.length}
              </span>
              <Icon name="chevron-right" size={16} />
            </button>
            {isOpen ? (
              <div className="command-checklist" role="group" aria-label={name}>
                {commands.map((command) => (
                  <label key={command}>
                    <input
                      type="checkbox"
                      name="commands"
                      value={command}
                      checked={chosen.has(command)}
                      aria-disabled={locked || undefined}
                      onChange={(event) => {
                        if (!locked) {
                          onChoose([command], event.target.checked);
                        }
                      }}
                    />
                    <span className="bidi-isolate identifier">{commandText(command)}</span>
                  </label>
                ))}
              </div>
            ) : null}
          </div>
        );
      })}
    </fieldset>
  );
}
