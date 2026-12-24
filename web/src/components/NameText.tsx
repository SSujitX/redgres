import { Fragment } from "react";
import { displayText } from "../text/displayText";
import { splitAfter } from "../text/splitAfter";

/** Lets a long name wrap after `_`, `.`, `-` or `:` instead of in the middle of a word. */
export default function NameText({ value }: { value: string }) {
  return splitAfter(displayText(value), /[_.:-](?![_.:-])/g).map((part, index) => (
    <Fragment key={index}>
      {index > 0 ? <wbr /> : null}
      {part}
    </Fragment>
  ));
}
