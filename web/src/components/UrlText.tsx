import { Fragment } from "react";
import { displayText } from "../text/displayText";

/** Lets a long URL wrap after its separators instead of in the middle of a name. */
export default function UrlText({ value }: { value: string }) {
  return displayText(value)
    .split(/(?<=[@/?&:](?![/]))/)
    .map((part, index) => (
      <Fragment key={index}>
        {index > 0 ? <wbr /> : null}
        {part}
      </Fragment>
    ));
}
