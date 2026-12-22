import { Fragment } from "react";
import { displayText } from "../text/displayText";

/** Lets a long URL wrap after its separators, and a long name in it like any other name. */
export default function UrlText({ value }: { value: string }) {
  return displayText(value)
    .split(/(?<=[@/?&:](?![/]))|(?<=[_.-])(?=[^_.-])/)
    .map((part, index) => (
      <Fragment key={index}>
        {index > 0 ? <wbr /> : null}
        {part}
      </Fragment>
    ));
}
