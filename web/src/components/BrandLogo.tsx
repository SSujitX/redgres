type BrandLogoProps = {
  className?: string;
};

export default function BrandLogo({ className = "" }: BrandLogoProps) {
  return (
    <span className={`brand-logo ${className}`.trim()} aria-hidden="true">
      <img
        className="brand-logo-image brand-logo-light"
        src="/assets/redgres-logo-light.png"
        alt=""
      />
      <img
        className="brand-logo-image brand-logo-dark"
        src="/assets/redgres-logo-dark.png"
        alt=""
      />
    </span>
  );
}

/** The emblem alone, for the console itself. */
export function RedgresMark({ size = 20 }: { size?: number }) {
  return (
    <span className="redgres-mark" aria-hidden="true">
      <img className="brand-logo-light" src="/assets/redgres-favicon-light.png" alt="" width={size} height={size} />
      <img className="brand-logo-dark" src="/assets/redgres-favicon-dark.png" alt="" width={size} height={size} />
    </span>
  );
}
