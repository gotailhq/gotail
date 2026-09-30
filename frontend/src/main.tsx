import { Component, useEffect, type ReactNode } from "react";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { RouterProvider } from "react-router-dom";
import { Alert, Toast } from "@heroui/react";

import "./index.css";
import { AuthProvider, useAuth } from "./auth";
import { install, useSignInWatch } from "./extensions";
import { QueryProvider } from "./query";
import { router } from "./router";

// Catches render errors so a broken page shows a message instead of a blank
// screen. (HeroUI v3 needs no theme provider; the toast region is mounted here.)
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

// Extensions drains what the shell's scripts registered and installs the helpers
// they were promised. It re-runs when the account changes, because hasPerm
// depends on who is signed in.
function Extensions() {
  const { user } = useAuth();
  useSignInWatch();
  useEffect(() => {
    install({ user, navigate: (to) => router.navigate(to) });
  }, [user]);
  return null;
}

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
