import createClient from "openapi-fetch";
import { describe, expect, it, vi } from "vitest";
import type { components, operations, paths } from "./types";

type SelectionRequest = operations["resolveMicrosoftSource"]["requestBody"]["content"]["application/json"];

// Contract checks belong to compilation as well as the HTTP fixture below.
function checkSelectionTypes() {
  const own: SelectionRequest = { own_onedrive: true };
  const folder: SelectionRequest = { url: "https://contoso.sharepoint.com/sites/team" };
  // @ts-expect-error A selection mode is required.
  const empty: SelectionRequest = {};
  // @ts-expect-error A URL and OneDrive quick start are mutually exclusive.
  const ambiguous: SelectionRequest = { url: "https://contoso.sharepoint.com/sites/team", own_onedrive: true };
  return [own, folder, empty, ambiguous];
}
void checkSelectionTypes;

describe("Microsoft source resolution generated contract", () => {
  it("posts the selected mode to the scoped endpoint and preserves pinned IDs", async () => {
    const result: components["schemas"]["MicrosoftSourceResolution"] = {
      name: "My OneDrive",
      config: { resource: "drive", drive_id: "own", folder_item_id: "root" },
    };
    const fetcher = vi.fn(async (_request: Request) => new Response(JSON.stringify(result), {
      headers: { "Content-Type": "application/json" },
    }));
    const client = createClient<paths>({ baseUrl: "https://platform.test/api/v1", fetch: fetcher });
    const response = await client.POST(
      "/organizations/{org_id}/cloud/instances/{instance_id}/provider-auths/{auth_id}/resolve-microsoft-source",
      { params: { path: { org_id: "org", instance_id: "instance", auth_id: "connection" } }, body: { own_onedrive: true } }
    );
    expect(response.data).toEqual(result);
    const request = fetcher.mock.calls[0][0];
    expect(request.method).toBe("POST");
    expect(request.url).toBe("https://platform.test/api/v1/organizations/org/cloud/instances/instance/provider-auths/connection/resolve-microsoft-source");
    expect(await request.json()).toEqual({ own_onedrive: true });
  });
});

it("creates an hourly Microsoft text source using generated pinned-ID fields", async () => {
  const body: components["schemas"]["CreateConnectedSource"] = {
    name: "Reports", provider_auth_id: "connection", target_table: "knowledge", mode: "source",
    run_policy: "scheduled", schedule_interval_seconds: 3600,
    source_config: { resource: "drive", site_id: "site", drive_id: "drive", folder_item_id: "folder", source_url: "https://contoso.sharepoint.com/sites/team/Reports", publication: "text", include_threads: false, attachments: false, permission_ttl_seconds: 3600, permissions: { public: false, readers: ["user:alice"] } },
  };
  const fetcher = vi.fn(async (_request: Request) => new Response(JSON.stringify({id:"source"}), {status:201, headers:{"Content-Type":"application/json"}}));
  const client=createClient<paths>({baseUrl:"https://platform.test/api/v1",fetch:fetcher});
  await client.POST("/organizations/{org_id}/cloud/instances/{instance_id}/import-jobs",{params:{path:{org_id:"org",instance_id:"instance"},header:{"Idempotency-Key":"631cd87b-035c-4e05-ae2e-421eae4c0f96"}},body});
  const request=fetcher.mock.calls[0][0];
  expect(await request.json()).toEqual(body);
  expect(request.headers.get("Idempotency-Key")).toBe("631cd87b-035c-4e05-ae2e-421eae4c0f96");
  expect(request.url).toBe("https://platform.test/api/v1/organizations/org/cloud/instances/instance/import-jobs");
});

it("admits Microsoft in the generated installation provider contract",async()=>{
 const fetcher=vi.fn(async(_request:Request)=>new Response(JSON.stringify({authorization_url:"https://platform.test/api/v1/source-oauth/microsoft_365/install/flow",flow_id:"a".repeat(64)}),{headers:{"Content-Type":"application/json"}}));
 const client=createClient<paths>({baseUrl:"https://platform.test/api/v1",fetch:fetcher});
 await client.POST("/organizations/{org_id}/cloud/instances/{instance_id}/provider-auths/{provider}/install",{params:{path:{org_id:"org",instance_id:"instance",provider:"microsoft_365"}},body:{services:["onedrive"],auth_id:""}});
 expect(fetcher.mock.calls[0][0].url).toContain("/provider-auths/microsoft_365/install");
 expect(await fetcher.mock.calls[0][0].json()).toEqual({services:["onedrive"],auth_id:""});
});
