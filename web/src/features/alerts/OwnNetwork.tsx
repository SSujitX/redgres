/** Beside an address that begins with http://. Without this Redgres does not go there. */
export default function OwnNetwork({ checked, submitting, onChange }: { checked: boolean; submitting: boolean; onChange: (checked: boolean) => void }) {
  return (
    <label className="care-agree">
      <input
        type="checkbox"
        checked={checked}
        aria-disabled={submitting || undefined}
        onChange={(event) => submitting || onChange(event.target.checked)}
      />
      It is in my own network, so it may go without encryption
    </label>
  );
}
