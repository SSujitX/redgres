import { Fragment } from "react";
import { displayText } from "../text/displayText";
import { splitAfter } from "../text/splitAfter";
import NameText from "./NameText";

const ipv4 = /^\d+(\.\d+){3}(\/\d+)?$/;

/**
 * An IP address or a network. An IPv4 one stays in one piece with its mask, and an IPv6
 * one goes to the next line only after a colon. Anything else, such as a host name,
 * breaks like other names.
 */
export default function AddressText({ value }: { value: string }) {
  const text = displayText(value);
  if (!text.includes(":") && !ipv4.test(text)) {
    return <NameText value={value} />;
  }
  return (
    <span className="address">
      {splitAfter(text, /:+/g).map((part, index) => (
        <Fragment key={index}>
          {index > 0 ? <wbr /> : null}
          {part}
        </Fragment>
      ))}
    </span>
  );
}
