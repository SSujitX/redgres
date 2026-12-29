import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import App from "./App";
import { followKeyboard } from "./keyboardRoom";
import "./styles/globals.css";

const root = document.getElementById("root");
if (!root) {
  throw new Error("root element is missing");
}

followKeyboard();

createRoot(root).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
