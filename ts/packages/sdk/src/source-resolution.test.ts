import createClient from "openapi-fetch";
import { expect, it, vi } from "vitest";
import type { components, paths } from "./types";

const scope = { org_id: "org", instance_id: "instance" };

it("uses the shared preview route and preserves the resolved OneDrive IDs", async () => {
  const result = {
    data: [],
    selection: {
      name: "My OneDrive",
      config: { resource: "drive", drive_id: "own", folder_item_id: "root", publication: "text" },
    },
  };
  const fetcher = vi.fn(async (_request: Request) => Response.json(result));
  const client = createClient<paths>({ baseUrl: "https://platform.test/api/v1", fetch: fetcher });
  const body: components["schemas"]["SourceSelection"] = {
    service: "onedrive",
    publication: "text",
    include_threads: false,
    attachments: false,
    permission_ttl_seconds: 3600,
  };
  const response = await client.POST(
    "/organizations/{org_id}/cloud/instances/{instance_id}/provider-auths/{auth_id}/preview-source",
    { params: { path: { ...scope, auth_id: "connection" } }, body },
  );
  expect(response.data).toEqual(result);
  expect(response.data?.selection?.config.drive_id).toBe("own");
  const request = fetcher.mock.calls[0][0];
  expect(request.method).toBe("POST");
  expect(request.url).toBe("https://platform.test/api/v1/organizations/org/cloud/instances/instance/provider-auths/connection/preview-source");
  expect(await request.json()).toEqual(body);
});

it("creates a private Microsoft text source using the resolved IDs", async () => {
  const body: components["schemas"]["CreateConnectedSource"] = {
    name: "Reports",
    provider_auth_id: "connection",
    target_table: "knowledge",
    mode: "source",
    run_policy: "scheduled",
    schedule_interval_seconds: 3600,
    source_config: {
      resource: "drive",
      site_id: "site",
      drive_id: "drive",
      folder_item_id: "folder",
      include_threads: false,
      attachments: false,
      publication: "text",
      permission_ttl_seconds: 3600,
      permissions: { public: false, readers: ["user:alice"] },
    },
  };
  const fetcher = vi.fn(async (_request: Request) => Response.json({ id: "source" }, { status: 201 }));
  const client = createClient<paths>({ baseUrl: "https://platform.test/api/v1", fetch: fetcher });
  await client.POST("/organizations/{org_id}/cloud/instances/{instance_id}/import-jobs", {
    params: { path: scope },
    body,
  });
  const request = fetcher.mock.calls[0][0];
  expect(await request.json()).toEqual(body);
  expect(request.headers.has("Idempotency-Key")).toBe(false);
});

it("admits Microsoft in the generated installation provider contract", async () => {
  const fetcher = vi.fn(async (_request: Request) => Response.json({
    authorization_url: "https://platform.test/api/v1/source-oauth/microsoft_365/install/flow",
    flow_id: "a".repeat(64),
  }));
  const client = createClient<paths>({ baseUrl: "https://platform.test/api/v1", fetch: fetcher });
  await client.POST("/organizations/{org_id}/cloud/instances/{instance_id}/provider-auths/{provider}/install", {
    params: { path: { ...scope, provider: "microsoft_365" } },
    body: { services: ["onedrive"] },
  });
  const request = fetcher.mock.calls[0][0];
  expect(request.url).toContain("/provider-auths/microsoft_365/install");
  expect(await request.json()).toEqual({ services: ["onedrive"] });
});
