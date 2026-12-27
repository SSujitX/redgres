import CopyCommand from "../../components/CopyCommand";
import { headingPlace } from "../docs/places";
import { articlePlace, extensionsArticle } from "../postgres/extensionText";

/** Installs the version that is here once more, with every helper that belongs to it. */
export const repair = "curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash -s -- --repair";

type MissingHelperProps = {
  /** What the page needs the helper for. */
  need?: "updates" | "extensions";
  onSelectArticle: (id: string, place?: string) => void;
};

/** What the helper does for the page, the command that adds it, and the way without it. */
export default function MissingHelper({ need = "updates", onSelectArticle }: MissingHelperProps) {
  const forExtensions = need === "extensions";
  return (
    <div className="care-missing">
      <p>
        {forExtensions
          ? "The helper installs extensions and turns them on and off in your databases."
          : "The helper installs updates, cleans up and restarts services."}{" "}
        Installing the same version of Redgres again adds it. Your data and settings stay.
      </p>
      <CopyCommand text={repair} label="Copy the command that adds the helper" />
      <p className="muted-copy">
        All of this also works{" "}
        <button
          type="button"
          className="doc-link"
          onClick={() =>
            forExtensions
              ? onSelectArticle(extensionsArticle, articlePlace("byHand"))
              : onSelectArticle("updates", headingPlace("The same with commands"))
          }
        >
          with commands on the server
        </button>
        .
      </p>
    </div>
  );
}
