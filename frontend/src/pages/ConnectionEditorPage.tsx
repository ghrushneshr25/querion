import { Link, useParams } from "react-router-dom";
import ConnectionForm from "../components/ConnectionForm";
import { useApp } from "../context";

export default function ConnectionEditorPage() {
  const { id } = useParams();
  const { entries } = useApp();
  const existing = id ? entries.find((entry) => entry.profile.id === id) : undefined;

  if (id && !existing) {
    return (
      <section className="page">
        <div className="empty-state">
          <h3>Connection not found</h3>
          <p>The profile may have been removed in another client.</p>
          <Link className="button" to="/">
            Back to connections
          </Link>
        </div>
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <p className="eyebrow">{existing ? "Update profile" : "Create profile"}</p>
          <h2>{existing ? existing.profile.name : "New connection"}</h2>
        </div>
        <Link className="button" to={existing ? `/connections/${existing.profile.id}` : "/"}>
          Cancel
        </Link>
      </div>
      <ConnectionForm existing={existing} />
    </section>
  );
}
