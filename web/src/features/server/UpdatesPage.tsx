import type { SectionId } from "../../nav";

type UpdatesPageProps = {
  csrf: string;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

export default function UpdatesPage(_props: UpdatesPageProps) {
  return (
    <article>
      <header className="page-header">
        <h1>Updates and clean-up</h1>
      </header>
    </article>
  );
}
