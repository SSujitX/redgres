import type { ReactNode } from "react";
import PageLink from "../../components/shell/PageLink";
import type { SectionId } from "../../nav";

export type ApiView = "api-keys" | "api-reference";

const views: { id: ApiView; label: string }[] = [
  { id: "api-keys", label: "Keys and connection" },
  { id: "api-reference", label: "Reference" },
];

type ApiFrameProps = {
  view: ApiView;
  action?: ReactNode;
  onNavigate: (id: SectionId) => void;
  children: ReactNode;
};

/** What both views share, at the same place: the title, one action, and the way to the other view. */
export default function ApiFrame({ view, action, onNavigate, children }: ApiFrameProps) {
  return (
    <article className="api-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>API and MCP</h1>
            <p>Let a script or an AI assistant work with this server. It gets its own key, with the rights you choose.</p>
          </div>
          {action}
        </div>
        <nav className="view-links" aria-label="API and MCP">
          {views.map((item) => (
            <PageLink key={item.id} id={item.id} className="view-link" current={item.id === view} onSelect={onNavigate}>
              {item.label}
            </PageLink>
          ))}
        </nav>
      </header>
      {children}
    </article>
  );
}
