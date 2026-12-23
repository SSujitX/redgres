import { headingPlace } from "../docs/places";

type ByHandProps = {
  open: boolean;
  onSelectArticle: (id: string, place?: string) => void;
};

/** The way to change access on a server where Redgres does not do it. */
export default function ByHand({ open, onSelectArticle }: ByHandProps) {
  return (
    <button
      type="button"
      className="doc-link"
      onClick={() => onSelectArticle("postgres-connect", headingPlace(open ? "Close it by hand" : "Open it by hand"))}
    >
      How to {open ? "close" : "open"} it by hand
    </button>
  );
}
