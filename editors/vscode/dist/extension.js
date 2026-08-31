import * as vscode from "vscode";
import { execFile } from "node:child_process";
import { PyraClient } from "@pyra/intelligence-client";
let client;
let diagnostics;
let serverProcess;
let requestController;
let status;
function configuredClient() {
    const config = vscode.workspace.getConfiguration("pyra");
    const next = new PyraClient({ baseUrl: config.get("serverUrl", "http://127.0.0.1:7331"), token: config.get("token") || undefined });
    client = next;
    return next;
}
class StatusItem extends vscode.TreeItem {
    constructor(label, description) { super(label); this.description = description; this.contextValue = "pyraStatus"; }
}
class StatusProvider {
    changed = new vscode.EventEmitter();
    onDidChangeTreeData = this.changed.event;
    refresh() { this.changed.fire(); }
    getTreeItem(element) { return element; }
    getChildren() {
        if (!status)
            return [new StatusItem("Not connected", "Run Pyra: Connect")];
        return [new StatusItem(status.available ? "Connected" : "Unavailable", status.freshness), new StatusItem("Revision", status.revision || "unknown"), new StatusItem("Files / symbols", `${status.counts.files} / ${status.counts.symbols}`), new StatusItem("Pages / findings", `${status.counts.pages} / ${status.counts.findings}`)];
    }
}
async function connect(provider) {
    try {
        status = await configuredClient().status({}, requestController?.signal);
        provider.refresh();
        vscode.window.showInformationMessage(`Pyra ${status.available ? "connected" : "unavailable"} (${status.freshness})`);
    }
    catch (error) {
        status = undefined;
        provider.refresh();
        vscode.window.showErrorMessage(error instanceof Error ? error.message : "Unable to connect to Pyra");
    }
}
function startServer() {
    if (serverProcess && !serverProcess.killed) {
        vscode.window.showInformationMessage("Pyra server is already running");
        return;
    }
    const command = vscode.workspace.getConfiguration("pyra").get("startCommand", "pyra serve --http").trim();
    const [file, ...args] = command.split(/\s+/);
    if (!file)
        return;
    serverProcess = execFile(file, args, { cwd: vscode.workspace.workspaceFolders?.[0]?.uri.fsPath, windowsHide: true });
    serverProcess.on("error", error => vscode.window.showErrorMessage(`Pyra server failed to start: ${error.message}`));
    vscode.window.showInformationMessage("Pyra server start requested");
}
async function search() {
    if (!client)
        configuredClient();
    const text = await vscode.window.showInputBox({ prompt: "Search repository intelligence", placeHolder: "symbol, path, or text" });
    if (!text || !client)
        return;
    requestController?.abort();
    requestController = new AbortController();
    try {
        const result = await client.query({ mode: "hybrid", text }, requestController.signal);
        const picked = await vscode.window.showQuickPick((result.items || []).map((item) => ({ label: item.title || item.path || item.id, description: `${item.path || ""} ${item.freshness} ${item.authority}`, detail: item.summary, item })), { placeHolder: "Select evidence to open" });
        if (picked?.item.path && vscode.workspace.workspaceFolders?.[0]) {
            const uri = vscode.Uri.file(vscode.Uri.joinPath(vscode.workspace.workspaceFolders[0].uri, picked.item.path).fsPath);
            const line = Math.max(0, (picked.item.evidence?.[0]?.start_line || 1) - 1);
            const editor = await vscode.window.showTextDocument(uri);
            const position = new vscode.Position(line, 0);
            editor.selection = new vscode.Selection(position, position);
            editor.revealRange(new vscode.Range(position, position));
        }
    }
    catch (error) {
        if (error instanceof Error && error.name === "AbortError")
            return;
        vscode.window.showErrorMessage(error instanceof Error ? error.message : "Search failed");
    }
}
async function refreshDiagnostics() {
    if (!client)
        configuredClient();
    if (!client || !diagnostics)
        return;
    requestController?.abort();
    requestController = new AbortController();
    try {
        const result = await client.analysis({ action: "findings", mode: "findings" }, requestController.signal);
        diagnostics.clear();
        for (const finding of result.items || []) {
            if (!finding.path || !vscode.workspace.workspaceFolders?.[0])
                continue;
            const uri = vscode.Uri.file(vscode.Uri.joinPath(vscode.workspace.workspaceFolders[0].uri, finding.path).fsPath);
            const line = Math.max(0, (finding.evidence?.[0]?.start_line || 1) - 1);
            const severity = finding.authority === "accepted_canon" ? vscode.DiagnosticSeverity.Warning : vscode.DiagnosticSeverity.Information;
            diagnostics.set(uri, [new vscode.Diagnostic(new vscode.Range(line, 0, line, Number.MAX_SAFE_INTEGER), finding.summary || finding.title || "Pyra finding", severity)]);
        }
    }
    catch (error) {
        if (!(error instanceof Error && error.name === "AbortError"))
            vscode.window.showErrorMessage(error instanceof Error ? error.message : "Diagnostics failed");
    }
}
async function showContext() {
    if (!client)
        configuredClient();
    const file = vscode.window.activeTextEditor?.document.uri.fsPath;
    const root = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
    if (!client || !file || !root)
        return;
    requestController?.abort();
    requestController = new AbortController();
    try {
        const relative = vscode.workspace.asRelativePath(file, false);
        const result = await client.query({ mode: "context", targets: [relative] }, requestController.signal);
        const lines = (result.items || []).map(item => `${item.title || item.id}: ${item.summary || ""} [${item.authority}; ${item.freshness}]`).join("\n");
        const document = await vscode.workspace.openTextDocument({ content: lines || "No context available.", language: "text" });
        await vscode.window.showTextDocument(document, { preview: true });
    }
    catch (error) {
        if (!(error instanceof Error && error.name === "AbortError"))
            vscode.window.showErrorMessage(error instanceof Error ? error.message : "Context request failed");
    }
}
export function activate(context) {
    const provider = new StatusProvider();
    diagnostics = vscode.languages.createDiagnosticCollection("pyra");
    context.subscriptions.push(diagnostics);
    context.subscriptions.push(vscode.window.registerTreeDataProvider("pyra.status", provider));
    context.subscriptions.push(vscode.commands.registerCommand("pyra.connect", () => connect(provider)));
    context.subscriptions.push(vscode.commands.registerCommand("pyra.start", startServer));
    context.subscriptions.push(vscode.commands.registerCommand("pyra.status", () => connect(provider)));
    context.subscriptions.push(vscode.commands.registerCommand("pyra.search", search));
    context.subscriptions.push(vscode.commands.registerCommand("pyra.context", showContext));
    context.subscriptions.push(vscode.commands.registerCommand("pyra.diagnostics", refreshDiagnostics));
    context.subscriptions.push({ dispose: () => { requestController?.abort(); if (serverProcess && !serverProcess.killed)
            serverProcess.kill("SIGTERM"); serverProcess = undefined; } });
}
export function deactivate() { requestController?.abort(); if (serverProcess && !serverProcess.killed)
    serverProcess.kill("SIGTERM"); serverProcess = undefined; }
