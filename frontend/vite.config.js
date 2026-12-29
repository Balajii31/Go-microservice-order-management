import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// API base URLs come from VITE_* env vars (see .env.example).
// Defaults assume the Docker Compose ports on localhost.
export default defineConfig({
  plugins: [react()],
  server: { port: 5173 },
});
