export type ProgressBarProps = {
  /** What it measures, for a screen reader. */
  label: string;
  value: number;
  of: number;
  /** The same in words, such as "4.1 of 7.8 GB". */
  text: string;
};

/** How far something is that can be counted. What nobody can count has only its time. */
export default function ProgressBar({ label, value, of, text }: ProgressBarProps) {
  const percent = of > 0 ? Math.min(100, (value / of) * 100) : 0;
  return (
    <span
      className="share-bar progress-bar"
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.floor(percent)}
      aria-valuetext={text}
    >
      <span style={{ width: `${percent}%` }} />
    </span>
  );
}
