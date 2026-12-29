import { Component, useEffect, type ReactNode } from "react";
import { RouterProvider } from "react-router-dom";
import { Alert, Toast } from "@heroui/react";

import { AuthProvider, useAuth, useCan } from "./auth";
import { accountChanged, install } from "./extensions";
import { Start } from "./opening";
import { QueryProvider } from "./query";
import { router } from "./router";

// Catches render errors outside the router, which has pages/screen-error.tsx.
class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  render() {
    if (this.state.error) {
      return (
        <main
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
        </main>
      );
    }
    return this.props.children;
  }
}

function Extensions() {
  const { user } = useAuth();
  const can = useCan();
  useEffect(() => accountChanged(user, can), [user]);
  return null;
}

install((to) => router.navigate(to));

export function App() {
  return (
    <ErrorBoundary>
      {/* All of them in full, or a new message would cover the button of the one before. */}
      <Toast.Provider placement="bottom" isExpanded maxVisibleToasts={Infinity} />
      <QueryProvider>
        <Start>
          <AuthProvider>
            <Extensions />
            <RouterProvider router={router} />
          </AuthProvider>
        </Start>
      </QueryProvider>
    </ErrorBoundary>
  );
}
