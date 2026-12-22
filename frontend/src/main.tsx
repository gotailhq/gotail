import { Component, useEffect, type ReactNode } from "react";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { RouterProvider } from "react-router-dom";
import { Alert, Toast } from "@heroui/react";

import "./index.css";
import { AuthProvider, useAuth } from "./auth";
import { accountChanged, install } from "./extensions";
import { QueryProvider } from "./query";
import { router } from "./router";

// Catches render errors outside the router. The router shows its own error screen.
class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  render() {
    if (this.state.error) {
      return (
        <div
          className="flex min-h-screen items-center justify-center p-6"
          style={{ backgroundColor: "var(--background-secondary)" }}
        >
          <Alert status="danger" className="max-w-md">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>Something went wrong</Alert.Title>
              <Alert.Description>{this.state.error.message} — reload the page to continue.</Alert.Description>
            </Alert.Content>
          </Alert>
        </div>
      );
    }
    return this.props.children;
  }
}

function Extensions() {
  const { user } = useAuth();
  useEffect(() => accountChanged(user), [user]);
  return null;
}

install((to) => router.navigate(to));

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ErrorBoundary>
      <Toast.Provider placement="bottom" />
      <QueryProvider>
        <AuthProvider>
          <Extensions />
          <RouterProvider router={router} />
        </AuthProvider>
      </QueryProvider>
    </ErrorBoundary>
  </StrictMode>
);
