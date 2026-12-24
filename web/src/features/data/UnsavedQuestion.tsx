import Dialog from "../../components/Dialog";
import { useUnsavedGuard } from "../../components/leaveGuard";
import { countOf } from "../../text/formatCount";

/** Asks before changes that nobody saved are lost. */
export default function UnsavedQuestion({ count, onDiscard }: { count: number; onDiscard: () => void }) {
  const { question, stay, leave } = useUnsavedGuard(
    count > 0 ? `${countOf(count, "change")} ${count === 1 ? "is" : "are"} not saved yet and would be lost.` : "",
    onDiscard,
  );
  return question ? (
    <Dialog
      question
      title="Leave without saving?"
      intro={question}
      cancelLabel="Stay"
      confirmLabel="Discard and leave"
      danger
      submitting={false}
      onCancel={stay}
      onConfirm={leave}
    />
  ) : null;
}
