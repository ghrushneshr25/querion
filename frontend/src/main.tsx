import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import App from "./App";
import { AppProvider } from "./context";
import "./styles.css";

const stored = window.localStorage.getItem("querion-theme");
document.documentElement.dataset.theme =
  stored === "light" || stored === "dark" ? stored : "dark";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <AppProvider>
        <App />
      </AppProvider>
    </BrowserRouter>
  </StrictMode>,
);
