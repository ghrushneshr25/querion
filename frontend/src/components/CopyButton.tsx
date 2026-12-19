import { useState } from "react";
import { copyToClipboard } from "../format";

export default function CopyButton({
  value,
  label = "Copy",
  className = "button small",
}: {
  value: string;
  label?: string;
  className?: string;
}) {
  const [copied, setCopied] = useState(false);

  async function onCopy() {
    const ok = await copyToClipboard(value);
    if (!ok) return;
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1800);
  }

  return (
    <button
      type="button"
      className={className}
      onClick={() => void onCopy()}
      title={value}
    >
      {copied ? "Copied" : label}
    </button>
  );
}
