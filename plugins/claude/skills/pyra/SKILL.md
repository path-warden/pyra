---
name: pyra
description: Canon-first repository intelligence through Pyra
---

Pyra is the source of truth for accepted requirements and design. Before changing
code, call `find_decisions`, `get_artifact`, and `get_context` through the local
Pyra MCP server. Run `pyra gate .` before declaring completion. Analysis,
retrieval, and distillation are advisory and must not modify authority artifacts.
