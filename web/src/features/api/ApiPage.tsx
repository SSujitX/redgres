import type { SectionId } from "../../nav";
import type { ApiView } from "./ApiFrame";
import KeysView from "./KeysView";
import Reference from "./Reference";

type ApiPageProps = {
  csrf: string;
  view: ApiView;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** Two views with an address each. */
export default function ApiPage({ csrf, view, onNavigate, onSelectArticle }: ApiPageProps) {
  return view === "api-keys" ? (
    <KeysView csrf={csrf} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
  ) : (
    <Reference onNavigate={onNavigate} />
  );
}
