import { expect, it, vi } from "vitest";
import { client } from "./client";

it("sends publication chunks and their offset without JSON encoding", async () => {
  const fetch = vi.fn(async (request: Request) => {
    expect(request.url).toBe(
      "https://platform.example/api/v1/shared-searches/src/publications/op/upload"
    );
    expect(request.headers.get("Content-Type")).toBe("application/octet-stream");
    expect(request.headers.get("Upload-Offset")).toBe("8");
    expect(Array.from(new Uint8Array(await request.arrayBuffer()))).toEqual([0, 255, 128]);
    return Response.json({});
  });
  await client.PUT("/shared-searches/{source}/publications/{operation}/upload", {
    baseUrl: "https://platform.example/api/v1",
    params: { path: { source: "src", operation: "op" }, header: { "Upload-Offset": 8 } },
    body: new Uint8Array([7, 0, 255, 128, 4]).subarray(1, 4),
    fetch,
  });
  expect(fetch).toHaveBeenCalledOnce();
});

it("sends published queries as JSON to the data-plane server", async () => {
  const fetch = vi.fn(async (request: Request) => {
    expect(request.url).toBe("https://platform.example/cloud/v1/inst/db/v1/tables/docs/query");
    expect(request.headers.get("Content-Type")).toBe("application/json");
    expect(await request.json()).toEqual({ text: "hello" });
    return Response.json({});
  });
  await client.POST("/cloud/v1/{instance}/db/v1/tables/{table}/query", {
    baseUrl: "https://platform.example",
    params: { path: { instance: "inst", table: "docs" } },
    body: { text: "hello" },
    fetch,
  });
  expect(fetch).toHaveBeenCalledOnce();
});
