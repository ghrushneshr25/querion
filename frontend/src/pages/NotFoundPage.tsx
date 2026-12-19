import { Link } from "react-router-dom";
import BrandArtwork from "../components/BrandArtwork";

export default function NotFoundPage() {
  return (
    <section className="page">
      <div className="empty-state empty-state-branded">
        <BrandArtwork />
        <p className="eyebrow">404</p>
        <h3>Page not found</h3>
        <p>The dashboard route does not exist.</p>
        <div className="row-actions">
          <Link className="button primary" to="/">
            Back to overview
          </Link>
          <Link className="button" to="/connections">
            Connections
          </Link>
        </div>
      </div>
    </section>
  );
}
