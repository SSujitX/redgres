import type { SectionId } from "../../nav";

type StatsPageProps = {
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

export default function StatsPage(_props: StatsPageProps) {
  return (
    <article>
      <header className="page-header">
        <h1>Live stats</h1>
      </header>
    </article>
  );
}
