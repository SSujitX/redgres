import { useEffect, type ReactNode, type RefObject } from "react";
import BrandLogo, { RedgresMark } from "../../components/BrandLogo";
import { EngineMark } from "../../components/icons";
import ThemeToggle from "../../components/ThemeToggle";

type AuthFrameProps = {
  heading: string;
  headingRef?: RefObject<HTMLHeadingElement | null>;
  sentence: string;
  /** One of the pages that follow each other in place. Their headings stand at one height, whatever comes below. */
  steady?: boolean;
  children: ReactNode;
};

/** The page before the console: one heading, one sentence, what to fill in, and the drawing beside it. */
export default function AuthFrame({ heading, headingRef, sentence, steady = false, children }: AuthFrameProps) {
  useEffect(() => {
    document.title = `${heading} — Redgres`;
  }, [heading]);
  useEffect(() => {
    // The page before it may have been scrolled.
    window.scrollTo(0, 0);
  }, []);

  return (
    <div className="login-page">
      <main className="login-main">
        <header className="login-header">
          <a className="brand-logo-login-link" href="/" aria-label="Redgres home">
            <BrandLogo className="brand-logo-login" />
          </a>
          <ThemeToggle />
        </header>
        <section className={steady ? "login-panel login-panel-steady" : "login-panel"} aria-labelledby="login-heading">
          <h1 className="visually-hidden">Redgres</h1>
          <h2 id="login-heading" ref={headingRef} className="login-panel-heading" tabIndex={headingRef ? -1 : undefined}>
            {heading}
          </h2>
          <p className="muted-copy">{sentence}</p>
          {children}
        </section>
      </main>
      <LoginArt />
    </div>
  );
}

/** The Redgres mark drawn large: one hub, wired to the two engines it looks after. */
function LoginArt() {
  return (
    <aside className="login-art" aria-hidden="true">
      <div className="login-art-map">
        <svg viewBox="0 0 520 440" className="login-art-lines">
          <path pathLength={1} d="M150 220C250 220 230 92 346 92" />
          <path pathLength={1} d="M150 220C250 220 230 348 346 348" />
        </svg>
        <span className="login-art-hub">
          <RedgresMark size={72} />
        </span>
        <span className="login-art-node login-art-postgres">
          <EngineMark service="postgres" size={44} />
          <span>PostgreSQL</span>
        </span>
        <span className="login-art-node login-art-redis">
          <EngineMark service="redis" size={40} />
          <span>Redis</span>
        </span>
      </div>
    </aside>
  );
}
