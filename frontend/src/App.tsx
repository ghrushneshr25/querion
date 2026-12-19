import { Route, Routes } from "react-router-dom";
import Layout from "./components/Layout";
import ConnectionDetailPage from "./pages/ConnectionDetailPage";
import ConnectionEditorPage from "./pages/ConnectionEditorPage";
import ConnectionsPage from "./pages/ConnectionsPage";
import NotFoundPage from "./pages/NotFoundPage";
import StatusPage from "./pages/StatusPage";

export default function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<ConnectionsPage />} />
        <Route path="connections/new" element={<ConnectionEditorPage />} />
        <Route path="connections/:id" element={<ConnectionDetailPage />} />
        <Route path="connections/:id/edit" element={<ConnectionEditorPage />} />
        <Route path="status" element={<StatusPage />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
