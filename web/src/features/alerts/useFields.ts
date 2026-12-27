import { useRef, useState } from "react";
import type { WayKind } from "../../api/alerts";
import { fieldText } from "./alertText";

/** What was entered in a dialog, and what the server says about each field of it. */
export function useFields(part: WayKind | "life") {
  const ref = useRef<HTMLDivElement>(null);
  const [entered, setEntered] = useState<Record<string, string>>({});
  const [problems, setProblems] = useState<Record<string, string>>({});

  /** Goes to the first field that is wrong. Answers false when none of them is here. */
  function show(fields: Record<string, string>): boolean {
    const wrong = [...(ref.current?.querySelectorAll<HTMLInputElement>("input[name]") ?? [])].filter(({ name }) => Object.hasOwn(fields, name));
    setProblems(Object.fromEntries(wrong.map(({ name }) => [name, fieldText(name, fields[name], part)])));
    wrong[0]?.focus();
    return wrong.length > 0;
  }

  function field(name: string, submitting: boolean) {
    return {
      name,
      value: entered[name] ?? "",
      problem: problems[name],
      readOnly: submitting,
      onChange: (value: string) => {
        setEntered((now) => ({ ...now, [name]: value }));
        setProblems((now) => ({ ...now, [name]: "" }));
      },
    };
  }

  function clear() {
    setEntered({});
    setProblems({});
  }

  return { ref, entered, field, show, clear };
}
