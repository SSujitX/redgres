import { Fragment } from "react";
import { displayText } from "../text/displayText";

/** Lets a long name wrap after `_`, `.`, `-` or `:` instead of in the middle of a word. */
export default function NameText({ value }: { value: string }) {
  return displayText(value)
    .split(/(?<=[_.:-])(?=[^_.:-])/)
    .map((part, index) => (
      <Fragment key={index}>
        {index > 0 ? <wbr /> : null}
        {part}
      </Fragment>
    ));
}
