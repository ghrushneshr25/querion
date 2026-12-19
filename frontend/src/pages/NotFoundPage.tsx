import { Link } from "react-router-dom";

export default function NotFoundPage() {
  return (
    <section className="page">
      <div className="empty-state">
        <p className="eyebrow">404</p>
        <h3>Page not found</h3>
        <p>The dashboard route does not exist.</p>
        <Link className="button primary" to="/">
          Back to connections
        </Link>
      </div>
    </section>
  );
}
