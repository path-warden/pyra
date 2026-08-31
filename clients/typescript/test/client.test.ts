import test from "node:test";
import assert from "node:assert/strict";
import { PyraAPIError, PyraClient, API_VERSION } from "../src/index.ts";

test("status sends versioned authenticated request", async () => {
  let seen: RequestInit | undefined;
  const client = new PyraClient({ baseUrl: "http://localhost:7331/", token: "secret", fetch: async (_input, init) => { seen = init; return new Response(JSON.stringify({ operation: "status", available: true, freshness: "current", counts: { files: 0, symbols: 0, pages: 0, findings: 0 }, provenance: { authority: "inferred", freshness: "current" } }), { status: 200 }); } });
  const result = await client.status();
  assert.equal(API_VERSION, "v1"); assert.equal(result.available, true); assert.equal(seen?.headers && (seen.headers as Record<string, string>).authorization, "Bearer secret");
});

test("structured server errors become typed errors", async () => {
  const client = new PyraClient({ baseUrl: "http://localhost", fetch: async () => new Response(JSON.stringify({ code: "invalid_request", message: "bad", operation: "query" }), { status: 400 }) });
  await assert.rejects(() => client.query({ text: "x" }), (error: unknown) => error instanceof PyraAPIError && error.code === "invalid_request" && error.status === 400);
});

test("abort signal is passed without retry", async () => {
  const controller = new AbortController(); controller.abort(); let calls = 0;
  const client = new PyraClient({ baseUrl: "http://localhost", fetch: async (_input, init) => { calls++; init?.signal?.throwIfAborted(); return new Response("{}", { status: 200 }); } });
  await assert.rejects(() => client.query({ text: "x" }, controller.signal), { name: "AbortError" }); assert.equal(calls, 1);
});
