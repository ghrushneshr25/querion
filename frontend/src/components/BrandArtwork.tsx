export default function BrandArtwork({ className = "" }: { className?: string }) {
  return (
    <div className={`brand-artwork ${className}`.trim()} aria-hidden="true">
      <img
        src="/logo-stacked.png"
        alt=""
        className="brand-artwork-stacked"
      />
      <img
        src="/logo-light.png"
        alt=""
        className="brand-artwork-horizontal"
      />
    </div>
  );
}
