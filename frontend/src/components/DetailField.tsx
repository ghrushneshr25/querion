import type { ReactNode } from "react";

export default function DetailField({
  label,
  children,
  mono = false,
  wide = false,
}: {
  label: string;
  children?: ReactNode;
  mono?: boolean;
  wide?: boolean;
}) {
  const content =
    children === undefined || children === null || children === "" ? "—" : children;
  return (
    <div className={`detail-field${wide ? " wide" : ""}`}>
      <dt>{label}</dt>
      <dd className={mono ? "mono-text" : undefined}>{content}</dd>
    </div>
  );
}
