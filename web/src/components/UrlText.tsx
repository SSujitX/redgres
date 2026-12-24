import { Fragment } from "react";
import { displayText } from "../text/displayText";
import { splitAfter } from "../text/splitAfter";

/** Lets a long URL wrap after its separators, and a long name in it like any other name. An IPv4 address stays whole. */
export default function UrlText({ value }: { value: string }) {
  return splitAfter(displayText(value), /[@/?&:](?!\/)|[_-](?![_.-])|\.(?![\d_.-])/g).map((part, index) => (
    <Fragment key={index}>
      {index > 0 ? <wbr /> : null}
      {part}
    </Fragment>
  ));
}
