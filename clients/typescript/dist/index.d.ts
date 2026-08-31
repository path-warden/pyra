/** Generated-style contracts for the Pyra intelligence API. Wire schema: /v1. */
export declare const API_VERSION: "v1";
export type Operation = "status" | "refresh" | "query" | "mutate";
export type Domain = "knowledge" | "analysis" | "coverage" | "security" | "workspace";
export type Authority = "accepted_canon" | "reference" | "inferred" | "generated" | "unverified";
export type Freshness = "fresh" | "current" | "stale" | "unknown" | "unavailable";
export type EvidenceKind = "exact" | "fuzzy" | "structural" | "measured" | "inferred" | "unverified";
export interface Evidence {
    id?: string;
    kind: EvidenceKind;
    authority: Authority;
    freshness: Freshness;
    repository?: string;
    path?: string;
    symbol?: string;
    revision?: string;
    start_line?: number;
    end_line?: number;
    quote?: string;
}
export interface Provenance {
    source?: string;
    provider?: string;
    model?: string;
    revision?: string;
    authority: Authority;
    freshness: Freshness;
    evidence?: Evidence[];
}
export interface Page {
    cursor?: string;
    limit?: number;
}
export interface PageInfo {
    next_cursor?: string;
    limit?: number;
    returned: number;
    total?: number;
    has_more: boolean;
}
export interface Limits {
    max_results?: number;
    max_bytes?: number;
    max_depth?: number;
    timeout_ms?: number;
}
export interface Counts {
    files: number;
    symbols: number;
    pages: number;
    findings: number;
}
export interface StatusRequest {
    operation: "status";
    detail?: boolean;
}
export interface StatusResult {
    operation: "status";
    available: boolean;
    revision?: string;
    freshness: Freshness;
    counts: Counts;
    providers?: string[];
    provenance: Provenance;
    warnings?: string[];
}
export interface RefreshRequest {
    operation: "refresh";
    root?: string;
    revision?: string;
    paths?: string[];
    full?: boolean;
    limits?: Limits;
}
export interface RefreshResult {
    operation: "refresh";
    revision?: string;
    updated: number;
    skipped: number;
    warnings?: string[];
    provenance: Provenance;
}
export interface QueryRequest {
    operation: "query";
    mode?: string;
    text?: string;
    targets?: string[];
    page?: Page;
    limits?: Limits;
    [key: string]: unknown;
}
export interface QueryItem {
    id: string;
    title?: string;
    summary?: string;
    score?: number;
    path?: string;
    symbol?: string;
    authority: Authority;
    freshness: Freshness;
    evidence?: Evidence[];
    [key: string]: unknown;
}
export interface QueryResult {
    operation: "query";
    items?: QueryItem[];
    page: PageInfo;
    provenance: Provenance;
    warnings?: string[];
    [key: string]: unknown;
}
export interface DomainRequest {
    operation?: Operation;
    action?: string;
    mode?: string;
    text?: string;
    targets?: string[];
    page?: Page;
    limits?: Limits;
    [key: string]: unknown;
}
export interface DomainResult extends QueryResult {
    domain?: Domain;
}
export interface APIErrorBody {
    code: string;
    message: string;
    operation?: Operation;
    details?: unknown;
}
export declare class PyraAPIError extends Error {
    readonly code: string;
    readonly operation?: Operation;
    readonly status: number;
    readonly details?: unknown;
    constructor(body: APIErrorBody, status: number);
}
export interface ClientOptions {
    baseUrl: string;
    token?: string;
    fetch?: typeof globalThis.fetch;
    headers?: Record<string, string>;
}
export declare class PyraClient {
    readonly baseUrl: string;
    readonly token?: string;
    private readonly requestFetch;
    private readonly extraHeaders;
    constructor(options: ClientOptions);
    private post;
    status(request?: Omit<StatusRequest, "operation">, signal?: AbortSignal): Promise<StatusResult>;
    refresh(request?: Omit<RefreshRequest, "operation">, signal?: AbortSignal): Promise<RefreshResult>;
    query(request: Omit<QueryRequest, "operation">, signal?: AbortSignal): Promise<QueryResult>;
    domain(domain: Domain, request?: DomainRequest, signal?: AbortSignal): Promise<DomainResult>;
    knowledge(request?: DomainRequest, signal?: AbortSignal): Promise<DomainResult>;
    analysis(request?: DomainRequest, signal?: AbortSignal): Promise<DomainResult>;
    coverage(request?: DomainRequest, signal?: AbortSignal): Promise<DomainResult>;
    security(request?: DomainRequest, signal?: AbortSignal): Promise<DomainResult>;
    workspace(request?: DomainRequest, signal?: AbortSignal): Promise<DomainResult>;
}
