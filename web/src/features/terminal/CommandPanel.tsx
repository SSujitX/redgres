import { useEffect, useMemo, useRef, useState } from "react";
import CommandText from "../../components/CommandText";
import Icon from "../../components/icons";
import { useServerSystem } from "../../serverSystem";
import { commandGroups, commandsFor, type ServerCommand } from "../docs/commands";
import { effectText } from "../docs/CommandLine";
import { leaveHint } from "./keys";

type CommandPanelProps = {
  disabled: boolean;
  onClose: () => void;
  /** `close` is true where the list covers the terminal. */
  onChoose: (text: string, close: boolean) => void;
};

function matches(command: ServerCommand, words: string[]): boolean {
  const text = `${command.title}\n${command.text}`.toLowerCase();
  return words.every((word) => text.includes(word));
}

/** The commands of the documentation that work in here. Choosing one puts it at the prompt and does not run it. */
export default function CommandPanel({ disabled, onClose, onChoose }: CommandPanelProps) {
  const [filter, setFilter] = useState("");
  const field = useRef<HTMLInputElement>(null);
  const system = useServerSystem();
  const words = filter.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const groups = useMemo(
    () =>
      commandGroups
        .map((group) => ({
          ...group,
          commands: commandsFor(system).filter((command) => !command.overSsh && command.group === group.id && matches(command, words)),
        }))
        .filter((group) => group.commands.length > 0),
    [filter, system],
  );

  useEffect(() => {
    // On a touch screen the keyboard would cover the list.
    if (window.matchMedia("(hover: hover) and (pointer: fine)").matches) {
      field.current?.focus();
    }
  }, []);

  return (
    <aside
      className="terminal-commands"
      aria-label="Commands"
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          event.stopPropagation();
          onClose();
        }
      }}
    >
      <div className="terminal-commands-head">
        <Icon name="search" size={16} />
        <input
          ref={field}
          type="search"
          aria-label="Filter commands"
          placeholder="Filter commands"
          autoComplete="off"
          spellCheck={false}
          autoCorrect="off"
          value={filter}
          onChange={(event) => setFilter(event.target.value)}
        />
        <button type="button" className="icon-button" aria-label="Close commands" title="Close commands" onClick={onClose}>
          <Icon name="close" size={16} />
        </button>
      </div>
      <div className="terminal-commands-list" tabIndex={-1}>
        {groups.length === 0 ? <p className="muted-copy">No command contains “{filter.trim()}”.</p> : null}
        {groups.map((group) => (
          <section key={group.id} aria-labelledby={`commands-${group.id}`}>
            <h2 id={`commands-${group.id}`}>{group.title}</h2>
            <ul>
              {group.commands.map((command) => (
                <li key={command.id}>
                  <button
                    type="button"
                    className="terminal-command"
                    disabled={disabled}
                    title={command.note}
                    onClick={() => onChoose(command.text, !window.matchMedia("(min-width: 1024px)").matches)}
                  >
                    <span className="terminal-command-title">{command.title}</span>
                    {command.effect ? (
                      <span className={`command-effect command-effect-${command.effect}`}>
                        {effectText[command.effect]}
                      </span>
                    ) : null}
                    <CommandText text={command.text} />
                  </button>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
      <p className="terminal-commands-foot">
        Choosing a command puts it at the prompt. Nothing runs until you press Enter.
        <span className="terminal-leave-hint"> {leaveHint}</span>
      </p>
    </aside>
  );
}
