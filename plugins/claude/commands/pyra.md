---
name: pyra
description: Use Pyra authority and intelligence interfaces for repository work
---

Use the repository-local `pyra` interfaces rather than reimplementing analysis:

1. Query authority with `find_decisions`, `get_artifact`, and `get_context`.
2. Use `pyra project`, `pyra gate`, and `pyra relationships` for lifecycle operations.
3. Keep inferred intelligence read-only; never mutate Canon from analysis output.

Report command exit status and cite the original output when distillation is used.
