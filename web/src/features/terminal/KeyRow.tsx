import type { ReactNode } from "react";
import Icon from "../../components/icons";
import { terminalSession, type SoftKey } from "./session";

const keys: { key: SoftKey; name: string; face: ReactNode }[] = [
  { key: "left", name: "Left", face: <Icon name="arrow-left" size={16} /> },
  { key: "up", name: "Up", face: <Icon name="arrow-up" size={16} /> },
  { key: "down", name: "Down", face: <Icon name="arrow-down" size={16} /> },
  { key: "right", name: "Right", face: <Icon name="arrow-right" size={16} /> },
  { key: "pipe", name: "Pipe", face: "|" },
];

/** The keys a shell needs and the keyboard of a phone does not have. Shown on touch screens. */
export default function KeyRow({ ctrl, disabled }: { ctrl: boolean; disabled: boolean }) {
  function button(key: SoftKey, name: string, face: ReactNode) {
    return (
      <button key={key} type="button" aria-label={name} disabled={disabled} onClick={() => terminalSession.press(key)}>
        {face}
      </button>
    );
  }
  return (
    // A press must not take the focus from the terminal, or the keyboard would go away.
    <div className="terminal-keys" role="group" aria-label="Keys" onMouseDown={(event) => event.preventDefault()}>
      {button("escape", "Escape", "Esc")}
      {button("tab", "Tab", "Tab")}
      <button
        type="button"
        aria-pressed={ctrl}
        disabled={disabled}
        onClick={() => {
          terminalSession.setCtrl(!ctrl);
          terminalSession.focus();
        }}
      >
        Ctrl
      </button>
      {keys.map(({ key, name, face }) => button(key, name, face))}
    </div>
  );
}
