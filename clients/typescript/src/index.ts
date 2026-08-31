/** Generated-style contracts for the Pyra intelligence API. Wire schema: /v1. */
export const API_VERSION = "v1" as const;
export type Operation = "status" | "refresh" | "query" | "mutate";
export type Domain = "knowledge" | "analysis" | "coverage" | "security" | "workspace";
export type Authority = "accepted_canon" | "reference" | "inferred" | "generated" | "unverified";
export type Freshness = "fresh" | "current" | "stale" | "unknown" | "unavailable";
export type EvidenceKind = "exact" | "fuzzy" | "structural" | "measured" | "inferred" | "unverified";

export interface Evidence { id?: string; kind: EvidenceKind; authority: Authority; freshness: Freshness; repository?: string; path?: string; symbol?: string; revision?: string; start_line?: number; end_line?: number; quote?: string }
export interface Provenance { source?: string; provider?: string; model?: string; revision?: string; authority: Authority; freshness: Freshness; evidence?: Evidence[] }
export interface Page { cursor?: string; limit?: number }
export interface PageInfo { next_cursor?: string; limit?: number; returned: number; total?: number; has_more: boolean }
export interface Limits { max_results?: number; max_bytes?: number; max_depth?: number; timeout_ms?: number }
export interface Counts { files: number; symbols: number; pages: number; findings: number }
export interface StatusRequest { operation: "status"; detail?: boolean }
export interface StatusResult { operation: "status"; available: boolean; revision?: string; freshness: Freshness; counts: Counts; providers?: string[]; provenance: Provenance; warnings?: string[] }
export interface RefreshRequest { operation: "refresh"; root?: string; revision?: string; paths?: string[]; full?: boolean; limits?: Limits }
export interface RefreshResult { operation: "refresh"; revision?: string; updated: number; skipped: number; warnings?: string[]; provenance: Provenance }
export interface QueryRequest { operation: "query"; mode?: string; text?: string; targets?: string[]; page?: Page; limits?: Limits; [key: string]: unknown }
export interface QueryItem { id: string; title?: string; summary?: string; score?: number; path?: string; symbol?: string; authority: Authority; freshness: Freshness; evidence?: Evidence[]; [key: string]: unknown }
export interface QueryResult { operation: "query"; items?: QueryItem[]; page: PageInfo; provenance: Provenance; warnings?: string[]; [key: string]: unknown }
export interface DomainRequest { operation?: Operation; action?: string; mode?: string; text?: string; targets?: string[]; page?: Page; limits?: Limits; [key: string]: unknown }
export interface DomainResult extends QueryResult { domain?: Domain }
export interface APIErrorBody { code: string; message: string; operation?: Operation; details?: unknown }
export class PyraAPIError extends Error { readonly code: string; readonly operation?: Operation; readonly status: number; readonly details?: unknown; constructor(body: APIErrorBody, status: number) { super(body.message || body.code); this.name = "PyraAPIError"; this.code = body.code; this.operation = body.operation; this.status = status; this.details = body.details } }
export interface ClientOptions { baseUrl: string; token?: string; fetch?: typeof globalThis.fetch; headers?: Record<string, string> }

export class PyraClient {
  readonly baseUrl: string; readonly token?: string; private readonly requestFetch: typeof globalThis.fetch; private readonly extraHeaders: Record<string, string>;
  constructor(options: ClientOptions) { this.baseUrl = options.baseUrl.replace(/\/$/, ""); this.token = options.token; this.requestFetch = options.fetch ?? globalThis.fetch; this.extraHeaders = options.headers ?? {} }
  private async post<T>(route: string, body: unknown, signal?: AbortSignal): Promise<T> {
    let response: Response;
    try { response = await this.requestFetch(`${this.baseUrl}/v1/${route}`, { method: "POST", headers: { "content-type": "application/json", accept: "application/json", ...(this.token ? { authorization: `Bearer ${this.token}` } : {}), ...this.extraHeaders }, body: JSON.stringify(body), signal }) }
    catch (error) { if (error instanceof Error && error.name === "AbortError") throw error; throw new PyraAPIError({ code: "network_error", message: error instanceof Error ? error.message : "Network request failed" }, 0) }
    if (!response.ok) { let body: APIErrorBody; try { body = await response.json() } catch { body = { code: `http_${response.status}`, message: response.statusText || "Request failed" } } throw new PyraAPIError(body, response.status) }
    return await response.json() as T
  }
  status(request: Omit<StatusRequest, "operation"> = {}, signal?: AbortSignal) { return this.post<StatusResult>("status", { operation: "status", ...request }, signal) }
  refresh(request: Omit<RefreshRequest, "operation"> = {}, signal?: AbortSignal) { return this.post<RefreshResult>("refresh", { operation: "refresh", ...request }, signal) }
  query(request: Omit<QueryRequest, "operation">, signal?: AbortSignal) { return this.post<QueryResult>("query", { operation: "query", ...request }, signal) }
  domain(domain: Domain, request: DomainRequest = {}, signal?: AbortSignal) { return this.post<DomainResult>(domain, { operation: "query", ...request }, signal) }
  knowledge(request: DomainRequest = {}, signal?: AbortSignal) { return this.domain("knowledge", request, signal) }
  analysis(request: DomainRequest = {}, signal?: AbortSignal) { return this.domain("analysis", request, signal) }
  coverage(request: DomainRequest = {}, signal?: AbortSignal) { return this.domain("coverage", request, signal) }
  security(request: DomainRequest = {}, signal?: AbortSignal) { return this.domain("security", request, signal) }
  workspace(request: DomainRequest = {}, signal?: AbortSignal) { return this.domain("workspace", request, signal) }
}
