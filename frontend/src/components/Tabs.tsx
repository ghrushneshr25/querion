export interface TabItem {
  id: string;
  label: string;
  disabled?: boolean;
  badge?: string;
}

export default function Tabs({
  items,
  active,
  onChange,
  label = "Sections",
}: {
  items: TabItem[];
  active: string;
  onChange: (id: string) => void;
  label?: string;
}) {
  return (
    <div className="tabs" role="tablist" aria-label={label}>
      {items.map((item) => (
        <button
          key={item.id}
          type="button"
          role="tab"
          aria-selected={active === item.id}
          disabled={item.disabled}
          title={item.disabled ? "Reserved for a future release" : undefined}
          className={`tab${active === item.id ? " active" : ""}`}
          onClick={() => onChange(item.id)}
        >
          {item.label}
          {item.badge ? <span className="tab-badge">{item.badge}</span> : null}
        </button>
      ))}
    </div>
  );
}
