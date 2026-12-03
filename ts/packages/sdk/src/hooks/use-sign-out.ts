"use client";

import { useMutation } from "@tanstack/react-query";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { buildLogoutURL } from "../oidc";

/**
 * Clear auth cookies via the server-side /api/auth/signout route.
 * HttpOnly cookies cannot be cleared by client-side JS.
 */
async function clearAuthCookies(sharedSession: boolean) {
  try {
    await fetch(sharedSession ? "/api/auth/signout?handoff=oidc" : "/api/auth/signout", {
      method: "POST",
    });
  } catch {
    // Best-effort — user will still be redirected to login
  }
}

/**
 * Keys to preserve in localStorage during logout.
 * These are user preferences that should persist across sessions.
 */
const PRESERVE_KEYS = [
  "searchaf_org_id",
  "searchaf_org_slug",
  "searchaf_project_id",
  "searchaf_app_id",
  "searchaf-theme",
] as const;

/**
 * Clear localStorage while preserving user preferences.
 * On localhost we clear all auth-related storage except theme to avoid stale
 * dev context; on hosted environments we retain org/project preferences.
 */
function clearAuthLocalStorage() {
  const isLocalhost = typeof window !== "undefined" && window.location.hostname === "localhost";
  const keysToPreserve = isLocalhost ? ["searchaf-theme"] : PRESERVE_KEYS;

  // Save values for keys we want to preserve
  const preserved: Record<string, string | null> = {};
  for (const key of keysToPreserve) {
    preserved[key] = localStorage.getItem(key);
  }

  // Clear all localStorage
  localStorage.clear();

  // Restore preserved values
  for (const key of keysToPreserve) {
    const value = preserved[key];
    if (value != null) {
      localStorage.setItem(key, value);
    }
  }
}

/**
 * useSignOut Hook
 *
 * Handles user sign out:
 * 1. Use the dashboard route for backend session invalidation and cookie clearing.
 * 2. On a shared host, leave the session cookie for the provider to consume.
 * 3. Clears localStorage while preserving user preferences (org, project, theme)
 * 4. Redirects to OIDC provider logout (or /login if OIDC is not configured)
 */
export function useSignOut() {
  const router = useRouter();

  const mutation = useMutation({
    mutationFn: async () => {
      const logoutURL = await buildLogoutURL(`${window.location.origin}/login`);
      // Host-only cookies are shared across ports. Don't destroy the OP's
      // session before it can validate the logout destination and consume it.
      await clearAuthCookies(
        !!logoutURL && new URL(logoutURL).hostname === window.location.hostname
      );

      // Clear auth-related localStorage while preserving user preferences
      clearAuthLocalStorage();

      toast.success("Successfully signed out");

      // Redirect to the OIDC provider's logout endpoint to destroy the SSO session,
      // with a post_logout_redirect_uri back to the dashboard login page.
      // If OIDC is not configured, fall back to local /login redirect.
      if (logoutURL) {
        window.location.href = logoutURL;
      } else {
        router.push("/login");
      }
    },
  });

  return {
    signOut: mutation.mutate,
    isLoading: mutation.isPending,
    isPending: mutation.isPending,
  };
}
