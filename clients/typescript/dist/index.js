/** Generated-style contracts for the Pyra intelligence API. Wire schema: /v1. */
export const API_VERSION = "v1";
export class PyraAPIError extends Error {
    code;
    operation;
    status;
    details;
    constructor(body, status) { super(body.message || body.code); this.name = "PyraAPIError"; this.code = body.code; this.operation = body.operation; this.status = status; this.details = body.details; }
}
export class PyraClient {
    baseUrl;
    token;
    requestFetch;
    extraHeaders;
    constructor(options) { this.baseUrl = options.baseUrl.replace(/\/$/, ""); this.token = options.token; this.requestFetch = options.fetch ?? globalThis.fetch; this.extraHeaders = options.headers ?? {}; }
    async post(route, body, signal) {
        let response;
        try {
            response = await this.requestFetch(`${this.baseUrl}/v1/${route}`, { method: "POST", headers: { "content-type": "application/json", accept: "application/json", ...(this.token ? { authorization: `Bearer ${this.token}` } : {}), ...this.extraHeaders }, body: JSON.stringify(body), signal });
        }
        catch (error) {
            if (error instanceof Error && error.name === "AbortError")
                throw error;
            throw new PyraAPIError({ code: "network_error", message: error instanceof Error ? error.message : "Network request failed" }, 0);
        }
        if (!response.ok) {
            let body;
            try {
                body = await response.json();
            }
            catch {
                body = { code: `http_${response.status}`, message: response.statusText || "Request failed" };
            }
            throw new PyraAPIError(body, response.status);
        }
        return await response.json();
    }
    status(request = {}, signal) { return this.post("status", { operation: "status", ...request }, signal); }
    refresh(request = {}, signal) { return this.post("refresh", { operation: "refresh", ...request }, signal); }
    query(request, signal) { return this.post("query", { operation: "query", ...request }, signal); }
    domain(domain, request = {}, signal) { return this.post(domain, { operation: "query", ...request }, signal); }
    knowledge(request = {}, signal) { return this.domain("knowledge", request, signal); }
    analysis(request = {}, signal) { return this.domain("analysis", request, signal); }
    coverage(request = {}, signal) { return this.domain("coverage", request, signal); }
    security(request = {}, signal) { return this.domain("security", request, signal); }
    workspace(request = {}, signal) { return this.domain("workspace", request, signal); }
}
