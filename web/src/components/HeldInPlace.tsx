import { Component, type ReactNode } from "react";

type HeldInPlaceProps = {
  /** The id of what stays where it is on the screen. */
  id: string;
  children: ReactNode;
};

type Place = number | null;

/**
 * Something above a long list comes, goes or gets higher, and whoever is at a line of that list still sees it where it
 * was. Most browsers do this by themselves. Safari says that it does and often does not. A list that begins in view
 * moves, as everywhere. It is a class because React asks only a class right before the page changes, when the old place
 * can still be read.
 */
export default class HeldInPlace extends Component<HeldInPlaceProps> {
  private place(): Place {
    return document.getElementById(this.props.id)?.getBoundingClientRect().top ?? null;
  }

  getSnapshotBeforeUpdate(): Place {
    return this.place();
  }

  componentDidUpdate(_props: HeldInPlaceProps, _state: unknown, before: Place) {
    const now = this.place();
    if (before !== null && now !== null && before < 0 && Math.abs(now - before) >= 1) {
      window.scrollBy(0, now - before);
    }
  }

  render() {
    return this.props.children;
  }
}
