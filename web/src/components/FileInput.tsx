import type { Ref } from "react";

type FileInputProps = {
  ref: Ref<HTMLInputElement>;
  label: string;
  onFile: (file: File) => void;
};

/**
 * Opens the chooser of the browser when a button of the page presses it. The button of the browser itself speaks
 * another language than the page and fits no other field, so it is never seen.
 */
export default function FileInput({ ref, label, onFile }: FileInputProps) {
  return (
    <input
      ref={ref}
      type="file"
      hidden
      aria-label={label}
      onChange={(event) => {
        const file = event.target.files?.[0];
        // The same file can be chosen again.
        event.target.value = "";
        if (file) {
          onFile(file);
        }
      }}
    />
  );
}
