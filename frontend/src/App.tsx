import { Route, Routes } from "react-router-dom";
import { RequireAuth, RequireCapability } from "./auth/RequireAuth";
import Layout from "./components/Layout";
import AccessControlPage from "./pages/AccessControlPage";
import ActivityPage from "./pages/ActivityPage";
import AWSProfilesPage from "./pages/AWSProfilesPage";
import ConnectionDetailPage from "./pages/ConnectionDetailPage";
import ConnectionEditorPage from "./pages/ConnectionEditorPage";
import ConnectionsPage from "./pages/ConnectionsPage";
import ExecutionDetailPage from "./pages/ExecutionDetailPage";
import LoginPage from "./pages/LoginPage";
import MCPCredentialsPage from "./pages/MCPCredentialsPage";
import NotFoundPage from "./pages/NotFoundPage";
import OverviewPage from "./pages/OverviewPage";
import QueryHistoryPage from "./pages/QueryHistoryPage";
import RequestDetailPage from "./pages/RequestDetailPage";
import RolesPage from "./pages/RolesPage";
import SettingsPage from "./pages/SettingsPage";
import StatusPage from "./pages/StatusPage";

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<RequireAuth />}>
        <Route element={<Layout />}>
          <Route index element={<OverviewPage />} />
          <Route path="connections" element={<ConnectionsPage />} />
          <Route path="connections/new" element={<ConnectionEditorPage />} />
          <Route path="connections/:id" element={<ConnectionDetailPage />} />
          <Route path="connections/:id/edit" element={<ConnectionEditorPage />} />
          <Route path="aws-profiles" element={<AWSProfilesPage />} />
          <Route path="activity" element={<ActivityPage />} />
          <Route path="activity/requests/:id" element={<RequestDetailPage />} />
          <Route path="activity/executions/:id" element={<ExecutionDetailPage />} />
          <Route path="query-history" element={<QueryHistoryPage />} />
          <Route path="account" element={<MCPCredentialsPage />} />
          <Route path="roles" element={<RolesPage />} />
          <Route
            path="access-control"
            element={
              <RequireCapability capability="access.manage">
                <AccessControlPage />
              </RequireCapability>
            }
          />
          <Route path="settings" element={<SettingsPage />} />
          <Route path="status" element={<StatusPage />} />
          <Route path="*" element={<NotFoundPage />} />
        </Route>
      </Route>
    </Routes>
  );
}
