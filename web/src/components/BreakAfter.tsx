import { Fragment } from "react";

/** A path or an address that goes to the next line only after a slash or a colon, when it must. */
export default function BreakAfter({ mark, text }: { mark: string; text: string }) {
  return text.split(mark).map((part, index) => (
    <Fragment key={index}>
      {index > 0 ? (
        <>
          {mark}
          <wbr />
        </>
      ) : null}
      {part}
    </Fragment>
  ));
}
