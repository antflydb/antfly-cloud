import { afterEach, describe, expect, it, vi } from "vitest";
import { buildLogoutURL, resetOIDCConfigCache } from "../../oidc";

afterEach(() => {
  resetOIDCConfigCache();
  vi.unstubAllGlobals();
});

describe("buildLogoutURL", () => {
  it.each(["dashboard-custom", "searchaf-dashboard"])(
    "identifies the configured client %s and keeps the exact logout destination",
    async (clientId) => {
      vi.stubGlobal(
        "fetch",
        vi.fn().mockResolvedValue(
          new Response(
            JSON.stringify({ oidcIssuerUrl: "https://auth.example/", oidcClientId: clientId })
          )
        )
      );
      const target = "https://platform.example/login?source=logout";
      const result = await buildLogoutURL(target);
      expect(result).not.toBeNull();
      const url = new URL(result!);
      expect(url.origin).toBe("https://auth.example");
      expect(url.pathname).toBe("/logout");
      expect(url.searchParams.get("client_id")).toBe(clientId);
      expect(url.searchParams.get("post_logout_redirect_uri")).toBe(target);
    }
  );

  it("omits provider navigation when OIDC is not configured", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response("{}")));
    expect(await buildLogoutURL("https://platform.example/login")).toBeNull();
  });
});
