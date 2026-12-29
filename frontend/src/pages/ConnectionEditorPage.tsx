import { Link, useParams, useSearchParams } from "react-router-dom";
import { useAuth } from "../auth/AuthContext";
import ConnectionForm from "../components/ConnectionForm";
import { ForbiddenState } from "../components/States";
import { useApp } from "../context";

export default function ConnectionEditorPage() {
  const { id } = useParams();
  const [searchParams] = useSearchParams();
  const { entries } = useApp();
  const { can, canEditConnection } = useAuth();
  const existing = id ? entries.find((entry) => entry.profile.id === id) : undefined;
  const cloneId = !id ? searchParams.get("clone") : null;
  const cloneFrom = cloneId
    ? entries.find((entry) => entry.profile.id === cloneId)
    : undefined;

  if (id && !existing) {
    return (
      <section className="page">
        <div className="empty-state">
          <h3>Connection not found</h3>
          <p>
            The profile may have been removed, or your account may not have access to
            it.
          </p>
          <Link className="button" to="/connections">
            Back to connections
          </Link>
        </div>
      </section>
    );
  }

  if (cloneId && !cloneFrom) {
    return (
      <section className="page">
        <div className="empty-state">
          <h3>Connection to clone not found</h3>
          <p>
            The source profile may have been removed, or your account may not have
            access to it.
          </p>
          <Link className="button" to="/connections">
            Back to connections
          </Link>
        </div>
      </section>
    );
  }

  if (!existing && !can("connection.manage")) {
    return (
      <section className="page">
        <ForbiddenState
          title="Creating connections is restricted"
          message="Creating a new connection requires the connection.manage scope."
        >
          <Link className="button" to="/connections">
            Back to connections
          </Link>
        </ForbiddenState>
      </section>
    );
  }

  if (existing && !canEditConnection(existing.profile.id!)) {
    return (
      <section className="page">
        <ForbiddenState
          title="Editing this connection is restricted"
          message="Editing a connection requires full connection access or an administrator role."
        >
          <Link className="button" to={`/connections/${existing.profile.id}`}>
            Back to connection
          </Link>
        </ForbiddenState>
      </section>
    );
  }

  if (cloneFrom && !canEditConnection(cloneFrom.profile.id!)) {
    return (
      <section className="page">
        <ForbiddenState
          title="Cloning this connection is restricted"
          message="Cloning a connection requires full access to the source connection and permission to create connections."
        >
          <Link className="button" to={`/connections/${cloneFrom.profile.id}`}>
            Back to connection
          </Link>
        </ForbiddenState>
      </section>
    );
  }

  return (
    <section className="page">
      <div className="page-intro">
        <div>
          <p className="eyebrow">
            {existing ? "Update profile" : cloneFrom ? "Clone profile" : "Create profile"}
          </p>
          <h2>
            {existing
              ? existing.profile.name
              : cloneFrom
                ? `Clone ${cloneFrom.profile.name}`
                : "New connection"}
          </h2>
        </div>
        <Link
          className="button"
          to={
            existing
              ? `/connections/${existing.profile.id}`
              : cloneFrom
                ? `/connections/${cloneFrom.profile.id}`
                : "/connections"
          }
        >
          Cancel
        </Link>
      </div>
      <ConnectionForm existing={existing} cloneFrom={cloneFrom} />
    </section>
  );
}
