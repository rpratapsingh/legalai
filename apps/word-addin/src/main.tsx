import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import { ApiError } from "@legalai/api-client";
import { Panel } from "./panel";
import "./styles.css";

const client = new QueryClient({
  defaultOptions: {
    queries: { retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2, refetchOnWindowFocus: false },
  },
});
void Office.onReady(() =>
  createRoot(document.getElementById("root")!).render(
    <QueryClientProvider client={client}>
      <Panel />
    </QueryClientProvider>,
  ),
);
